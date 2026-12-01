package queue_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"github.com/zaheercena/surgefront/internal/queue"
)

func TestFIFOOrderAndReconnect(t *testing.T) {
	eng, _ := newEngine(t)
	ctx := context.Background()
	if err := eng.Configure(ctx, fifoSpec("launch")); err != nil {
		t.Fatal(err)
	}
	first, err := eng.Join(ctx, "launch", sid(1), 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := eng.Join(ctx, "launch", sid(2), 0)
	if err != nil {
		t.Fatal(err)
	}
	if first.Position != 1 || second.Position != 2 || second.WaitingAhead != 1 {
		t.Fatalf("positions = %d %d ahead %d", first.Position, second.Position, second.WaitingAhead)
	}
	if !second.EstimateKnown || second.EstimatedWait != 200*time.Millisecond {
		t.Fatalf("estimate = %s known=%v", second.EstimatedWait, second.EstimateKnown)
	}
	again, err := eng.Join(ctx, "launch", sid(1), 0)
	if err != nil {
		t.Fatal(err)
	}
	if again.Position != 1 || again.QueueWaiting != 2 {
		t.Fatalf("reconnect = %+v", again)
	}
	if _, err := eng.Join(ctx, "launch", sid(3), 4); !errors.Is(err, queue.ErrInvalid) {
		t.Fatalf("fifo priority err = %v", err)
	}

	got, err := eng.Admit(ctx, "launch", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Admitted) != 2 || got.Admitted[0].ID != sid(1) || got.Admitted[1].ID != sid(2) {
		t.Fatalf("admitted = %+v", got.Admitted)
	}
	if got.Waiting != 0 || got.Active != 2 {
		t.Fatalf("after admit waiting=%d active=%d", got.Waiting, got.Active)
	}
}

func TestPriorityOrder(t *testing.T) {
	eng, _ := newEngine(t)
	ctx := context.Background()
	spec := fifoSpec("sale")
	spec.Discipline = queue.Priority
	spec.MaxPriority = 10
	if err := eng.Configure(ctx, spec); err != nil {
		t.Fatal(err)
	}
	for i, priority := range []int{1, 5, 5, 3} {
		if _, err := eng.Join(ctx, "sale", sid(i+1), priority); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := eng.Join(ctx, "sale", sid(5), 11); !errors.Is(err, queue.ErrInvalid) {
		t.Fatalf("priority err = %v", err)
	}
	got, err := eng.Admit(ctx, "sale", 10)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, session := range got.Admitted {
		ids = append(ids, session.ID)
	}
	want := []string{sid(2), sid(3), sid(4), sid(1)}
	if fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Fatalf("order = %v", ids)
	}
}

func TestCapacityLeaveAndClosed(t *testing.T) {
	eng, _ := newEngine(t)
	ctx := context.Background()
	spec := fifoSpec("gate")
	spec.Capacity = 2
	if err := eng.Configure(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Join(ctx, "gate", sid(1), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Join(ctx, "gate", sid(2), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Join(ctx, "gate", sid(3), 0); !errors.Is(err, queue.ErrFull) {
		t.Fatalf("full err = %v", err)
	}
	left, err := eng.Leave(ctx, "gate", sid(1))
	if err != nil || left.State != queue.StateLeft {
		t.Fatalf("leave = %+v err=%v", left, err)
	}
	again, err := eng.Leave(ctx, "gate", sid(1))
	if err != nil || again.State != queue.StateLeft {
		t.Fatalf("second leave = %+v err=%v", again, err)
	}
	if _, err := eng.Join(ctx, "gate", sid(3), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Join(ctx, "gate", sid(1), 0); !errors.Is(err, queue.ErrInactive) {
		t.Fatalf("rejoin err = %v", err)
	}

	spec.Enabled = false
	if err := eng.Configure(ctx, spec); err != nil {
		t.Fatal(err)
	}
	kept, err := eng.Join(ctx, "gate", sid(2), 0)
	if err != nil || kept.State != queue.StateWaiting {
		t.Fatalf("paused reconnect = %+v err=%v", kept, err)
	}
	if _, err := eng.Join(ctx, "gate", sid(4), 0); !errors.Is(err, queue.ErrClosed) {
		t.Fatalf("closed err = %v", err)
	}
	if _, err := eng.Admit(ctx, "gate", 1); !errors.Is(err, queue.ErrClosed) {
		t.Fatalf("closed admit err = %v", err)
	}
	missing, err := eng.Leave(ctx, "gate", sid(9))
	if err != nil || missing.State != queue.StateAbsent {
		t.Fatalf("unknown leave = %+v err=%v", missing, err)
	}
}

func TestSessionAndAdmissionExpiry(t *testing.T) {
	eng, clock := newEngine(t)
	ctx := context.Background()
	spec := fifoSpec("wait")
	spec.Capacity = 3
	spec.SessionTTL = time.Second
	spec.AdmissionCount = 10
	if err := eng.Configure(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Join(ctx, "wait", sid(1), 0); err != nil {
		t.Fatal(err)
	}
	clock.Advance(500 * time.Millisecond)
	if _, err := eng.Join(ctx, "wait", sid(2), 0); err != nil {
		t.Fatal(err)
	}
	clock.Advance(500 * time.Millisecond)
	status, err := eng.Status(ctx, "wait", sid(1))
	if err != nil || status.State != queue.StateExpired {
		t.Fatalf("expired = %+v err=%v", status, err)
	}
	moved, err := eng.Status(ctx, "wait", sid(2))
	if err != nil || moved.Position != 1 {
		t.Fatalf("survivor = %+v err=%v", moved, err)
	}
	absent, err := eng.Status(ctx, "wait", sid(8))
	if err != nil || absent.State != queue.StateAbsent {
		t.Fatalf("absent = %+v err=%v", absent, err)
	}
	clock.Advance(200 * time.Millisecond)
	if _, err := eng.Touch(ctx, "wait", sid(2)); err != nil {
		t.Fatal(err)
	}
	clock.Advance(900 * time.Millisecond)
	alive, err := eng.Status(ctx, "wait", sid(2))
	if err != nil || alive.State != queue.StateWaiting {
		t.Fatalf("touched = %+v err=%v", alive, err)
	}

	spec.SessionTTL = 30 * time.Second
	spec.AdmissionTTL = 2 * time.Second
	spec.MaxAdmitted = 1
	if err := eng.Configure(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Join(ctx, "wait", sid(3), 0); err != nil {
		t.Fatal(err)
	}
	first, err := eng.Admit(ctx, "wait", 5)
	if err != nil || len(first.Admitted) != 1 || first.Admitted[0].ID != sid(2) {
		t.Fatalf("first admit = %+v err=%v", first, err)
	}
	second, err := eng.Admit(ctx, "wait", 5)
	if err != nil || len(second.Admitted) != 0 || second.Active != 1 {
		t.Fatalf("capped admit = %+v err=%v", second, err)
	}
	if _, err := eng.Touch(ctx, "wait", sid(2)); err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Second)
	released, err := eng.Admit(ctx, "wait", 5)
	if err != nil || len(released.Admitted) != 1 || released.Admitted[0].ID != sid(3) {
		t.Fatalf("released = %+v err=%v", released, err)
	}
	expiredGrant, err := eng.Status(ctx, "wait", sid(2))
	if err != nil || expiredGrant.State != queue.StateExpired {
		t.Fatalf("grant = %+v err=%v", expiredGrant, err)
	}
}

func TestAdmissionRate(t *testing.T) {
	eng, clock := newEngine(t)
	ctx := context.Background()
	spec := fifoSpec("rate")
	spec.AdmissionCount = 2
	spec.AdmissionWindow = time.Second
	spec.MaxAdmitted = 10
	if err := eng.Configure(ctx, spec); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		if _, err := eng.Join(ctx, "rate", sid(i), 0); err != nil {
			t.Fatal(err)
		}
	}
	first, err := eng.Admit(ctx, "rate", 10)
	if err != nil || len(first.Admitted) != 2 {
		t.Fatalf("first = %+v err=%v", first.Admitted, err)
	}
	held, err := eng.Admit(ctx, "rate", 10)
	if err != nil || len(held.Admitted) != 0 {
		t.Fatalf("held = %+v err=%v", held.Admitted, err)
	}
	clock.Advance(500 * time.Millisecond)
	partial, err := eng.Admit(ctx, "rate", 10)
	if err != nil || len(partial.Admitted) != 1 {
		t.Fatalf("partial = %+v err=%v", partial.Admitted, err)
	}
	clock.Advance(time.Second)
	rest, err := eng.Admit(ctx, "rate", 10)
	if err != nil || len(rest.Admitted) != 2 {
		t.Fatalf("rest = %+v err=%v", rest.Admitted, err)
	}
}

func TestQueueExpiryAndDelete(t *testing.T) {
	eng, clock := newEngine(t)
	ctx := context.Background()
	spec := fifoSpec("campaign")
	spec.SessionTTL = time.Second
	spec.QueueTTL = 2 * time.Second
	if err := eng.Configure(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Join(ctx, "campaign", sid(1), 0); err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Second)
	if _, err := eng.Join(ctx, "campaign", sid(2), 0); !errors.Is(err, queue.ErrExpired) {
		t.Fatalf("join err = %v", err)
	}
	if _, err := eng.Admit(ctx, "campaign", 1); !errors.Is(err, queue.ErrExpired) {
		t.Fatalf("admit err = %v", err)
	}
	status, err := eng.Status(ctx, "campaign", sid(1))
	if err != nil || status.State != queue.StateExpired {
		t.Fatalf("status = %+v err=%v", status, err)
	}
	clock.Advance(time.Hour + time.Second)
	gone, err := eng.Status(ctx, "campaign", sid(1))
	if err != nil || gone.State != queue.StateAbsent {
		t.Fatalf("grace = %+v err=%v", gone, err)
	}
	if err := eng.Delete(ctx, "campaign"); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Join(ctx, "campaign", sid(3), 0); !errors.Is(err, queue.ErrNotFound) {
		t.Fatalf("deleted err = %v", err)
	}
}

func TestDisciplineIsImmutable(t *testing.T) {
	eng, _ := newEngine(t)
	ctx := context.Background()
	if err := eng.Configure(ctx, fifoSpec("fixed")); err != nil {
		t.Fatal(err)
	}
	next := fifoSpec("fixed")
	next.Discipline = queue.Priority
	next.MaxPriority = 5
	if err := eng.Configure(ctx, next); !errors.Is(err, queue.ErrConflict) {
		t.Fatalf("conflict err = %v", err)
	}
	shrunk := fifoSpec("fixed")
	shrunk.Capacity = 1
	shrunk.AdmissionCount = 1
	if err := eng.Configure(ctx, shrunk); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupRemovesAbandonedSessions(t *testing.T) {
	eng, clock := newEngine(t)
	ctx := context.Background()
	spec := fifoSpec("idle")
	spec.SessionTTL = time.Second
	spec.AdmissionTTL = time.Second
	if err := eng.Configure(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Join(ctx, "idle", sid(1), 0); err != nil {
		t.Fatal(err)
	}
	admitted, err := eng.Admit(ctx, "idle", 1)
	if err != nil || len(admitted.Admitted) != 1 {
		t.Fatal(err)
	}
	if _, err := eng.Join(ctx, "idle", sid(2), 0); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Second)
	result, err := eng.Cleanup(ctx, "idle")
	if err != nil {
		t.Fatal(err)
	}
	if result.ExpiredWaiting != 1 || result.ExpiredAdmitted != 1 || result.Waiting != 0 || result.Admitted != 0 {
		t.Fatalf("cleanup = %+v", result)
	}
}

func TestCleanerSweepsIdleQueue(t *testing.T) {
	eng, clock, client := newEngineClient(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	spec := fifoSpec("background")
	spec.SessionTTL = time.Second
	if err := eng.Configure(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Join(ctx, "background", sid(1), 0); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Second)
	go eng.RunCleaner(ctx, nil, 20*time.Millisecond)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		n, err := client.ZCard(context.Background(), "sf:q:{background}:waiting").Result()
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("cleaner left the expired session in the waiting set")
}

func TestCleanerStops(t *testing.T) {
	eng, _ := newEngine(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() {
		eng.RunCleaner(ctx, nil, time.Hour)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cleaner did not stop")
	}
}

func TestTwoClientsShareAdmission(t *testing.T) {
	srv := miniredis.RunT(t)
	srv.SetTime(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	first := clientFor(t, srv)
	second := clientFor(t, srv)
	eng1 := queue.New(first)
	eng2 := queue.New(second)
	ctx := context.Background()
	spec := fifoSpec("shared")
	spec.Capacity = 20
	spec.MaxAdmitted = 20
	spec.AdmissionCount = 20
	if err := eng1.Configure(ctx, spec); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 20; i++ {
		if _, err := eng2.Join(ctx, "shared", sid(i), 0); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		eng := eng1
		if i%2 == 1 {
			eng = eng2
		}
		go func() {
			defer wg.Done()
			result, err := eng.Admit(ctx, "shared", 20)
			if err != nil {
				t.Errorf("admit: %v", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, session := range result.Admitted {
				seen[session.ID]++
			}
		}()
	}
	wg.Wait()
	if len(seen) != 20 {
		t.Fatalf("admitted %d sessions", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("%s admitted %d times", id, n)
		}
	}
}

func TestConcurrentJoinAndAdmit(t *testing.T) {
	eng, _ := newEngine(t)
	ctx := context.Background()
	spec := fifoSpec("rush")
	spec.Capacity = 40
	spec.MaxAdmitted = 40
	spec.AdmissionCount = 40
	if err := eng.Configure(ctx, spec); err != nil {
		t.Fatal(err)
	}
	var joinsDone atomic.Bool
	var admitted sync.Map
	duplicates := atomic.Int32{}
	errCh := make(chan error, 50)
	var admitters sync.WaitGroup
	for i := 0; i < 8; i++ {
		admitters.Add(1)
		go func() {
			defer admitters.Done()
			for {
				result, err := eng.Admit(ctx, "rush", 5)
				if err != nil {
					errCh <- err
					return
				}
				for _, session := range result.Admitted {
					if _, loaded := admitted.LoadOrStore(session.ID, struct{}{}); loaded {
						duplicates.Add(1)
					}
				}
				if joinsDone.Load() && len(result.Admitted) == 0 {
					return
				}
			}
		}()
	}
	var joiners sync.WaitGroup
	for i := 1; i <= 40; i++ {
		joiners.Add(1)
		go func(n int) {
			defer joiners.Done()
			if _, err := eng.Join(ctx, "rush", sid(n), 0); err != nil {
				errCh <- err
			}
		}(i)
	}
	joiners.Wait()
	joinsDone.Store(true)
	admitters.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
	if duplicates.Load() != 0 {
		t.Fatalf("duplicate admissions = %d", duplicates.Load())
	}
	count := 0
	admitted.Range(func(_, _ any) bool {
		count++
		return true
	})
	if count != 40 {
		t.Fatalf("admitted %d of 40", count)
	}
}

func TestRedisFailure(t *testing.T) {
	eng, clock := newEngine(t)
	ctx := context.Background()
	if err := eng.Configure(ctx, fifoSpec("down")); err != nil {
		t.Fatal(err)
	}
	clock.srv.Close()
	if _, err := eng.Join(ctx, "down", sid(1), 0); err == nil {
		t.Fatal("expected a redis error")
	}
	if _, err := eng.Admit(ctx, "down", 1); err == nil {
		t.Fatal("expected admit to fail when redis is closed")
	}
}

func TestTwoEnginesRespectAdmissionCap(t *testing.T) {
	srv := miniredis.RunT(t)
	srv.SetTime(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	eng1 := queue.New(clientFor(t, srv))
	eng2 := queue.New(clientFor(t, srv))
	ctx := context.Background()
	spec := fifoSpec("capped")
	spec.Capacity = 40
	spec.MaxAdmitted = 3
	spec.AdmissionCount = 40
	if err := eng1.Configure(ctx, spec); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 20; i++ {
		if _, err := eng2.Join(ctx, "capped", sid(i), 0); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		eng := eng1
		if i%2 == 1 {
			eng = eng2
		}
		go func() {
			defer wg.Done()
			result, err := eng.Admit(ctx, "capped", 20)
			if err != nil {
				t.Errorf("admit: %v", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, session := range result.Admitted {
				seen[session.ID]++
			}
		}()
	}
	wg.Wait()
	if len(seen) != 3 {
		t.Fatalf("admitted %d sessions, want 3", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("%s admitted %d times", id, n)
		}
	}
}

func TestRejectsBadIDs(t *testing.T) {
	eng, _ := newEngine(t)
	ctx := context.Background()
	if err := eng.Configure(ctx, fifoSpec("ok")); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Join(ctx, "ok", "short", 0); !errors.Is(err, queue.ErrInvalid) {
		t.Fatalf("session err = %v", err)
	}
	if _, err := eng.Join(ctx, "bad id", sid(1), 0); !errors.Is(err, queue.ErrInvalid) {
		t.Fatalf("queue err = %v", err)
	}
	if _, err := eng.Admit(ctx, "ok", 0); !errors.Is(err, queue.ErrInvalid) {
		t.Fatalf("limit err = %v", err)
	}
}

type frozenClock struct {
	srv *miniredis.Miniredis
	at  time.Time
}

func (c *frozenClock) Advance(d time.Duration) {
	c.at = c.at.Add(d)
	c.srv.SetTime(c.at)
}

func newEngine(t *testing.T) (*queue.Engine, *frozenClock) {
	t.Helper()
	eng, clock, _ := newEngineClient(t)
	return eng, clock
}

func newEngineClient(t *testing.T) (*queue.Engine, *frozenClock, *goredis.Client) {
	t.Helper()
	srv := miniredis.RunT(t)
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	srv.SetTime(at)
	client := clientFor(t, srv)
	return queue.New(client), &frozenClock{srv: srv, at: at}, client
}

func clientFor(t *testing.T, srv *miniredis.Miniredis) *goredis.Client {
	t.Helper()
	client := goredis.NewClient(&goredis.Options{Addr: srv.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func fifoSpec(id string) queue.Spec {
	return queue.Spec{
		ID:              id,
		Discipline:      queue.FIFO,
		Capacity:        10,
		AdmissionCount:  10,
		AdmissionWindow: time.Second,
		MaxAdmitted:     10,
		SessionTTL:      30 * time.Second,
		AdmissionTTL:    time.Minute,
		Enabled:         true,
	}
}

func sid(n int) string {
	return fmt.Sprintf("session-%08d", n)
}
