package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// IM 后台任务恢复 Principal 后没有浏览器中间件的 Context；使用真实模型适配器
// 检查 Application 是否将已授权调用者传到 Gateway，并隔离残留的其它调用者身份。
type identityCheckingModelCatalog struct {
	fakePlatformAgentModels
	callers []string
}

func (c *identityCheckingModelCatalog) ListAvailable(ctx context.Context) ([]llmgateway.AvailableGateway, error) {
	p, ok := iam.PrincipalFromContext(ctx)
	if !ok || p.SubjectID == "" {
		return nil, llmgateway.ErrForbidden
	}
	c.callers = append(c.callers, p.SubjectID)
	return c.available, nil
}

func TestModelCatalogRestoresAuthorizedBackgroundCaller(t *testing.T) {
	for _, kind := range []string{"agent-session", "managed-role"} {
		t.Run(kind, func(t *testing.T) {
			catalog := &identityCheckingModelCatalog{fakePlatformAgentModels: fakePlatformAgentModels{
				resolved:  llmgateway.ResolvedModel{GatewayRevision: 1, CredentialRevision: 1, Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, BaseURL: "https://model.invalid/v1", Secret: "fixture"},
				available: []llmgateway.AvailableGateway{{ID: "gateway", Models: map[string]llmgateway.Model{"model": {Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}}}}},
			}}
			resolver, err := workspaceagent.NewPlatformModelResolver(catalog)
			if err != nil {
				t.Fatal(err)
			}
			app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Models: resolver})
			read := func(ctx context.Context, p iam.Principal) (workspaceagent.AvailableModels, error) {
				if kind == "agent-session" {
					return app.ListAvailableModels(ctx, p, "workspace", workspaceagent.ConversationTypeAgentSession, "codex")
				}
				return app.ListManagedRoleModels(ctx, p, "workspace")
			}
			for _, owner := range []string{"alice", "bob"} {
				p := iam.Principal{SubjectID: owner, Status: iam.UserActive, WorkspaceIDs: []string{"workspace"}}
				for _, ctx := range []context.Context{t.Context(), iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "unrelated"})} {
					models, err := read(ctx, p)
					if err != nil || len(models.Models) != 1 {
						t.Fatalf("background catalog unavailable: owner=%s models=%+v err=%v", owner, models, err)
					}
					if catalog.callers[len(catalog.callers)-1] != owner {
						t.Fatalf("catalog used stale caller: %+v", catalog.callers)
					}
				}
			}
			calls := len(catalog.callers)
			_, err = read(iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}), iam.Principal{SubjectID: "outsider"})
			if !errors.Is(err, workspaceagent.ErrForbidden) || len(catalog.callers) != calls {
				t.Fatalf("unauthorized workspace reached catalog: calls=%v err=%v", catalog.callers, err)
			}
		})
	}
}
