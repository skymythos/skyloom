package remotetask

import (
	"context"
	"strings"
	"testing"
	"time"

	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type cloneBudgetProvider struct {
	sandbox.Provider
	remaining time.Duration
}

func (p *cloneBudgetProvider) Get(ctx context.Context, _ sandbox.Handle) (sandbox.Status, error) {
	deadline, _ := ctx.Deadline()
	p.remaining = time.Until(deadline)
	return sandbox.Status{Phase: sandbox.PhaseFailed}, nil
}

func TestWaitReadyCoversRepositoryPreparationAndHonorsParent(t *testing.T) {
	provider := &cloneBudgetProvider{}
	manager := &Manager{provider: provider, readyTimeout: 90 * time.Second, cloneBudget: clonebudget.Budget{Total: 45 * time.Minute}}
	_, err := manager.waitReady(t.Context(), sandbox.Handle{}, "")
	if err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("err=%v", err)
	}
	if provider.remaining < 45*time.Minute {
		t.Fatalf("wait still truncates repository preparation: %s", provider.remaining)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, _ = manager.waitReady(ctx, sandbox.Handle{}, "")
	if provider.remaining > time.Second {
		t.Fatalf("parent deadline lost: %s", provider.remaining)
	}
}
