package llmgateway

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

const (
	personalUserA = "48ea6173-5da5-4b18-8d08-2510954504c1"
	personalUserB = "48ea6173-5da5-4b18-8d08-2510954504c2"
)

var personalOpenAI = ModelRef{GatewayID: "personal-openai", Model: "gpt-5.4"}

func personalProviderUserContext(t *testing.T, user string) context.Context {
	return identity.WithPrincipal(t.Context(), identity.Principal{
		SubjectID: user, Status: identity.UserActive,
		WorkspaceIDs: []string{frozenWorkspace, otherWorkspace},
	})
}

func TestPersonalProviderCredentialFile(t *testing.T) {
	r := fileRegistry(t)
	checkPersonalProviderCredentialLifecycle(t, r)
	repository, err := NewFileRepository(r.repository.(*FileRepository).path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := NewService(repository, r.keys).PersonalProviderGateway(t.Context(), personalOpenAI.GatewayID)
	if err != nil || got.BaseURL != "https://api.openai.com" {
		t.Fatalf("official catalog after file reload = %+v, %v", got, err)
	}
}

func TestPersonalProviderCredentialPostgres(t *testing.T) {
	pool, users, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{personalUserA, personalUserB} {
		now := time.Now()
		if err := users.CreateUser(t.Context(), identity.User{
			ID: id, Email: id + "@fusion-local.test", DisplayName: id, Status: identity.UserActive,
			CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	keys, err := NewAESKeyProvider("test-v1", testKey())
	if err != nil {
		t.Fatal(err)
	}
	r := NewService(repository, keys)
	checkPersonalProviderCredentialLifecycle(t, r)
	checkPersonalProviderCollision(t, r)

	// Two users can concurrently save the first key for the same provider.
	var saves sync.WaitGroup
	for _, id := range []string{personalUserA, personalUserB} {
		ctx := personalProviderUserContext(t, id)
		saves.Go(func() {
			_, err := r.SetPersonalModelKey(ctx, SetCredentialRequest{GatewayID: "personal-qwen", APIKey: "example-key"})
			if err != nil {
				t.Errorf("first official Qwen key: %v", err)
			}
		})
	}
	saves.Wait()
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatalf("migration replay after official keys: %v", err)
	}
	value, err := repository.GetGateway(t.Context(), "personal-qwen")
	if err != nil || value.Kind != GatewayKindPersonalProvider || value.Revision != 1 {
		t.Fatalf("official Qwen FK row after migration replay = %+v, %v", value, err)
	}
}

func checkPersonalProviderCredentialLifecycle(t *testing.T, r *Registry) {
	t.Helper()
	owner := personalProviderUserContext(t, personalUserA)
	other := personalProviderUserContext(t, personalUserB)
	userExecution := WithPersonalProviderModels(WithWorkspaceModelScope(owner, frozenWorkspace))
	if err := r.SetWorkspaceDefaults(personalProviderTestPolicy{}); err != nil {
		t.Fatal(err)
	}
	id := personalOpenAI.GatewayID
	assertPersonalKeyStatus(t, r, owner, id, false, 0)
	assertPersonalKeySaved(t, r, owner, id, "first-official-key", 0)
	assertPersonalKeyStatus(t, r, other, id, false, 0)
	assertPersonalKeySaved(t, r, other, id, "other-users-key", 0)
	if _, err := r.ResolveForUser(owner, personalUserA, personalOpenAI); !errors.Is(err, ErrForbidden) {
		t.Fatalf("new execution without explicit permission: %v", err)
	}
	if _, err := r.ResolveForUser(WithPersonalProviderModels(owner), personalUserA, personalOpenAI); !errors.Is(err, ErrForbidden) {
		t.Fatalf("new execution with no workspace policy scope: %v", err)
	}
	if _, err := r.ResolveForUser(userExecution, personalUserB, personalOpenAI); !errors.Is(err, ErrForbidden) {
		t.Fatalf("resolved another user's latest credential: %v", err)
	}
	if _, err := r.ResolveForUser(WithWorkspaceModelScope(userExecution, otherWorkspace), personalUserA, personalOpenAI); !errors.Is(err, ErrForbidden) {
		t.Fatalf("resolution bypassed workspace model policy: %v", err)
	}
	resolved, err := r.ResolveForUser(userExecution, personalUserA, personalOpenAI)
	if err != nil || resolved.CredentialSource != CredentialSourceUser ||
		resolved.BaseURL != "https://api.openai.com/v1" || resolved.Protocol != runnerv1.ModelProtocolOpenAIResponses ||
		resolved.CredentialRevision != 1 || resolved.Secret != "first-official-key" {
		t.Fatalf("incorrect official model resolution: %v", err)
	}
	list, err := r.ListPersonalProviderGateways(owner, frozenWorkspace)
	if err != nil || len(list) != 1 || list[0].ID != id {
		t.Fatalf("personal catalog = %+v, %v", list, err)
	}
	list, err = r.ListPersonalProviderGateways(owner, otherWorkspace)
	if err != nil || len(list) != 0 {
		t.Fatalf("personal catalog bypassed workspace policy: %+v, %v", list, err)
	}

	assertPersonalKeySaved(t, r, owner, id, "rotated-official-key", 1)
	if _, err := r.SetPersonalModelKey(owner, SetCredentialRequest{GatewayID: id, APIKey: "stale", ExpectedRevision: 1}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale save: %v", err)
	}
	if secret, err := r.ResolveUserCredential(owner, personalUserA, id, 1); err != nil || secret != "first-official-key" {
		t.Fatalf("owner's frozen key was replaced by rotation: %v", err)
	}
	if _, err := r.ResolveUserCredential(other, personalUserA, id, 1); !errors.Is(err, ErrForbidden) {
		t.Fatalf("another human accessed the frozen key: %v", err)
	}
	status, err := r.DeletePersonalModelKey(owner, DeleteCredentialRequest{GatewayID: id, ExpectedRevision: 2})
	if err != nil || status.Configured || status.Revision != 3 {
		t.Fatalf("revocation status = %+v, %v", status, err)
	}
	assertPersonalKeyStatus(t, r, owner, id, false, 3)
	if _, err := r.ResolveForUser(userExecution, personalUserA, personalOpenAI); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("revocation allowed new execution: %v", err)
	}
	assertPersonalKeySaved(t, r, owner, id, "newly-authorized-key", 3)
	for _, revision := range []uint64{1, 2, 3} {
		if _, err := r.ResolveUserCredential(owner, personalUserA, id, revision); !errors.Is(err, ErrSecretUnavailable) {
			t.Errorf("previously revoked revision %d became readable: %v", revision, err)
		}
	}
	if secret, err := r.ResolveUserCredential(other, personalUserB, id, 1); err != nil || secret != "other-users-key" {
		t.Fatalf("rotation or revoke changed another user's key: %v", err)
	}
}

func assertPersonalKeySaved(t *testing.T, r *Registry, ctx context.Context, id, key string, revision uint64) {
	t.Helper()
	value, err := r.SetPersonalModelKey(ctx, SetCredentialRequest{GatewayID: id, APIKey: key, ExpectedRevision: revision})
	if err != nil || !value.Configured || value.Revision != revision+1 || value.GatewayID != id {
		t.Fatalf("save status = %+v, %v", value, err)
	}
}

func assertPersonalKeyStatus(t *testing.T, r *Registry, ctx context.Context, id string, configured bool, revision uint64) {
	t.Helper()
	values, err := r.StatusPersonalModelKeys(ctx)
	if err != nil || len(values) != 5 {
		t.Fatalf("official status = %+v, %v", values, err)
	}
	for _, value := range values {
		if value.GatewayID == id && value.Configured == configured && value.Revision == revision {
			return
		}
	}
	t.Fatalf("incorrect status for %s: %+v", id, values)
}

type personalProviderTestPolicy struct{}

func (personalProviderTestPolicy) DefaultModelKey(context.Context, string) (string, error) {
	return "", nil
}

func (personalProviderTestPolicy) AllowModel(_ context.Context, workspace, key string) error {
	if workspace == otherWorkspace && key == "personal-openai:gpt-5.4" {
		return ErrForbidden
	}
	return nil
}
