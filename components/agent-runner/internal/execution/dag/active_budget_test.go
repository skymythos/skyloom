package dagrun

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestUnlimitedActiveBudgetStillPropagatesCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		parent, cancel := context.WithCancel(context.Background())
		defer cancel()
		ctx, budget := newActiveBudget(parent, 0)
		defer budget.close()
		time.Sleep(48 * time.Hour)
		resume := budget.pause()
		time.Sleep(48 * time.Hour)
		resume()
		time.Sleep(48 * time.Hour)
		if ctx.Err() != nil {
			t.Fatalf("unlimited attempt expired: %v", ctx.Err())
		}
		cancel()
		<-ctx.Done()
		if ctx.Err() != context.Canceled {
			t.Fatalf("parent cancellation lost: %v", ctx.Err())
		}
	})
}

func TestActiveBudgetExcludesNestedHumanWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, b := newActiveBudget(context.Background(), 10*time.Second)
		defer b.close()
		time.Sleep(3 * time.Second)
		resumeFirst := b.pause()
		resumeSecond := b.pause()
		time.Sleep(time.Hour)
		if ctx.Err() != nil {
			t.Fatal("first question consumed budget")
		}
		resumeFirst()
		time.Sleep(time.Hour)
		if ctx.Err() != nil {
			t.Fatal("second question did not keep budget paused")
		}
		resumeSecond()
		resumeSecond()
		time.Sleep(6 * time.Second)
		if ctx.Err() != nil {
			t.Fatal("budget was not resumed with remaining time")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if ctx.Err() != context.DeadlineExceeded {
			t.Fatalf("remaining budget not enforced: %v", ctx.Err())
		}
	})
}
func TestActiveBudgetPropagatesCancellationWhileQuestionWaits(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	ctx, b := newActiveBudget(parent, time.Hour)
	defer b.close()
	resume := b.pause()
	defer resume()
	cancel()
	<-ctx.Done()
	if ctx.Err() != context.Canceled {
		t.Fatalf("parent cancellation lost: %v", ctx.Err())
	}
}
