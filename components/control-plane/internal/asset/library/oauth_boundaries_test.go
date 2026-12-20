package assetlibrary_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

type oauthStorageFailure struct {
	assetlibrary.Repository
	operation string
	err       error
}

func (r oauthStorageFailure) Create(ctx context.Context, value assetlibrary.Asset) (assetlibrary.Asset, error) {
	if r.operation == "create" {
		return assetlibrary.Asset{}, r.err
	}
	return r.Repository.Create(ctx, value)
}
func (r oauthStorageFailure) Save(ctx context.Context, value assetlibrary.Asset, revision uint64, action string) (assetlibrary.Asset, error) {
	if r.operation == "save" {
		return assetlibrary.Asset{}, r.err
	}
	return r.Repository.Save(ctx, value, revision, action)
}
func (r oauthStorageFailure) List(ctx context.Context, filter assetlibrary.ListFilter) ([]assetlibrary.Asset, error) {
	if r.operation == "list" {
		return nil, r.err
	}
	return r.Repository.List(ctx, filter)
}

type oauthCipherFailure struct {
	assetlibrary.SecretCipher
	err error
}

func (c oauthCipherFailure) Wrap(context.Context, []byte, []byte) (string, error) {
	return "", c.err
}

func oauthBoundaryService(t *testing.T) (*assetlibrary.Service, *assetlibrarytest.MemoryRepository, iam.Principal) {
	t.Helper()
	repository := assetlibrarytest.NewMemoryRepository()
	service, err := assetlibrary.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.SetSecretCipher(t.Context(), oauthCipher(t)); err != nil {
		t.Fatal(err)
	}
	return service, repository, principal("author", "ws", iam.WorkspaceAdmin)
}

func TestOAuthInvalidActionsLeaveEncryptedCurrentAndReleaseUnchanged(t *testing.T) {
	for _, action := range []struct{ action, secret string }{{"keep", "unexpected"}, {"replace", ""}, {"clear", "unexpected"}, {"unknown", ""}} {
		t.Run(action.action, func(t *testing.T) {
			s, repository, owner := oauthBoundaryService(t)
			created, err := s.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "ws", Kind: assetlibrary.KindMCP, Name: "oauth-boundary", DisplayName: "OAuth", Content: oauthContent("replace", "original-private")})
			if err != nil {
				t.Fatal(err)
			}
			before, err := repository.Get(t.Context(), created.ID)
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: created.Revision, Content: oauthContent(action.action, action.secret)})
			if !errors.Is(err, assetlibrary.ErrInvalid) {
				t.Fatalf("ambiguous secret action accepted: %v", err)
			}
			after, err := repository.Get(t.Context(), created.ID)
			if err != nil {
				t.Fatal(err)
			}
			previous, _ := json.Marshal(before)
			current, _ := json.Marshal(after)
			if string(previous) != string(current) {
				t.Fatal("rejected action changed encrypted storage or immutable releases")
			}
		})
	}
}

func TestOAuthConfiguredReadCanKeepSecretWithoutSendingItBack(t *testing.T) {
	s, _, owner := oauthBoundaryService(t)
	created, err := s.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "ws", Kind: assetlibrary.KindMCP, Name: "oauth-keep", DisplayName: "OAuth", Content: oauthContent("replace", "original-private")})
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.Get(t.Context(), owner, created.ID)
	if err != nil || !getOAuth(t, view.Draft.Content).ClientSecretConfigured || getOAuth(t, view.Draft.Content).ClientSecret != "" {
		t.Fatal("maintenance read did not return configured-only projection")
	}
	saved, err := s.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: created.Revision, Content: view.Draft.Content})
	if err != nil || getOAuth(t, saved.Draft.Content).ClientSecret != "original-private" {
		t.Fatalf("safe maintenance round trip lost retained secret: %v", err)
	}
	if strings.Contains(string(saved.Draft.Content), "clientSecretAction") || strings.Contains(string(saved.Draft.Content), "clientSecretConfigured") {
		t.Fatal("write-only action or read-only configured hint entered the execution definition")
	}
}

func TestOAuthKeepCannotInventSecretForNewDefinition(t *testing.T) {
	s, repository, owner := oauthBoundaryService(t)
	_, err := s.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "ws", Kind: assetlibrary.KindMCP, Name: "oauth-keep", DisplayName: "OAuth", Content: oauthContent("keep", "")})
	if !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("keep created an unknown secret: %v", err)
	}
	values, err := repository.List(t.Context(), assetlibrary.ListFilter{WorkspaceID: "ws", Scope: assetlibrary.ScopeWorkspace})
	if err != nil || len(values) != 0 {
		t.Fatal("invalid keep persisted a new asset")
	}
}

