# Queue engine

The queue engine in `internal/queue` is the waiting-room state machine. Redis is the only copy of that state. A process does not keep a queue in memory and does not admit anyone when Redis returns an error.

The proxy in [proxy.md](proxy.md) is the caller. There is still no public `/api/v1` join, status, or leave route. The proxy issues an HMAC admission token after Redis has admitted the session, and it checks Redis again on the next request. A signature alone is not admission. The session id remains an opaque bearer value stored in Redis. Anyone who has the id can read that record, refresh it, or leave it.

## What one queue stores

All keys for a queue use the hash tag `{queueID}`:

```text
sf:q:{id}:meta         configuration
sf:q:{id}:seq          join sequence
sf:q:{id}:waiting      member = session id, score = admission order
sf:q:{id}:waiting_exp  member = session id, score = waiting deadline
sf:q:{id}:admitted     member = session id, score = admission deadline
sf:q:{id}:bucket       token bucket
sf:q:{id}:sessions     one field per session
sf:q:{id}:done         member = session id, score = when the record can be deleted
```

The hash tag keeps a queue's keys in one slot. Every Lua script receives those keys, so the same model runs on a cluster-mode server, including ElastiCache Serverless for Valkey. Use database 0. That cache rejects `SELECT`, and it rejects `EVAL` when the script names no keys. A replica that is behind can still lose or reorder the tail after a failover. The admission-cap key `sf:max_admitted:{name}` is separate. It is read before configure and is not part of the queue script.

## Ordering

`fifo` pops the oldest sequence number.

`priority` pops the highest priority, and the oldest sequence inside that priority. Priority is an integer from 0 through the configured maximum. A higher number is admitted first. A FIFO queue rejects a non-zero priority so a caller cannot think a priority was applied.

The order is the order of `ZPOPMIN` inside one Lua script. Two processes that share the queue slot cannot pop the same session. The guarantee stops at that slot.

Scores are Redis floats. The sequence space stops at 10 billion joins so a priority score stays inside the exact integer range of a float. The next join then fails instead of colliding with another priority.

## Admission

`Admit` grants up to the requested limit in one script. The grant is the minimum of:

- the requested limit, at most 1000
- whole tokens in the bucket
- free slots under `MaxAdmitted`
- sessions still waiting after expiry is applied

The bucket refills at `AdmissionCount` per `AdmissionWindow` and never holds more than one window. A new queue starts full, so the first call can grant one window immediately. Deleting Redis state creates that burst again.

An empty grant is success. The rate limit and the concurrency cap are not errors.

`MaxAdmitted` counts admissions that have not reached their deadline. When a grant expires, the slot can be given to someone else. `Leave` frees the slot immediately.

Pausing a queue (`Enabled` false) rejects new joins and new grants. People already waiting keep their place. People already admitted keep the grant until it expires. Extending a waiting session still works, so a heartbeat does not drop them during the pause.

## Sessions

`NewSessionID` returns 16 random bytes, hex encoded. `Join` requires the caller to supply the id. A retry of the same id returns the existing waiting or admitted session. It does not move the session or change its priority. To change priority, leave and join with a new id.

A waiting session expires at `SessionTTL` unless `Touch` or another `Join` refreshes it. `Touch` does not extend an admission. An admission expires at `AdmissionTTL`.

A left session stays readable for one hour. An expired session stays readable until its deadline plus one hour. A sweep that runs after that removes the record immediately. `Join` with that id returns `ErrInactive` while the record remains. After it is removed, the id is forgotten and `Join` may create a new waiting session. Callers that want a single use should generate a new id.

`Status` of an unknown id in a known queue is state `absent`. `Leave` of an unknown id is the same and is not an error, so a retry after a lost reply is safe.

## Capacity and deadlines

`Capacity` is the maximum number of waiting sessions. A join past that returns `ErrFull`. Lowering the capacity does not evict people who are already waiting. Lowering `MaxAdmitted` does not revoke grants already issued.

`QueueTTL` of zero means the queue has no deadline. A positive value sets the deadline to the time of that `Configure` plus the TTL. `Join` and `Admit` then fail with `ErrExpired`, and waiting and admitted sessions are expired. Calling `Configure` again can move or clear the deadline. Sessions that already expired do not return to the queue.

`Discipline` and `MaxPriority` cannot change after the queue is created. `Delete` removes the keys immediately, including sessions that are still waiting or admitted.

## Waiting time

The estimate is `position * AdmissionWindow / AdmissionCount`. Position 1 is one interval, not zero. The estimate assumes the configured rate is the bottleneck. It ignores how long current admissions have left. `EstimateKnown` is false when the session is not waiting.

## Cleanup

Every join, status, touch, leave, admission, and explicit `Cleanup` removes expired records it has to touch, in batches of 200. `serve` also runs a sweeper so an idle queue does not keep expired members until the next visitor.

`SURGEFRONT_QUEUE_CLEANUP_INTERVAL` defaults to 30 seconds. `0` turns the sweeper off. The first pass waits for one interval. Shutdown stops the sweeper before the Redis client closes.

## What the engine does not do

- No HTTP routes of its own. The proxy and the admission API call the engine in process. A YAML policy name is the queue id. An admission policy uses its UUID as the queue id.
- No knowledge of campaigns. The admission API selects a policy, then calls the engine. The proxy copies an optional campaign string into the token and does not read PostgreSQL.
- No in-memory mode when Redis is down.
