package llmgateway

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

const frozenWorkspace, otherWorkspace = "workspace-a", "workspace-b"

// postgresWorkspaces 是 Postgres 测试用的工作区 ID。工作区密钥表有外键，所以先插入工作区行。
var postgresWorkspaces = [2]string{"0b2b2d71-6c42-4c1c-9d55-3c3f3e000001", "0b2b2d71-6c42-4c1c-9d55-3c3f3e000002"}

var frozenRef = ModelRef{GatewayID: "apigo", Model: "luna"}

func fileRegistry(t *testing.T) *Registry {
	t.Helper()
	repository, err := NewFileRepository(filepath.Join(t.TempDir(), "gateways.json"))
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := NewAESKeyProvider("test-v1", testKey())
	return NewService(repository, keys)
}

func postgresRegistry(t *testing.T) *Registry {
	t.Helper()
	pool, _, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, id := range postgresWorkspaces {
		if _, err = pool.Exec(t.Context(), `INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES($1,$1,false,now(),now(),'00000000-0000-4000-8000-000000000001')`, id); err != nil {
			t.Fatal(err)
		}
	}
	keys, _ := NewAESKeyProvider("test-v1", testKey())
	return NewService(repository, keys)
}

func frozenAdmin(t *testing.T) context.Context {
	return identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin-1", PlatformRole: identity.PlatformRoleAdmin})
}

func saveFrozenGateway(t *testing.T, registry *Registry) {
	t.Helper()
	gateway := Gateway{ID: "apigo", Name: "ApiGo", BaseURL: "https://gateway.example.com/v1", Models: map[string]Model{
		"luna":  {ProviderID: "openai", ModelID: "gpt-luna", Protocol: runnerv1.ModelProtocolOpenAIResponses, Pricing: llmcost.Prices{Input: 1, Output: 2}},
		"terra": {ProviderID: "openai", ModelID: "gpt-terra", Protocol: runnerv1.ModelProtocolOpenAIResponses},
	}}
	if _, err := registry.Save(frozenAdmin(t), SaveRequest{Gateway: gateway}); err != nil {
		t.Fatal(err)
	}
}

func TestResolveWorkspaceModelAtUsesFrozenRevisionFile(t *testing.T) {
	exerciseFrozenResolution(t, fileRegistry(t), frozenWorkspace, otherWorkspace)
}

func TestResolveWorkspaceModelAtUsesFrozenRevisionPostgres(t *testing.T) {
	exerciseFrozenResolution(t, postgresRegistry(t), postgresWorkspaces[0], postgresWorkspaces[1])
}

