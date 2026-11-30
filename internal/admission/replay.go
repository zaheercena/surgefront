package admission

import (
	"context"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// UseOnce records a token id until it expires.
// A second call with the same id returns ErrReplayed.
// A Redis error is returned unchanged so the caller can fail closed.
func UseOnce(ctx context.Context, client *goredis.Client, id string, ttl time.Duration) error {
	if id == "" || ttl <= 0 {
		return ErrToken
	}
	ok, err := client.SetNX(ctx, "sf:jti:"+id, "1", ttl).Result()
	if err != nil {
		return err
	}
	if !ok {
		return ErrReplayed
	}
	return nil
}
