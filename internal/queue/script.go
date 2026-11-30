package queue

// luaPrelude is shared by every script. Redis runs each script as one chunk,
// so the locals below are visible to the script body concatenated after it.
//
// GRACE_MS is how long a left session stays readable, and how long an expired
// session stays readable after its deadline. STRIDE separates priority bands.
// Sequence numbers stop at SEQ_LIMIT so a priority score stays an exact float.
const luaPrelude = `
local STRIDE = 10000000000
local GRACE_MS = 3600000
local SEQ_LIMIT = 10000000000
local BATCH = 200

local function now_ms()
  local t = redis.call('TIME')
  return tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
end

local function num(v)
  if v == false or v == nil then
    return nil
  end
  return tonumber(v)
end

local function pack(state, priority, enqueued, admitted, expires, seen)
  return state .. '|' .. tostring(priority) .. '|' .. tostring(enqueued) .. '|' .. tostring(admitted) .. '|' .. tostring(expires) .. '|' .. tostring(seen)
end

local function unpack_session(raw)
  if raw == false or raw == nil then
    return nil
  end
  local t = {}
  local n = 0
  for part in string.gmatch(raw, '[^|]+') do
    n = n + 1
    t[n] = part
  end
  if n ~= 6 then
    return nil
  end
  return {
    state = t[1],
    priority = tonumber(t[2]) or 0,
    enqueued = tonumber(t[3]) or 0,
    admitted = tonumber(t[4]) or 0,
    expires = tonumber(t[5]) or 0,
    seen = tonumber(t[6]) or 0,
  }
end

local function load_meta(meta)
  if redis.call('EXISTS', meta) == 0 then
    return nil
  end
  local v = redis.call('HMGET', meta,
    'discipline', 'capacity', 'admission_count', 'admission_window_ms',
    'max_admitted', 'session_ttl_ms', 'admission_ttl_ms', 'expires_at',
    'max_priority', 'enabled')
  return {
    discipline = v[1] or '',
    capacity = tonumber(v[2]) or 0,
    admission_count = tonumber(v[3]) or 0,
    admission_window_ms = tonumber(v[4]) or 0,
    max_admitted = tonumber(v[5]) or 0,
    session_ttl_ms = tonumber(v[6]) or 0,
    admission_ttl_ms = tonumber(v[7]) or 0,
    expires_at = tonumber(v[8]) or 0,
    max_priority = tonumber(v[9]) or 0,
    enabled = v[10] or '0',
  }
end

local function queue_state(m, now)
  if m.expires_at > 0 and now >= m.expires_at then
    return 'expired'
  end
  if m.enabled ~= '1' then
    return 'closed'
  end
  return 'open'
end

local function remember(sessions, done, sid, state, s, now)
  local delete_at = now + GRACE_MS
  if state == 'expired' and s.expires > 0 then
    delete_at = s.expires + GRACE_MS
  end
  if delete_at <= now then
    redis.call('HDEL', sessions, sid)
    redis.call('ZREM', done, sid)
    return
  end
  redis.call('HSET', sessions, sid, pack(state, s.priority, s.enqueued, s.admitted, s.expires, s.seen))
  redis.call('ZADD', done, delete_at, sid)
end

local function pull_waiting(waiting, waiting_exp, sid)
  redis.call('ZREM', waiting, sid)
  redis.call('ZREM', waiting_exp, sid)
end

local function expire_record(now, sessions, done, waiting, waiting_exp, admitted, sid, s)
  pull_waiting(waiting, waiting_exp, sid)
  redis.call('ZREM', admitted, sid)
  remember(sessions, done, sid, 'expired', s, now)
end

local function due(s, now, qstate)
  if not s then
    return false
  end
  if s.state ~= 'waiting' and s.state ~= 'admitted' then
    return false
  end
  if qstate == 'expired' then
    return true
  end
  return s.expires > 0 and s.expires <= now
end

local function sweep(now, qstate, waiting, waiting_exp, admitted, sessions, done)
  local removed_w = 0
  local removed_a = 0
  local ids
  if qstate == 'expired' then
    ids = redis.call('ZRANGE', waiting, 0, BATCH - 1)
  else
    ids = redis.call('ZRANGEBYSCORE', waiting_exp, '-inf', tostring(now), 'LIMIT', 0, BATCH)
  end
  for _, sid in ipairs(ids) do
    local s = unpack_session(redis.call('HGET', sessions, sid))
    if s and s.state == 'waiting' then
      expire_record(now, sessions, done, waiting, waiting_exp, admitted, sid, s)
      removed_w = removed_w + 1
    else
      pull_waiting(waiting, waiting_exp, sid)
    end
  end
  local aids
  if qstate == 'expired' then
    aids = redis.call('ZRANGE', admitted, 0, BATCH - 1)
  else
    aids = redis.call('ZRANGEBYSCORE', admitted, '-inf', tostring(now), 'LIMIT', 0, BATCH)
  end
  for _, sid in ipairs(aids) do
    local s = unpack_session(redis.call('HGET', sessions, sid))
    if s and s.state == 'admitted' then
      expire_record(now, sessions, done, waiting, waiting_exp, admitted, sid, s)
      removed_a = removed_a + 1
    else
      redis.call('ZREM', admitted, sid)
    end
  end
  local finished = redis.call('ZRANGEBYSCORE', done, '-inf', tostring(now), 'LIMIT', 0, BATCH)
  for _, sid in ipairs(finished) do
    redis.call('HDEL', sessions, sid)
    redis.call('ZREM', done, sid)
  end
  local more = 0
  if #ids == BATCH or #aids == BATCH or #finished == BATCH then
    more = 1
  end
  return removed_w, removed_a, more
end

local function ensure_due(now, qstate, sid, waiting, waiting_exp, admitted, sessions, done)
  local s = unpack_session(redis.call('HGET', sessions, sid))
  if due(s, now, qstate) then
    expire_record(now, sessions, done, waiting, waiting_exp, admitted, sid, s)
    s = unpack_session(redis.call('HGET', sessions, sid))
  end
  return s
end

local function counts(waiting, admitted)
  return tonumber(redis.call('ZCARD', waiting)) or 0, tonumber(redis.call('ZCARD', admitted)) or 0
end

local function position_of(waiting, sid)
  local rank = redis.call('ZRANK', waiting, sid)
  if rank == false or rank == nil then
    return 0, 0
  end
  local pos = tonumber(rank) + 1
  return pos, pos - 1
end

local function reply(code, state, priority, position, ahead, enqueued, admitted_at, expires, waiting_n, admitted_n, m)
  local count = 0
  local window = 0
  if m then
    count = m.admission_count
    window = m.admission_window_ms
  end
  return {
    code,
    state or '',
    tostring(priority or 0),
    tostring(position or 0),
    tostring(ahead or 0),
    tostring(enqueued or 0),
    tostring(admitted_at or 0),
    tostring(expires or 0),
    tostring(waiting_n or 0),
    tostring(admitted_n or 0),
    tostring(count),
    tostring(window),
  }
end

local function reply_session(code, s, waiting_key, m)
  local waiting_n, admitted_n = counts(waiting_key, KEYS[5])
  if not s then
    return reply(code, 'absent', 0, 0, 0, 0, 0, 0, waiting_n, admitted_n, m)
  end
  local pos, ahead = 0, 0
  if s.state == 'waiting' then
    pos, ahead = position_of(waiting_key, ARGV[1])
  end
  return reply(code, s.state, s.priority, pos, ahead, s.enqueued, s.admitted, s.expires, waiting_n, admitted_n, m)
end

local function take_tokens(bucket, now, count, window_ms, want, room, available)
  if want < 0 then want = 0 end
  if room < 0 then room = 0 end
  if available < 0 then available = 0 end
  local raw_tokens = redis.call('HGET', bucket, 'tokens')
  local raw_updated = redis.call('HGET', bucket, 'updated')
  local tokens = num(raw_tokens)
  local updated = num(raw_updated)
  if tokens == nil or updated == nil then
    tokens = count
    updated = now
  end
  if now > updated and window_ms > 0 and count > 0 then
    tokens = math.min(count, tokens + ((now - updated) * count / window_ms))
  end
  local n = math.floor(tokens)
  if n > want then n = want end
  if n > room then n = room end
  if n > available then n = available end
  if n < 0 then n = 0 end
  tokens = tokens - n
  if tokens < 0 then tokens = 0 end
  redis.call('HSET', bucket, 'tokens', tostring(tokens), 'updated', tostring(now))
  return n
end
`

