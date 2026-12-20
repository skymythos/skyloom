package workspaceagent_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type runnerStopProof struct {
	listErr error
	stopped []string
	checked []string
}

func (p *runnerStopProof) AuthorizeProjectThreadDispatchStop(_ context.Context, _ workspaceagent.ProjectThreadDispatchStopScope, source string) error {
	p.checked = append(p.checked, source)
	switch source {
	case "missing":
		return workspaceagent.ErrNotFound
	case "denied":
		return workspaceagent.ErrForbidden
	default:
		return nil
	}
}

func (p *runnerStopProof) ListRunnerProjectDispatchSources(context.Context, workspaceagent.ProjectThreadDispatchStopScope, native.ProjectDispatchAuthority) ([]string, error) {
	return []string{"missing", "denied", "allowed", "failed", "later"}, p.listErr
}

func (p *runnerStopProof) StopRunnerProjectDispatchSource(_ context.Context, _ workspaceagent.ProjectThreadDispatchStopScope, _ native.ProjectDispatchAuthority, source string) error {
	p.stopped = append(p.stopped, source)
	if source == "failed" {
		return workspaceagent.ErrAgentServerUnavailable
	}
	return nil
}

// 一个来源失效或回收失败，不能让同一已停止 root 的其余来源继续运行。
func TestRunnerDispatchStoppedRootRequiresEverySourceProof(t *testing.T) {
	f, repo, q := newDispatchFixture(t)
	owner, err := repo.ClaimRunnerDispatchAuthority(t.Context(), workspaceagent.RunnerScope(f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID))
	if err != nil || owner == nil {
		t.Fatalf("scope: %+v %v", owner, err)
	}
	scope := workspaceagent.ProjectThreadDispatchStopScope{RootID: "stopped-root", OrganizationID: owner.OrganizationID, UserID: owner.UserID, WorkspaceID: owner.WorkspaceID, ProjectID: owner.ProjectID, ParentConversationID: owner.ParentConversationID}
	(*f.app.DispatchPrincipalsPtrForTest( // 回收只使用持久证明，不能恢复实时执行权限。
	)) = nil
	proof := &runnerStopProof{}
	err = f.app.CancelStoppedRootProjectThreadDispatches(t.Context(), scope, proof)
	if !errors.Is(err, workspaceagent.ErrForbidden) || !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("source failures were hidden: %v", err)
	}
	if !slices.Equal(proof.checked, []string{"missing", "denied", "allowed", "failed", "later"}) || !slices.Equal(proof.stopped, []string{"allowed", "failed", "later"}) {
		t.Fatalf("unverified source stopped or later source starved: checked=%v stopped=%v", proof.checked, proof.stopped)
	}
	if len(repo.Records) != 0 {
		t.Fatal("runner stop fell back to the PG dispatch ledger")
	}
	proof = &runnerStopProof{listErr: workspaceagent.ErrAgentServerUnavailable}
	if err = f.app.CancelStoppedRootProjectThreadDispatches(t.Context(), scope, proof); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) || len(proof.stopped) != 0 {
		t.Fatalf("failed source listing was treated as an empty successful stop: %v", err)
	}
	onlyLegacyProof := dispatchStopAuthority(func(context.Context, workspaceagent.ProjectThreadDispatchStopScope, string) error { return nil })
	if err = f.app.CancelStoppedRootProjectThreadDispatches(t.Context(), scope, onlyLegacyProof); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("missing runner stop port fell back to legacy: %v", err)
	}
}
