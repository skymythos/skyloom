package llmgateway

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func workspaceModelFixture(t *testing.T) (*Registry, context.Context, context.Context) {
	t.Helper()
	r, err := New(Config{Path: filepath.Join(t.TempDir(), "models.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	platform := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "platform", PlatformRole: identity.PlatformRoleAdmin})
	if _, err := r.Save(platform, SaveRequest{Gateway: testGateway()}); err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user", Roles: []identity.Role{identity.RoleWorkspaceAdmin}, Memberships: []identity.Membership{{WorkspaceID: "a", Role: identity.WorkspaceAdmin}, {WorkspaceID: "b", Role: identity.WorkspaceMember}}})
	return r, platform, admin
}

func TestWorkspaceModelCredentialsUseTargetWorkspaceRole(t *testing.T) {
	r, _, admin := workspaceModelFixture(t)
	request := SetWorkspaceCredentialRequest{WorkspaceID: "a", GatewayID: "openai-prod", APIKey: "workspace-key"}
	value, err := r.SetWorkspace(admin, request)
	if err != nil || value.Revision != 1 {
		t.Fatalf("set %#v %v", value, err)
	}
	request.WorkspaceID = "b"
	if _, err := r.SetWorkspace(admin, request); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := r.StatusWorkspace(admin, "b", ""); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := r.DeleteWorkspace(admin, DeleteWorkspaceCredentialRequest{WorkspaceID: "b", GatewayID: "openai-prod", ExpectedRevision: 1}); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := r.GetAdmin(admin, "openai-prod"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
}

func TestModelServiceAddressChangeInvalidatesExistingCredentials(t *testing.T) {
	r, platform, admin := workspaceModelFixture(t)
	if _, err := r.SetCurrent(admin, SetCredentialRequest{GatewayID: "openai-prod", APIKey: "personal"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SetWorkspace(admin, SetWorkspaceCredentialRequest{WorkspaceID: "a", GatewayID: "openai-prod", APIKey: "shared"}); err != nil {
		t.Fatal(err)
	}
	gateway, _ := r.repository.GetGateway(t.Context(), "openai-prod")
	gateway.BaseURL = "https://changed.example/v1"
	if _, err := r.Save(platform, SaveRequest{Gateway: gateway, ExpectedRevision: gateway.Revision}); err != nil {
		t.Fatal(err)
	}
	statuses, err := r.StatusWorkspace(admin, "a", "openai-prod")
	if err != nil || !statuses[0].NeedsReauthorization || statuses[0].Configured {
		t.Fatalf("status %#v %v", statuses, err)
	}
	if _, err := r.ResolveUserCredential(admin, "user", "openai-prod", 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatal(err)
	}
	if _, err := r.ResolveWorkspaceModel(t.Context(), "a", ModelRef{GatewayID: "openai-prod", Model: "coding"}); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatal(err)
	}
}

func TestPersonalModelReauthorizationDoesNotReviveRevokedVersion(t *testing.T) {
	r, _, admin := workspaceModelFixture(t)
	if _, err := r.SetCurrent(admin, SetCredentialRequest{GatewayID: "openai-prod", APIKey: "one"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.DeleteCurrent(admin, DeleteCredentialRequest{GatewayID: "openai-prod", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SetCurrent(admin, SetCredentialRequest{GatewayID: "openai-prod", APIKey: "three", ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ResolveUserCredential(admin, "user", "openai-prod", 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatal(err)
	}
	secret, err := r.ResolveUserCredential(admin, "user", "openai-prod", 3)
	if err != nil || secret != "three" {
		t.Fatal(err)
	}
}

type fixedWorkspaceDefault struct {
	key string
	err error
}

func (f fixedWorkspaceDefault) DefaultModelKey(context.Context, string) (string, error) {
	return f.key, f.err
}

func TestWorkspaceDefaultOnlyAppliesToAuthorizedNewSelection(t *testing.T) {
	r, _, admin := workspaceModelFixture(t)
	if err := r.SetWorkspaceDefaults(fixedWorkspaceDefault{key: "openai-prod:coding"}); err != nil {
		t.Fatal(err)
	}
	ctx := WithWorkspaceModelScope(admin, "a")
	selection, err := r.DefaultModelReference(ctx)
	if err != nil || selection.Model != "coding" {
		t.Fatal(err)
	}
	outsider := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "outsider"})
	if _, err := r.DefaultModelReference(WithWorkspaceModelScope(outsider, "a")); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	_ = r.SetWorkspaceDefaults(fixedWorkspaceDefault{key: "invalid"})
	if _, err := r.DefaultModelReference(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := r.SetWorkspaceDefaults(nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestWorkspaceEmbeddingFreezesOwnedVersionAndRejectsLLMGateway(t *testing.T) {
	r, platform, _ := workspaceModelFixture(t)
	gateway := Gateway{ID: "embedding", Name: "Embedding", BaseURL: "https://embedding.example/v1", Models: map[string]Model{"embed/model": {ProviderID: "openai", ModelID: "embed/model", EmbeddingDimension: 4}}}
	if _, err := r.SaveEmbedding(platform, SaveRequest{Gateway: gateway}); err != nil {
		t.Fatal(err)
	}
	reference := ModelRef{GatewayID: "embedding", Model: "embed/model"}
	if _, err := r.ResolveWorkspaceEmbeddingAt(t.Context(), "a", reference, 0); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatal(err)
	}
	seedLegacyWorkspaceEmbedding(t, r, "a", "embedding", "one", 0)
	resolved, err := r.ResolveWorkspaceEmbeddingAt(t.Context(), "a", reference, 0)
	if err != nil || resolved.Dimension != 4 || resolved.Secret != "one" || resolved.CredentialRevision != 1 || resolved.CredentialSource != CredentialSourceWorkspace {
		t.Fatalf("resolved %#v %v", resolved, err)
	}
	seedLegacyWorkspaceEmbedding(t, r, "a", "embedding", "two", 1)
	resolved, err = r.ResolveWorkspaceEmbeddingAt(t.Context(), "a", reference, 1)
	if err != nil || resolved.Secret != "one" {
		t.Fatal(err)
	}
	if _, err := r.ResolveWorkspaceEmbeddingAt(t.Context(), "a", ModelRef{GatewayID: "openai-prod", Model: "coding"}, 0); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := r.ResolveWorkspaceEmbeddingAt(t.Context(), "a", ModelRef{GatewayID: "embedding", Model: "unknown"}, 0); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := r.ResolveWorkspaceEmbeddingAt(t.Context(), "", reference, 0); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

type liveCredentialAuthority struct {
	denied              bool
	userID, workspaceID string
}

func (a *liveCredentialAuthority) AuthorizeWorkspaceCredentials(_ context.Context, workspaceID string) error {
	a.workspaceID = workspaceID
	if a.denied {
		return errors.New("workspace archived")
	}
	return nil
}
func (a *liveCredentialAuthority) AuthorizePersonalCredentials(_ context.Context, userID, workspaceID string) error {
	a.userID, a.workspaceID = userID, workspaceID
	if a.denied {
		return errors.New("owner left")
	}
	return nil
}

func TestCredentialAcquisitionChecksLiveAuthorityAfterAdmission(t *testing.T) {
	r, platform, admin := workspaceModelFixture(t)
	if err := r.SetCredentialAuthority(nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := r.SetCurrent(admin, SetCredentialRequest{GatewayID: "openai-prod", APIKey: "personal"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SetWorkspace(admin, SetWorkspaceCredentialRequest{WorkspaceID: "a", GatewayID: "openai-prod", APIKey: "shared"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SetPlatform(platform, SetPlatformCredentialRequest{GatewayID: "openai-prod", APIKey: "platform"}); err != nil {
		t.Fatal(err)
	}
	authority := &liveCredentialAuthority{}
	if err := r.SetCredentialAuthority(authority); err != nil {
		t.Fatal(err)
	}
	ctx := WithWorkspaceModelScope(admin, "a")
	if _, err := r.ResolveUserCredential(ctx, "user", "openai-prod", 1); err != nil || authority.userID != "user" || authority.workspaceID != "a" {
		t.Fatal(err)
	}
	if _, err := r.ResolveWorkspaceModel(ctx, "a", ModelRef{GatewayID: "openai-prod", Model: "coding"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ResolveWorkspaceModelAt(ctx, "a", ModelRef{GatewayID: "openai-prod", Model: "coding"}, CredentialSourcePlatform, 1); err != nil {
		t.Fatal(err)
	}
	authority.denied = true
	if _, err := r.ResolveUserCredential(ctx, "user", "openai-prod", 1); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := r.ResolveWorkspaceModel(ctx, "a", ModelRef{GatewayID: "openai-prod", Model: "coding"}); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := r.ResolveWorkspaceModelAt(ctx, "a", ModelRef{GatewayID: "openai-prod", Model: "coding"}, CredentialSourcePlatform, 1); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
}

func TestEmbeddingCatalogRequiresPlatformAdmin(t *testing.T) {
	r, platform, admin := workspaceModelFixture(t)
	gateway := Gateway{ID: "embed", Name: "Embedding", BaseURL: "https://embedding.example/v1", Models: map[string]Model{"vector": {ProviderID: "openai", ModelID: "vector", EmbeddingDimension: 4}}}
	if _, err := r.SaveEmbedding(platform, SaveRequest{Gateway: gateway}); err != nil {
		t.Fatal(err)
	}
	values, err := r.ListEmbeddingAdmin(platform)
	if err != nil || len(values) != 1 || values[0].ID != "embed" || len(values[0].Models) != 1 {
		t.Fatalf("catalog %#v %v", values, err)
	}
	for _, ctx := range []context.Context{admin, t.Context()} {
		if _, err := r.ListEmbeddingAdmin(ctx); !errors.Is(err, ErrForbidden) {
			t.Fatal(err)
		}
	}
}
