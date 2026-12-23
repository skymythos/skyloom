package cowork

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type publishedHubFixture struct {
	lock                      collaboration.AgentLock
	err                       error
	workspace, asset, release string
}

func (f *publishedHubFixture) PublishedManagedRelease(_ context.Context, _ iam.Principal, w, a, r string) (collaboration.AgentLock, error) {
	f.workspace, f.asset, f.release = w, a, r
	return f.lock, f.err
}

func hubRegistry(t *testing.T) *llmgateway.Registry {
	t.Helper()
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte(strings.Repeat("k", 32))})
	if err != nil {
		t.Fatal(err)
	}
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
	ctx := iam.WithPrincipal(t.Context(), admin)
	if _, err = registry.Save(ctx, llmgateway.SaveRequest{Gateway: llmgateway.Gateway{ID: "gateway", Name: "LLM", BaseURL: "https://gateway.example/v1", Models: map[string]llmgateway.Model{"model": {ProviderID: "openai", ModelID: "model", Protocol: runnerv1.ModelProtocolOpenAIResponses}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetPlatform(ctx, llmgateway.SetPlatformCredentialRequest{GatewayID: "gateway", APIKey: "platform-secret"}); err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestCoworkHubSelectsRuntimeFromReleaseModelAndCapabilities(t *testing.T) {
	t.Parallel()
	registry := hubRegistry(t)
	role := &assetlibrary.ManagedRoleSpec{Instructions: "Immutable {{role}}", DefaultModel: &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "model"}, CapabilityRefs: []assetlibrary.ManagedCapabilityReference{{Kind: "skill", AssetID: "asset-id", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64), Name: "notes"}}}
	publisher := &publishedHubFixture{lock: collaboration.AgentLock{ManagedRole: role, ReleaseDigest: "digest", ReleaseVersion: "1.0.0"}}
	resolver := HubAgents{Roles: publisher, Models: registry}
	ref := automation.AgentReference{AssetID: "hub", ReleaseID: "release", Version: "1.0.0", Digest: "digest"}
	p := credentialMemberPrincipal()
	agent, err := resolver.Resolve(t.Context(), p, credentialWorkspace, ref, "")
	if err != nil || agent.Model != "gateway::model" || agent.RuntimeID != "codex" || len(agent.Capabilities) != 1 || agent.Capabilities[0].SHA256 != strings.Repeat("a", 64) || publisher.release != "release" || publisher.workspace != credentialWorkspace {
		t.Fatal(agent, err)
	}
	if _, err = resolver.Resolve(t.Context(), p, platformWorkspace, ref, ""); err != nil {
		t.Fatal("platform credential unavailable in another authorized workspace", err)
	}
	ref.Digest = "tampered"
	if _, err = resolver.Resolve(t.Context(), p, credentialWorkspace, ref, ""); !errors.Is(err, agentsservice.ErrConflict) {
		t.Fatal(err)
	}
	ref.Digest = "digest"
	role.CapabilityRefs[0].AssetID = ""
	if _, err = resolver.Resolve(t.Context(), p, credentialWorkspace, ref, ""); !errors.Is(err, agentsservice.ErrInvalid) {
		t.Fatal(err)
	}
	role.CapabilityRefs = nil
	role.DefaultModel = nil
	if _, err = resolver.Resolve(t.Context(), p, credentialWorkspace, ref, ""); !errors.Is(err, agentsservice.ErrInvalid) {
		t.Fatal("missing model accepted", err)
	}
	role.DefaultModel = &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "model"}
	publisher.err = collaboration.ErrAgentUnavailable
	if _, err = resolver.Resolve(t.Context(), p, credentialWorkspace, ref, ""); !errors.Is(err, agentsservice.ErrForbidden) {
		t.Fatal(err)
	}
	publisher.err = errors.New("database offline")
	if _, err = resolver.Resolve(t.Context(), p, credentialWorkspace, ref, ""); !errors.Is(err, agentsservice.ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestAttemptGateConfigurationDoesNotUseCapabilityCDN(t *testing.T) {
	t.Parallel()
	gate, err := AttemptGate(envLookup(map[string]string{DownloadTokenKeyEnv: strings.Repeat("k", 32), downloadBaseURLEnv: "https://cdn.example/packages", downloadNamespaceEnv: "agents"}))
	if err != nil || gate.URL != "http://fusion-control-plane.agents.svc.cluster.local:8080/internal/automation/authorize" {
		t.Fatal(gate, err)
	}
	for _, raw := range []string{"ftp://cp.example", "https://user:secret@cp.example", "https://cp.example?secret=x", "https://cp.example#fragment"} {
		if _, err = AttemptGate(envLookup(map[string]string{"FUSION_AUTOMATION_AUTHORIZATION_URL": raw})); err == nil {
			t.Fatal(raw)
		}
	}
}
