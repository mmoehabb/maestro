package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/sync/semaphore"
)

func TestCanceledTaskLockWait(t *testing.T) {
	r := &Runtime{gate: semaphore.NewWeighted(projectWeight), locks: map[int64]*semaphore.Weighted{}}
	for _, id := range []int64{0, 1} {
		release, err := r.operation(id)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		_, err = r.operationContext(ctx, 1)
		cancel()
		release()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	}
	r.operations.Wait()
	if !r.gate.TryAcquire(projectWeight) {
		t.Fatal("leaked gate permits")
	}
}
