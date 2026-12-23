package llmgateway

import (
	"errors"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestPersonalProviderStaysOutOfPublicCatalogAndCredentials(t *testing.T) {
	r := fileRegistry(t)
	saveFrozenGateway(t, r)
	admin := frozenAdmin(t)
	owner := personalProviderUserContext(t, personalUserA)
	id := personalOpenAI.GatewayID
	assertPersonalKeySaved(t, r, owner, id, "official-key", 0)
	if _, err := r.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: frozenRef.GatewayID, APIKey: "platform-key"}); err != nil {
		t.Fatal(err)
	}
	summaries, err := r.ListAvailable(owner)
	if err != nil || len(summaries) != 1 || summaries[0].ID != frozenRef.GatewayID {
		t.Fatalf("public model catalog = %+v, %v", summaries, err)
	}
	adminCatalog, err := r.ListAdmin(admin)
	if err != nil || len(adminCatalog) != 1 || adminCatalog[0].ID != frozenRef.GatewayID {
		t.Fatalf("admin model catalog = %+v, %v", adminCatalog, err)
	}
	workspaceCatalog, err := r.ListWorkspaceModels(owner, frozenWorkspace)
	if err != nil || len(workspaceCatalog) != 2 || workspaceCatalog[0].ModelID != "gpt-luna" {
		t.Fatalf("Automation model catalog = %+v, %v", workspaceCatalog, err)
	}
	statuses, err := r.StatusCurrent(owner, "")
	if err != nil || len(statuses) != 1 || statuses[0].GatewayID != frozenRef.GatewayID {
		t.Fatalf("managed user credential status = %+v, %v", statuses, err)
	}
	if _, err := r.SetCurrent(owner, SetCredentialRequest{GatewayID: id, APIKey: "wrong-path"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("old user credential write accepted an official gateway: %v", err)
	}
	if _, err := r.EnsureManagedCurrent(owner, SetCredentialRequest{GatewayID: id, APIKey: "wrong-path"}, "https://api.openai.com"); !errors.Is(err, ErrRevisionConflict) {
		t.Errorf("managed user issuance accepted an official gateway: %v", err)
	}
	if _, err := r.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: id, APIKey: "wrong-path"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("platform credential write accepted an official gateway: %v", err)
	}
	if _, err := r.SetWorkspace(admin, SetWorkspaceCredentialRequest{GatewayID: id, WorkspaceID: frozenWorkspace, APIKey: "wrong-path"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("workspace credential write accepted an official gateway: %v", err)
	}
	if _, err := r.ResolvePlatformModel(admin, personalOpenAI, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("platform resolution read a private model: %v", err)
	}
	if _, err := r.ResolvePlatformCredential(admin, id, 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Errorf("platform frozen resolution read an official provider: %v", err)
	}
	if _, err := r.Save(admin, SaveRequest{Gateway: Gateway{ID: id}, ExpectedRevision: 1}); !errors.Is(err, ErrInvalid) {
		t.Errorf("public gateway update accepted an official ID: %v", err)
	}
	if err := r.Delete(admin, DeleteGatewayRequest{GatewayID: id, ExpectedRevision: 1}); !errors.Is(err, ErrInvalid) {
		t.Errorf("public gateway deletion accepted an official ID: %v", err)
	}
	if _, err := r.SetPersonalModelKey(owner, SetCredentialRequest{GatewayID: frozenRef.GatewayID, APIKey: "wrong-path"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("personal key endpoint accepted a platform gateway: %v", err)
	}
}

func TestPersonalProviderRejectsServiceCredentialAndEndpointDrift(t *testing.T) {
	r := fileRegistry(t)
	owner := personalProviderUserContext(t, personalUserA)
	id := personalOpenAI.GatewayID
	assertPersonalKeySaved(t, r, owner, id, "official-key", 0)
	service := identity.WithPrincipal(t.Context(), identity.Principal{
		SubjectID: personalUserA, Kind: identity.UserKindService, Status: identity.UserActive,
	})
	if _, err := r.StatusPersonalModelKeys(service); !errors.Is(err, ErrForbidden) {
		t.Errorf("service read private status: %v", err)
	}
	if _, err := r.ResolveUserCredential(service, personalUserA, id, 1); !errors.Is(err, ErrForbidden) {
		t.Errorf("service read private frozen credential: %v", err)
	}
	if _, err := r.ListPersonalProviderGateways(owner, "no-membership"); !errors.Is(err, ErrForbidden) {
		t.Errorf("nonmember read the private workspace catalog: %v", err)
	}
	// Simulate a persisted endpoint edit. Neither the fixed view nor the
	// frozen credential reader can accept the compromised row.
	repository := r.repository.(*FileRepository)
	g := repository.gateways[id]
	g.BaseURL = "https://not-an-official-provider.test"
	if _, err := repository.SaveGateway(owner, g, 1); !errors.Is(err, ErrInvalid) {
		t.Errorf("repository altered an immutable gateway: %v", err)
	}
	repository.gateways[id] = g
	if _, err := r.PersonalProviderGateway(owner, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("altered row used in fixed catalog: %v", err)
	}
	if _, err := r.ResolveUserCredential(owner, personalUserA, id, 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Errorf("altered row used frozen client secret: %v", err)
	}
}

func TestPersonalProviderPreservesLegacyCollision(t *testing.T) {
	checkPersonalProviderCollision(t, fileRegistry(t))
}

func checkPersonalProviderCollision(t *testing.T, r *Registry) {
	t.Helper()
	const id = "personal-claude"
	old := Gateway{ID: id, Kind: GatewayKindLLM, Source: GatewaySourceCustom, Name: "Legacy", BaseURL: "https://legacy.example.test", Models: map[string]Model{}}
	if _, err := r.repository.SaveGateway(t.Context(), old, 0); err != nil {
		t.Fatal(err)
	}
	owner := personalProviderUserContext(t, personalUserA)
	if _, err := r.SetPersonalModelKey(owner, SetCredentialRequest{GatewayID: id, APIKey: "private-key"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("legacy collision accepted official credential: %v", err)
	}
	stored, err := r.repository.GetGateway(t.Context(), id)
	if err != nil || stored.Kind != old.Kind || stored.BaseURL != old.BaseURL || stored.Revision != 1 {
		t.Fatalf("legacy collision was modified: %+v, %v", stored, err)
	}
	if _, err := r.repository.GetCredential(t.Context(), personalUserA, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("legacy collision stored private credential: %v", err)
	}
}
