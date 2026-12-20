package agentsession

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestNativeRunValidatesAuthoritativeThreadScopeBeforeProcessStartup(t *testing.T) {
	for _, mode := range []string{"matching thread", "ordinary project", "changed binding", "lookup unavailable"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			manager := quiesceManager(t, func(context.Context, string, string) (string, error) { return root, nil })
			lookups := 0
			manager.cfg.ResolveThreadWorkspace = func(_ context.Context, workspace, conversation string) (string, error) {
				lookups++
				if workspace != "ws-1" || conversation != "conv-thread" {
					t.Fatal("scope lookup crossed conversation identity")
				}
				switch mode {
				case "ordinary project":
					return "", nil
				case "changed binding":
					return root + "-other", nil
				case "lookup unavailable":
					return "", errors.New("authoritative scope unavailable")
				default:
					return root, nil
				}
			}
			err := manager.Run(t.Context(), "user-1", 7, quiesceRunInput("conv-thread", "", "scope-turn"), func(api.Event) error { return nil })
			if lookups != 1 {
				t.Fatalf("scope lookup count=%d", lookups)
			}
			if mode == "changed binding" || mode == "lookup unavailable" {
				if err == nil || len(manager.live) != 0 || len(manager.state.Conversations) != 0 {
					t.Fatalf("rejected scope created runtime or conversation: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			release, err := manager.QuiesceConversation(t.Context(), "ws-1", "conv-thread")
			if err != nil {
				t.Fatalf("scope failure stranded Run admission: %v", err)
			}
			release()
		})
	}
}

func TestCancelledOrClosedConversationAdmissionCannotStartRuntime(t *testing.T) {
	manager := quiesceManager(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := manager.Run(ctx, "user-1", 7, quiesceRunInput("conv-thread", "", "cancelled-turn"), func(api.Event) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Run=%v", err)
	}
	if _, err := manager.QuiesceConversation(ctx, "ws-1", "conv-thread"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled quiesce=%v", err)
	}
	runQuiesceFixture(t, manager, "conv-thread", "", "live-before-cancel")
	manager.mu.Lock()
	native := manager.live[key("ws-1", "conv-thread")]
	manager.mu.Unlock()
	if err := stopIdleConversationRuntime(ctx, native); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled stop reached runtime=%v", err)
	}
	assertNativeStillAlive(t, native)
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	if err := manager.Run(t.Context(), "user-1", 7, quiesceRunInput("conv-thread", "", "closed-turn"), func(api.Event) error { return nil }); !errors.Is(err, processes.ErrBusy) {
		t.Fatalf("closed Run=%v", err)
	}
}