const configureScriptSource = luaPrelude + `
local meta = KEYS[1]
local discipline = ARGV[1]
local capacity = ARGV[2]
local admission_count = ARGV[3]
local admission_window_ms = ARGV[4]
local max_admitted = ARGV[5]
local session_ttl_ms = ARGV[6]
local admission_ttl_ms = ARGV[7]
local queue_ttl_ms = tonumber(ARGV[8]) or 0
local max_priority = ARGV[9]
local enabled = ARGV[10]
local now = now_ms()
local existing = redis.call('HGET', meta, 'discipline')
if existing and existing ~= false then
  if existing ~= discipline then
    return {'conflict'}
  end
  local old_max = redis.call('HGET', meta, 'max_priority')
  if num(old_max) ~= num(max_priority) then
    return {'conflict'}
  end
end
local created = redis.call('HGET', meta, 'created_at')
if created == false or created == nil then
  created = tostring(now)
end
local expires_at = 0
if queue_ttl_ms > 0 then
  expires_at = now + queue_ttl_ms
end
redis.call('HSET', meta,
  'discipline', discipline,
  'capacity', capacity,
  'admission_count', admission_count,
  'admission_window_ms', admission_window_ms,
  'max_admitted', max_admitted,
  'session_ttl_ms', session_ttl_ms,
  'admission_ttl_ms', admission_ttl_ms,
  'queue_ttl_ms', tostring(queue_ttl_ms),
  'expires_at', tostring(expires_at),
  'max_priority', max_priority,
  'enabled', enabled,
  'created_at', created)
local ttl = 0
if expires_at > 0 then
  ttl = (expires_at - now) + GRACE_MS
end
for i = 1, 8 do
  if ttl > 0 then
    redis.call('PEXPIRE', KEYS[i], ttl)
  else
    redis.call('PERSIST', KEYS[i])
  end
end
return {'ok'}
`

