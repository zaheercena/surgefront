package control

import (
	"context"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

var rateScript = goredis.NewScript(`
local n = redis.call('INCR', KEYS[1])
if redis.call('PTTL', KEYS[1]) < 0 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return {n, redis.call('PTTL', KEYS[1])}
`)

// Allow consumes one request from the key's fixed window.
func (s *Service) Allow(ctx context.Context, keyID string) error {
	values, err := rateScript.Run(ctx, s.redis, []string{"sf:rl:{" + keyID + "}"}, s.rateWindow.Milliseconds()).Int64Slice()
	if err != nil {
		return err
	}
	if len(values) != 2 {
		return err
	}
	if values[0] <= int64(s.rateLimit) {
		return nil
	}
	retry := int((time.Duration(values[1]) * time.Millisecond).Seconds())
	if retry < 1 {
		retry = 1
	}
	return RateError{RetryAfter: retry}
}
