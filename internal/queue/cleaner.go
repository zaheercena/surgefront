package queue

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"
)

// RunCleaner sweeps idle queues until ctx is canceled.
// interval 0 returns immediately. The first sweep waits for one interval.
// Join, status, admission, and Cleanup already prune a queue that is in use.
// This loop covers a queue that nobody touches after its sessions expire.
func (e *Engine) RunCleaner(ctx context.Context, logger *slog.Logger, interval time.Duration) {
	if interval <= 0 {
		return
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			e.cleanAll(ctx, logger)
			if ctx.Err() != nil {
				return
			}
			timer.Reset(interval)
		}
	}
}

func (e *Engine) cleanAll(ctx context.Context, logger *slog.Logger) {
	var cursor uint64
	for {
		if ctx.Err() != nil {
			return
		}
		keys, next, err := e.rdb.Scan(ctx, cursor, "sf:q:*:meta", 50).Result()
		if err != nil {
			if logger != nil && ctx.Err() == nil {
				logger.Warn("queue cleanup scan failed", "error", err)
			}
			return
		}
		for _, key := range keys {
			id, ok := queueIDFromMeta(key)
			if !ok {
				continue
			}
			result, err := e.Cleanup(ctx, id)
			if err != nil {
				if logger != nil && ctx.Err() == nil && !errors.Is(err, ErrNotFound) {
					logger.Warn("queue cleanup failed", "queue_id", id, "error", err)
				}
				continue
			}
			if logger != nil && (result.ExpiredWaiting > 0 || result.ExpiredAdmitted > 0) {
				logger.Debug("queue cleanup",
					"queue_id", id,
					"expired_waiting", result.ExpiredWaiting,
					"expired_admitted", result.ExpiredAdmitted,
				)
			}
		}
		if next == 0 {
			return
		}
		cursor = next
	}
}

func queueIDFromMeta(key string) (string, bool) {
	const prefix = "sf:q:{"
	const suffix = "}:meta"
	if !strings.HasPrefix(key, prefix) || !strings.HasSuffix(key, suffix) {
		return "", false
	}
	id := strings.TrimSuffix(strings.TrimPrefix(key, prefix), suffix)
	if !queueIDPattern.MatchString(id) {
		return "", false
	}
	return id, true
}