const joinScriptSource = luaPrelude + `
local meta, seq, waiting, waiting_exp, admitted, sessions, done = KEYS[1], KEYS[2], KEYS[3], KEYS[4], KEYS[5], KEYS[7], KEYS[8]
local sid = ARGV[1]
local priority = tonumber(ARGV[2]) or 0
local now = now_ms()
local m = load_meta(meta)
if not m then
  return {'missing'}
end
local qstate = queue_state(m, now)
sweep(now, qstate, waiting, waiting_exp, admitted, sessions, done)
local s = ensure_due(now, qstate, sid, waiting, waiting_exp, admitted, sessions, done)
if s and (s.state == 'waiting' or s.state == 'admitted') then
  if s.state == 'waiting' and qstate ~= 'expired' then
    local exp = now + m.session_ttl_ms
    redis.call('ZADD', waiting_exp, exp, sid)
    s.expires = exp
    s.seen = now
    redis.call('HSET', sessions, sid, pack('waiting', s.priority, s.enqueued, s.admitted, exp, now))
  end
  return reply_session('ok', s, waiting, m)
end
if s and (s.state == 'expired' or s.state == 'left') then
  return reply_session('inactive', s, waiting, m)
end
if qstate == 'expired' then
  return {'expired'}
end
if qstate == 'closed' then
  return {'closed'}
end
if m.discipline == 'fifo' then
  if priority ~= 0 then
    return {'bad_priority'}
  end
elseif priority < 0 or priority > m.max_priority then
  return {'bad_priority'}
end
local waiting_n = tonumber(redis.call('ZCARD', waiting)) or 0
if waiting_n >= m.capacity then
  return {'full'}
end
local nseq = tonumber(redis.call('INCR', seq))
if nseq >= SEQ_LIMIT then
  return {'exhausted'}
end
local score = nseq
if m.discipline == 'priority' then
  score = (m.max_priority - priority) * STRIDE + nseq
end
local exp = now + m.session_ttl_ms
redis.call('ZADD', waiting, score, sid)
redis.call('ZADD', waiting_exp, exp, sid)
redis.call('HSET', sessions, sid, pack('waiting', priority, now, 0, exp, now))
s = unpack_session(redis.call('HGET', sessions, sid))
return reply_session('ok', s, waiting, m)
`

const leaveScriptSource = luaPrelude + `
local meta, waiting, waiting_exp, admitted, sessions, done = KEYS[1], KEYS[3], KEYS[4], KEYS[5], KEYS[7], KEYS[8]
local sid = ARGV[1]
local now = now_ms()
local m = load_meta(meta)
if not m then
  return {'missing'}
end
local qstate = queue_state(m, now)
sweep(now, qstate, waiting, waiting_exp, admitted, sessions, done)
local s = ensure_due(now, qstate, sid, waiting, waiting_exp, admitted, sessions, done)
if not s then
  return reply_session('ok', nil, waiting, m)
end
if s.state == 'waiting' or s.state == 'admitted' then
  pull_waiting(waiting, waiting_exp, sid)
  redis.call('ZREM', admitted, sid)
  s.seen = now
  remember(sessions, done, sid, 'left', s, now)
  s = unpack_session(redis.call('HGET', sessions, sid))
  return reply_session('ok', s, waiting, m)
end
return reply_session('ok', s, waiting, m)
`

