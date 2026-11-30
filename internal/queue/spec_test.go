package queue_test

import (
	"math"
	"testing"
	"time"

	"github.com/zaheercena/surgefront/internal/queue"
)

func TestEstimateWait(t *testing.T) {
	got, ok := queue.EstimateWait(1, 10, time.Second)
	if !ok || got != 100*time.Millisecond {
		t.Fatalf("front = %s ok=%v", got, ok)
	}
	got, ok = queue.EstimateWait(4, 2, time.Second)
	if !ok || got != 2*time.Second {
		t.Fatalf("fourth = %s ok=%v", got, ok)
	}
	if _, ok := queue.EstimateWait(0, 10, time.Second); ok {
		t.Fatal("position 0 must not produce an estimate")
	}
	if _, ok := queue.EstimateWait(1, 0, time.Second); ok {
		t.Fatal("a zero rate must not produce an estimate")
	}
	if _, ok := queue.EstimateWait(math.MaxInt32, 1, time.Hour); ok {
		t.Fatal("overflow must not wrap the estimate")
	}
}

func TestSpecValidate(t *testing.T) {
	spec := fifoSpec("launch")
	if err := spec.Validate(); err != nil {
		t.Fatal(err)
	}
	spec.Discipline = "random"
	if err := spec.Validate(); err == nil {
		t.Fatal("expected an invalid discipline")
	}
	spec = fifoSpec("launch")
	spec.MaxPriority = 5
	if err := spec.Validate(); err == nil {
		t.Fatal("fifo must reject a priority range")
	}
	spec = fifoSpec("launch")
	spec.Discipline = queue.Priority
	if err := spec.Validate(); err == nil {
		t.Fatal("priority queues need a max priority")
	}
	spec.MaxPriority = 10
	if err := spec.Validate(); err != nil {
		t.Fatal(err)
	}
	spec.Capacity = 0
	if err := spec.Validate(); err == nil {
		t.Fatal("capacity must be positive")
	}
}

func TestNewSessionID(t *testing.T) {
	id, err := queue.NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	if len(id) != 32 {
		t.Fatalf("id = %s", id)
	}
	other, err := queue.NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	if id == other {
		t.Fatal("session ids collided")
	}
}
