package pollbackoff

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSleepContextCompletesAndCancels(t *testing.T) {
	if err := SleepContext(t.Context(), 5*time.Millisecond); err != nil {
		t.Fatalf("SleepContext positive duration err = %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := SleepContext(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("SleepContext zero on canceled ctx = %v, want Canceled", err)
	}
	if err := SleepContext(ctx, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("SleepContext canceled wait = %v, want Canceled", err)
	}
}