func TestOAuthEncryptionAndRepositoryFailuresDoNotPersistPlaintext(t *testing.T) {
	for _, operation := range []string{"cipher", "create", "save"} {
		t.Run(operation, func(t *testing.T) {
			s, repository, owner := oauthBoundaryService(t)
			created, err := s.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "ws", Kind: assetlibrary.KindMCP, Name: "oauth-failure", DisplayName: "OAuth", Content: oauthContent("replace", "original-private")})
			if err != nil {
				t.Fatal(err)
			}
			unavailable := errors.New("secret persistence unavailable")
			if operation == "cipher" {
				assetlibrary.SetSecretCipher(s, oauthCipherFailure{SecretCipher: oauthCipher(t), err: unavailable})
			} else {
				assetlibrary.SetRepository(s, oauthStorageFailure{Repository: repository, operation: operation, err: unavailable})
			}
			if operation == "create" {
				_, err = s.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "ws", Kind: assetlibrary.KindMCP, Name: "another-oauth", DisplayName: "OAuth", Content: oauthContent("replace", "replacement-private")})
			} else {
				_, err = s.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: created.Revision, Content: oauthContent("replace", "replacement-private")})
			}
			if !errors.Is(err, unavailable) {
				t.Fatalf("persistence failure hidden: %v", err)
			}
			stored, err := repository.Get(t.Context(), created.ID)
			if err != nil || stored.Revision != created.Revision {
				t.Fatal("failed mutation changed persisted revision")
			}
			bytes, _ := json.Marshal(stored)
			if strings.Contains(string(bytes), "original-private") || strings.Contains(string(bytes), "replacement-private") {
				t.Fatal("failure caused plaintext fallback")
			}
		})
	}
}

func TestOAuthCorruptEnvelopeFailsClosedForMaintenanceAndExecution(t *testing.T) {
	badJSON := base64.RawURLEncoding.EncodeToString([]byte("not-json"))
	for _, secret := range []string{assetlibrary.OAuthCipherPrefix + "!bad-base64", assetlibrary.OAuthCipherPrefix + badJSON} {
		t.Run(secret, func(t *testing.T) {
			s, repository, owner := oauthBoundaryService(t)
			created, err := s.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "ws", Kind: assetlibrary.KindMCP, Name: "corrupt-oauth", DisplayName: "OAuth", Content: oauthContent("replace", "original-private")})
			if err != nil {
				t.Fatal(err)
			}
			stored, err := repository.Get(t.Context(), created.ID)
			if err != nil {
				t.Fatal(err)
			}
			stored.Draft.Content = oauthContent("", secret)
			stored.Revision++
			if _, err = repository.Save(t.Context(), stored, created.Revision, "test-corruption"); err != nil {
				t.Fatal(err)
			}
			if _, err = s.Get(t.Context(), owner, created.ID); !errors.Is(err, assetlibrary.ErrSecretStorage) {
				t.Fatalf("corrupt secret exposed in maintenance read: %v", err)
			}
			if _, err = s.GetForExecution(t.Context(), owner, created.ID); !errors.Is(err, assetlibrary.ErrSecretStorage) {
				t.Fatalf("corrupt secret reached execution: %v", err)
			}
			if _, err = s.List(t.Context(), owner, assetlibrary.ListRequest{WorkspaceID: "ws", Scope: assetlibrary.ScopeWorkspace, Kind: assetlibrary.KindMCP}); !errors.Is(err, assetlibrary.ErrSecretStorage) {
				t.Fatalf("corrupt secret silently disappeared from directory: %v", err)
			}
		})
	}
}

func TestMCPNamespaceUnavailableCatalogDoesNotAllowUnverifiedCreate(t *testing.T) {
	s, repository, owner := oauthBoundaryService(t)
	unavailable := errors.New("namespace catalog unavailable")
	assetlibrary.SetRepository(s, oauthStorageFailure{Repository: repository, operation: "list", err: unavailable})
	_, err := s.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "ws", Kind: assetlibrary.KindMCP, Name: "weather", DisplayName: "Weather", Content: namespaceContent("weather", "WEATHER_API_KEY")})
	if !errors.Is(err, unavailable) {
		t.Fatalf("namespace catalog failure treated as empty catalog: %v", err)
	}
	values, err := repository.List(t.Context(), assetlibrary.ListFilter{WorkspaceID: "ws", Scope: assetlibrary.ScopeWorkspace})
	if err != nil || len(values) != 0 {
		t.Fatal("unverified namespace was persisted")
	}
}

func TestMCPNamespaceCompatibilityRepositorySerializesConcurrentCreates(t *testing.T) {
	repository := assetlibrarytest.NewMemoryRepository()
	// Older repositories implement only Repository; one Service still serializes its writes.
	s, err := assetlibrary.New(struct{ assetlibrary.Repository }{repository})
	if err != nil {
		t.Fatal(err)
	}
	assertConcurrentNamespaceCreate(t, s, s, principal("author", "ws", iam.WorkspaceAdmin))
}