const touchScriptSource = luaPrelude + `
local meta, waiting, waiting_exp, admitted, sessions, done = KEYS[1], KEYS[3], KEYS[4], KEYS[5], KEYS[7], KEYS[8]
local sid = ARGV[1]
local now = now_ms()
local m = load_meta(meta)
if not m then
  return {'missing'}
end
local qstate = queue_state(m, now)
sweep(now, qstate, waiting, waiting_exp, admitted, sessions, done)
local s = ensure_due(now, qstate, sid, waiting, waiting_exp, admitted, sessions, done)
if not s then
  return {'absent'}
end
if s.state == 'expired' or s.state == 'left' then
  return reply_session('inactive', s, waiting, m)
end
if s.state == 'admitted' then
  return reply_session('ok', s, waiting, m)
end
if qstate == 'expired' then
  return reply_session('expired', s, waiting, m)
end
local exp = now + m.session_ttl_ms
redis.call('ZADD', waiting_exp, exp, sid)
s.expires = exp
s.seen = now
redis.call('HSET', sessions, sid, pack('waiting', s.priority, s.enqueued, s.admitted, exp, now))
return reply_session('ok', s, waiting, m)
`

const statusScriptSource = luaPrelude + `
local meta, waiting, waiting_exp, admitted, sessions, done = KEYS[1], KEYS[3], KEYS[4], KEYS[5], KEYS[7], KEYS[8]
local sid = ARGV[1]
local now = now_ms()
local m = load_meta(meta)
if not m then
  return {'missing'}
end
local qstate = queue_state(m, now)
sweep(now, qstate, waiting, waiting_exp, admitted, sessions, done)
local s = ensure_due(now, qstate, sid, waiting, waiting_exp, admitted, sessions, done)
return reply_session('ok', s, waiting, m)
`

const admitScriptSource = luaPrelude + `
local meta, waiting, waiting_exp, admitted, bucket, sessions, done = KEYS[1], KEYS[3], KEYS[4], KEYS[5], KEYS[6], KEYS[7], KEYS[8]
local limit = tonumber(ARGV[1]) or 0
local now = now_ms()
local m = load_meta(meta)
if not m then
  return {'missing'}
end
local qstate = queue_state(m, now)
sweep(now, qstate, waiting, waiting_exp, admitted, sessions, done)
if qstate == 'expired' then
  return {'expired'}
end
if qstate == 'closed' then
  return {'closed'}
end
local waiting_n, admitted_n = counts(waiting, admitted)
local room = m.max_admitted - admitted_n
local n = take_tokens(bucket, now, m.admission_count, m.admission_window_ms, limit, room, waiting_n)
local out = {'ok', tostring(n)}
local granted = 0
while granted < n do
  local popped = redis.call('ZPOPMIN', waiting)
  if popped == false or popped == nil or #popped == 0 then
    break
  end
  local sid = popped[1]
  redis.call('ZREM', waiting_exp, sid)
  local s = unpack_session(redis.call('HGET', sessions, sid))
  if s and s.state == 'waiting' then
    local exp = now + m.admission_ttl_ms
    redis.call('HSET', sessions, sid, pack('admitted', s.priority, s.enqueued, now, exp, now))
    redis.call('ZADD', admitted, exp, sid)
    table.insert(out, sid)
    table.insert(out, tostring(s.priority))
    table.insert(out, tostring(s.enqueued))
    table.insert(out, tostring(now))
    table.insert(out, tostring(exp))
    granted = granted + 1
  end
end
if granted < n then
  local tokens = num(redis.call('HGET', bucket, 'tokens')) or 0
  tokens = math.min(m.admission_count, tokens + (n - granted))
  redis.call('HSET', bucket, 'tokens', tostring(tokens))
end
out[2] = tostring(granted)
waiting_n, admitted_n = counts(waiting, admitted)
table.insert(out, tostring(waiting_n))
table.insert(out, tostring(admitted_n))
table.insert(out, tostring(m.admission_count))
table.insert(out, tostring(m.admission_window_ms))
return out
`

const cleanupScriptSource = luaPrelude + `
local meta, waiting, waiting_exp, admitted, sessions, done = KEYS[1], KEYS[3], KEYS[4], KEYS[5], KEYS[7], KEYS[8]
local now = now_ms()
local m = load_meta(meta)
if not m then
  return {'missing', '0', '0', '0', '0', '0'}
end
local qstate = queue_state(m, now)
local removed_w, removed_a, more = sweep(now, qstate, waiting, waiting_exp, admitted, sessions, done)
local waiting_n, admitted_n = counts(waiting, admitted)
return {
  'ok',
  tostring(removed_w),
  tostring(removed_a),
  tostring(waiting_n),
  tostring(admitted_n),
  tostring(more),
}
`

const deleteScriptSource = luaPrelude + `
redis.call('DEL', KEYS[1], KEYS[2], KEYS[3], KEYS[4], KEYS[5], KEYS[6], KEYS[7], KEYS[8])
return {'ok'}
`