// exerciseFrozenResolution 检查密钥轮换后冻结版本仍可解析、来源不互相回退、删除后旧版本不可用。
func exerciseFrozenResolution(t *testing.T, registry *Registry, workspace, other string) {
	ctx, admin := t.Context(), frozenAdmin(t)
	saveFrozenGateway(t, registry)
	if _, err := registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "platform-one"}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetWorkspace(admin, SetWorkspaceCredentialRequest{WorkspaceID: workspace, GatewayID: "apigo", APIKey: "workspace-one"}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetWorkspace(admin, SetWorkspaceCredentialRequest{WorkspaceID: workspace, GatewayID: "apigo", APIKey: "workspace-two", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	current, err := registry.ResolveWorkspaceModel(ctx, workspace, frozenRef)
	if err != nil || current.Secret != "platform-one" || current.CredentialSource != CredentialSourcePlatform || current.CredentialRevision != 1 {
		t.Fatalf("current = %v, %v", current.CredentialRevision, err)
	}
	frozen, err := registry.ResolveWorkspaceModelAt(ctx, workspace, frozenRef, CredentialSourceWorkspace, 1)
	if err != nil || frozen.Secret != "workspace-one" || frozen.CredentialSource != CredentialSourceWorkspace || frozen.ModelID != "gpt-luna" || frozen.BaseURL == "" || frozen.Pricing.Prices.Input != 1 {
		t.Fatalf("frozen = %+v, %v", frozen.CredentialRevision, err)
	}
	platform, err := registry.ResolveWorkspaceModelAt(ctx, workspace, frozenRef, CredentialSourcePlatform, 1)
	if err != nil || platform.Secret != "platform-one" || platform.CredentialSource != CredentialSourcePlatform {
		t.Fatalf("platform = %v, %v", platform.CredentialRevision, err)
	}
	// 不存在的版本不回退到当前版本或平台密钥。
	if _, err = registry.ResolveWorkspaceModelAt(ctx, workspace, frozenRef, CredentialSourceWorkspace, 9); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("missing revision error = %v", err)
	}
	if _, err = registry.ResolveWorkspaceModelAt(ctx, other, frozenRef, CredentialSourceWorkspace, 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("other workspace error = %v", err)
	}
	if _, err = registry.DeleteWorkspace(admin, DeleteWorkspaceCredentialRequest{WorkspaceID: workspace, GatewayID: "apigo", ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.ResolveWorkspaceModelAt(ctx, workspace, frozenRef, CredentialSourceWorkspace, 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("deleted source error = %v", err)
	}
	if _, err = registry.DeletePlatform(admin, DeletePlatformCredentialRequest{GatewayID: "apigo", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.ResolveWorkspaceModelAt(ctx, workspace, frozenRef, CredentialSourcePlatform, 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("deleted platform error = %v", err)
	}
}

func TestResolveWorkspaceModelAtRejectsInvalidInput(t *testing.T) {
	registry := fileRegistry(t)
	saveFrozenGateway(t, registry)
	ctx := t.Context()
	cases := []struct {
		name      string
		workspace string
		ref       ModelRef
		source    CredentialSource
		revision  uint64
		want      error
	}{
		{"workspace", " ", frozenRef, CredentialSourceWorkspace, 1, ErrInvalid},
		{"revision", frozenWorkspace, frozenRef, CredentialSourceWorkspace, 0, ErrInvalid},
		{"source", frozenWorkspace, frozenRef, CredentialSourceUnknown, 1, ErrInvalid},
		{"ref", frozenWorkspace, ModelRef{GatewayID: "Bad", Model: "luna"}, CredentialSourcePlatform, 1, ErrInvalid},
		{"gateway", frozenWorkspace, ModelRef{GatewayID: "other", Model: "luna"}, CredentialSourcePlatform, 1, ErrNotFound},
		{"model", frozenWorkspace, ModelRef{GatewayID: "apigo", Model: "sol"}, CredentialSourcePlatform, 1, ErrNotFound},
		{"unconfigured", frozenWorkspace, frozenRef, CredentialSourcePlatform, 1, ErrSecretUnavailable},
	}
	for _, tc := range cases {
		if _, err := registry.ResolveWorkspaceModelAt(ctx, tc.workspace, tc.ref, tc.source, tc.revision); !errors.Is(err, tc.want) {
			t.Errorf("%s: error = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestResolveWorkspaceModelAtDoesNotFallBackOnBrokenRevision(t *testing.T) {
	repository, err := NewFileRepository(filepath.Join(t.TempDir(), "gateways.json"))
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := NewAESKeyProvider("test-v1", testKey())
	registry := NewService(repository, keys)
	saveFrozenGateway(t, registry)
	admin := frozenAdmin(t)
	if _, err = registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "platform-one"}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetWorkspace(admin, SetWorkspaceCredentialRequest{WorkspaceID: frozenWorkspace, GatewayID: "apigo", APIKey: "workspace-one"}); err != nil {
		t.Fatal(err)
	}
	repository.workspaceCredentials[workspaceCredentialKey(frozenWorkspace, "apigo")][0].WrappedDEK = "broken"
	if _, err = registry.ResolveWorkspaceModelAt(t.Context(), frozenWorkspace, frozenRef, CredentialSourceWorkspace, 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("broken revision error = %v", err)
	}
}

func TestListWorkspaceModelsFile(t *testing.T) {
	exerciseWorkspaceModels(t, fileRegistry(t), frozenWorkspace, otherWorkspace)
}

func TestListWorkspaceModelsPostgres(t *testing.T) {
	exerciseWorkspaceModels(t, postgresRegistry(t), postgresWorkspaces[0], postgresWorkspaces[1])
}

// exerciseWorkspaceModels 检查模型列表只包括有平台密钥的网关，所有工作区共用目录。
func exerciseWorkspaceModels(t *testing.T, registry *Registry, workspace, other string) {
	ctx, admin := t.Context(), frozenAdmin(t)
	saveFrozenGateway(t, registry)
	if models, err := registry.ListWorkspaceModels(ctx, workspace); err != nil || len(models) != 0 {
		t.Fatalf("without credentials = %#v, %v", models, err)
	}
	if _, err := registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "platform-one"}); err != nil {
		t.Fatal(err)
	}
	models, err := registry.ListWorkspaceModels(ctx, workspace)
	want := []WorkspaceModel{{Key: "apigo::luna", ModelID: "gpt-luna", PricingKnown: true}, {Key: "apigo::terra", ModelID: "gpt-terra"}}
	if err != nil || len(models) != 2 || models[0] != want[0] || models[1] != want[1] {
		t.Fatalf("workspace models = %#v, %v", models, err)
	}
	if other, otherErr := registry.ListWorkspaceModels(ctx, other); otherErr != nil || len(other) != 2 {
		t.Fatalf("other workspace = %#v, %v", other, otherErr)
	}
	if _, err = registry.SetWorkspace(admin, SetWorkspaceCredentialRequest{WorkspaceID: workspace, GatewayID: "apigo", APIKey: "workspace-one"}); err != nil {
		t.Fatal(err)
	}
	if other, otherErr := registry.ListWorkspaceModels(ctx, other); otherErr != nil || len(other) != 2 {
		t.Fatalf("platform fallback = %#v, %v", other, otherErr)
	}
	if _, err = registry.ListWorkspaceModels(ctx, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty workspace error = %v", err)
	}
}

// 平台密钥不可用时不能改用工作区或个人密钥，冻结的旧版本也不绕过撤销。
func TestWorkspaceModelPlatformCredentialFailure(t *testing.T) {
	registry := fileRegistry(t)
	saveFrozenGateway(t, registry)
	admin := frozenAdmin(t)
	if _, err := registry.SetWorkspace(admin, SetWorkspaceCredentialRequest{WorkspaceID: frozenWorkspace, GatewayID: "apigo", APIKey: "workspace-only"}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetCurrent(admin, SetCredentialRequest{GatewayID: "apigo", APIKey: "personal-only"}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.ResolveWorkspaceModel(t.Context(), frozenWorkspace, frozenRef); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("missing platform key accepted: %v", err)
	}
	if _, err := registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "platform-one"}); err != nil {
		t.Fatal(err)
	}
	repository := registry.repository.(*FileRepository)
	repository.platformCredentials["apigo"][0].WrappedDEK = "broken"
	if _, err := registry.ResolveWorkspaceModel(t.Context(), frozenWorkspace, frozenRef); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("broken platform key accepted: %v", err)
	}
	if _, err := registry.ResolveWorkspaceModelAt(t.Context(), frozenWorkspace, frozenRef, CredentialSourcePlatform, 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("broken frozen platform key accepted: %v", err)
	}
	if _, err := registry.DeletePlatform(admin, DeletePlatformCredentialRequest{GatewayID: "apigo", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.ResolveWorkspaceModel(t.Context(), frozenWorkspace, frozenRef); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("deleted platform key accepted: %v", err)
	}
	if models, err := registry.ListWorkspaceModels(t.Context(), frozenWorkspace); err != nil || len(models) != 0 {
		t.Fatalf("deleted platform key still lists models: %v", err)
	}
}

func FuzzRuntimeBaseURLAndOpenAIEndpointURL(f *testing.F) {
	f.Add("https://api.example.com/v1", string(runnerv1.ModelProtocolOpenAIResponses), "models")
	f.Add("https://api.example.com/custom/", string(runnerv1.ModelProtocolAnthropicMessages), "chat/completions")
	f.Add("http://user:pass@localhost:8080/v1", string(runnerv1.ModelProtocolOpenAIChatCompletions), "embeddings")
	f.Add("://invalid-url", "unknown", "")

	f.Fuzz(func(_ *testing.T, baseURL, protocol, resource string) {
		_ = RuntimeBaseURL(baseURL, runnerv1.ModelProtocol(protocol))
		_, _ = openAIEndpointURL(baseURL, resource)
	})
}
