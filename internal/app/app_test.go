package app

import (
	"context"
	"os"
	"testing"
	"time"
)

// RetryQueue behavior: a failing job is retried with backoff up to maxAttempts.
func TestRetryQueueBackoff(t *testing.T) {
	attempts := 0
	q := newRetryQueue(time.Millisecond, 2*time.Millisecond, 3)
	q.start(context.Background(), func(ctx context.Context, job retryJob) error {
		attempts++
		return os.ErrNotExist
	})
	defer q.stop()
	q.enqueue(retryJob{path: "Areas/x.md", kind: 0})
	deadline := time.After(2 * time.Second)
	for attempts < 3 {
		select {
		case <-deadline:
			t.Fatalf("attempts = %d, want 3", attempts)
		case <-time.After(10 * time.Millisecond):
		}
	}
}
