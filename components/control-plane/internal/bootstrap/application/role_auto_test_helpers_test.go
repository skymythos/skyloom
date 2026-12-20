package application

import (
	"context"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	enterprise "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const dualEndOwner = "00000000-0000-4000-8000-0000000000aa"

func startDualEndRunner(t *testing.T) string {
	t.Helper()
	return startConversationRunner(t, "TestDualEndFixtureServer", "FUSION_DUAL_END_SERVER", dualEndOwner, "FUSION_DUAL_END_READY ")
}

type imWebConversationCatalog struct {
	details map[string]workspaceagent.ConversationDetail
}

func (c *imWebConversationCatalog) GetConversation(_ context.Context, _ identity.Principal, _, id string) (workspaceagent.ConversationDetail, error) {
	detail, ok := c.details[id]
	if !ok {
		return workspaceagent.ConversationDetail{}, collaborationrun.ErrNotFound
	}
	return detail, nil
}

type autoReceiptFixture struct {
	pending          bool
	err              error
	batches          []api.CollaborationBatch
	acknowledgements []api.CollaborationAcknowledgement
}

func (f *autoReceiptFixture) FinalizeCollaboration(context.Context, string, string, string, api.CollaborationFinalization) error {
	return f.err
}

func (f *autoReceiptFixture) PendingCollaboration(context.Context, string) ([]api.CollaborationBatch, error) {
	return f.batches, f.err
}

func (f *autoReceiptFixture) HasPendingCollaboration(context.Context, string, string, string) (bool, error) {
	return f.pending, f.err
}

func (f *autoReceiptFixture) AcknowledgeCollaboration(_ context.Context, _, _, _ string, a api.CollaborationAcknowledgement) error {
	if f.err != nil {
		return f.err
	}
	f.acknowledgements = append(f.acknowledgements, a)
	f.pending = false
	return nil
}

type dualEndModels struct{}

func (dualEndModels) Open(context.Context, string, string, string, native.Model) (native.Model, func(), error) {
	return native.Model{Protocol: "openai-responses", ModelID: "fixture"}, func() {}, nil
}

type dualEndPersonalMemory struct{}

func (dualEndPersonalMemory) CreateSnapshot(context.Context, identity.Principal, personalmemory.CreateSnapshotRequest) (personalmemory.Snapshot, error) {
	return personalmemory.Snapshot{ID: "fixture-memory", SHA256: strings.Repeat("a", 64), Summary: "fixture-private"}, nil
}

type dualEndApplicationModels struct{}

func (dualEndApplicationModels) Lock(context.Context) (workspaceagent.ModelLock, error) {
	return workspaceagent.ModelLock{GatewayID: "gateway-fixture", GatewayRevision: 1, CredentialRevision: 1, LogicalModel: "fixture", ProviderID: "fixture", ModelID: "fixture", Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://fixture.invalid/v1"}, nil
}

func (m dualEndApplicationModels) LockDefaultForRuntime(ctx context.Context, runtime string) (workspaceagent.ModelLock, error) {
	lock, err := m.Lock(ctx)
	if runtime == "claude" {
		lock.Protocol = modelconfig.ModelProtocolAnthropicMessages
	}
	return lock, err
}

func (m dualEndApplicationModels) LockModel(ctx context.Context, _ workspaceagent.ModelRef, runtime string) (workspaceagent.ModelLock, error) {
	return m.LockDefaultForRuntime(ctx, runtime)
}

func (m dualEndApplicationModels) SelectThreadModel(ctx context.Context, ref *workspaceagent.ModelRef, runtime string) (workspaceagent.ModelRef, string, error) {
	if ref == nil {
		lock, err := m.Lock(ctx)
		if err != nil {
			return workspaceagent.ModelRef{}, "", err
		}
		ref = &workspaceagent.ModelRef{GatewayID: lock.GatewayID, Model: lock.LogicalModel}
	}
	if runtime == "" {
		runtime = "pi"
	}
	return *ref, runtime, nil
}

func (dualEndApplicationModels) Resolve(_ context.Context, lock workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	return modelconfig.FrozenModel{Protocol: lock.Protocol, Model: "fixture"}, nil
}

type managedCLIGrants struct {
	revoked bool
	calls   int
}

func (g *managedCLIGrants) ListLarkCLIConnections(_ context.Context, p enterprise.Principal, ws string) ([]enterprise.LarkCLIConnection, error) {
	if p.SubjectID != "owner" || ws != "ws" {
		return nil, enterprise.ErrForbidden
	}
	return []enterprise.LarkCLIConnection{{ID: "cli-connection", Provider: "feishu", AppID: "app", ExternalSubject: "ou-owner", ExternalTenantID: "tenant-a", GrantedScopes: []string{"im:message"}, Ready: true}}, nil
}

func (g *managedCLIGrants) WithLarkCLICredential(_ context.Context, p enterprise.Principal, q enterprise.LarkCLIRequest, use func(enterprise.LarkCLIAccess) error) error {
	if g.revoked || p.SubjectID != "owner" || q.WorkspaceID != "ws" || q.ConnectionID != "cli-connection" {
		return enterprise.ErrForbidden
	}
	g.calls++
	return use(enterprise.LarkCLIAccess{Provider: "feishu", AppID: "app", ExternalSubject: "ou-owner", ExternalTenantID: "tenant-a", UserAccessToken: "upstream-uat", GrantedScopes: []string{"im:message"}})
}
