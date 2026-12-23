package capabilityhttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	skillsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/sync"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestCapabilityHTTPQueryCommandContract(t *testing.T) {
	t.Parallel()
	capabilities := &fakeCapabilities{}
	marketplace := &fakeMarketplace{}
	handler := New(Config{
		Capabilities:   capabilities,
		SkillWorkspace: fakeSkillWorkspace{},
		SkillSync:      fakeSkillSync{},
		Marketplace:    marketplace,
		Toolchains:     fakeToolchains{},
	})
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}, WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}}
	member := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceMember}}}

	t.Run("queries require trusted principal and reject unknown query parameters", func(t *testing.T) {
		assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/capability/list?workspaceId=workspace-a", "", iam.Principal{}, ""), http.StatusUnauthorized, "auth.unauthenticated")
		assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/capability/list?workspaceId=workspace-a&unexpected=1", "", member, ""), http.StatusBadRequest, "http.invalid_request")
		body := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/capability/list?workspaceId=workspace-a&page=2&size=1", "", member, ""), http.StatusOK, "ok")
		if body.Total == nil || *body.Total != 2 || len(body.Data.([]any)) != 1 {
			t.Fatalf("capability list envelope = %#v", body)
		}
	})

	t.Run("commands reject unknown JSON and carry explicit concurrency inputs", func(t *testing.T) {
		invalid := `{"scope":"workspace_private","workspaceId":"workspace-a","kind":"mcp","name":"tool","displayName":"Tool","manifest":"kind: MCP","expectedRevision":0,"unexpected":true}`
		assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/capability/save-draft", invalid, admin, "request-1"), http.StatusBadRequest, "http.invalid_request")
		valid := `{"scope":"workspace_private","workspaceId":"workspace-a","kind":"mcp","name":"tool","displayName":"Tool","manifest":"kind: MCP","expectedRevision":0}`
		assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/capability/save-draft", valid, admin, "request-1"), http.StatusCreated, "ok")
		if capabilities.saved.ExpectedRevision != 0 || capabilities.saved.Name != "tool" {
			t.Fatalf("save request = %#v", capabilities.saved)
		}
	})

	t.Run("all lists use the common envelope, exact total, and one based pagination", func(t *testing.T) {
		for _, path := range []string{
			"/api/v1/capability/skill-draft-list?workspaceId=workspace-a&page=1&size=1",
			"/api/v1/capability/skill-source-list?workspaceId=workspace-a&page=1&size=1",
			"/api/v1/marketplace/asset-list?scope=public&page=1&size=1",
			"/api/v1/toolchain-release/list?page=1&size=1",
		} {
			body := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, path, "", admin, ""), http.StatusOK, "ok")
			if body.Total == nil || *body.Total != 2 {
				t.Fatalf("%s list total = %#v", path, body.Total)
			}
		}
	})

	t.Run("Marketplace list accepts the Agent kind filter", func(t *testing.T) {
		assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/marketplace/asset-list?scope=workspace&workspaceId=workspace-a&kind=agent&page=1&size=20", "", member, ""), http.StatusOK, "ok")
		if marketplace.listRequest.Kind != assetlibrary.KindAgent || marketplace.listRequest.WorkspaceID != "workspace-a" {
			t.Fatalf("Marketplace list request = %#v", marketplace.listRequest)
		}
	})

	t.Run("commands have stable error codes and require idempotency keys", func(t *testing.T) {
		payload := `{"assetId":"asset-a","scope":"workspace","content":{"name":"next"},"expectedRevision":4}`
		assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-save-draft", payload, admin, ""), http.StatusBadRequest, "request.idempotency_key_required")
		marketplace.err = assetlibrary.ErrRevisionConflict
		assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-save-draft", payload, admin, "request-2"), http.StatusConflict, "marketplace.asset.revision_conflict")
		marketplace.err = assetlibrary.ErrInvalidAgentCard
		assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-save-draft", payload, admin, "request-3"), http.StatusBadRequest, "marketplace.agent_card.invalid")
	})

	t.Run("Marketplace lifecycle commands preserve 204 and envelope contracts", func(t *testing.T) {
		payload := `{"assetId":"asset-a","scope":"workspace","expectedRevision":4}`
		assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-delete-draft", payload, admin, "delete-1"), http.StatusOK, "ok")
		assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-discard-draft", payload, admin, "discard-1"), http.StatusOK, "ok")
		assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-unpublish", payload, admin, "unpublish-1"), http.StatusOK, "ok")
	})

	t.Run("the complete route matrix rejects the wrong verb", func(t *testing.T) {
		for path := range operationMethods {
			method := http.MethodPost
			if operationMethods[path] == http.MethodPost {
				method = http.MethodGet
			}
			assertCapabilityEnvelope(t, serveCapability(handler, method, path, "", admin, "request-3"), http.StatusMethodNotAllowed, "request.method_not_allowed")
		}
	})
}

type fakePublisherNames struct {
	ids   []string
	calls int
	names map[string]string
	err   error
}

func (f *fakePublisherNames) ResolveDisplayNames(_ context.Context, ids []string) (map[string]string, error) {
	f.calls++
	f.ids = append([]string(nil), ids...)
	return f.names, f.err
}

func TestMarketplacePublisherNamesProjection(t *testing.T) {
	principal := iam.Principal{SubjectID: "viewer"}
	marketplace := &fakeMarketplace{items: []assetlibrary.Asset{
		{ID: "asset-a", AuthorUserID: "author", Releases: []assetlibrary.Release{{ID: "release-a", PublishedBy: "publisher"}}},
		{ID: "asset-b", AuthorUserID: "author", Releases: []assetlibrary.Release{{ID: "release-b", PublishedBy: "deleted"}}},
	}}
	names := &fakePublisherNames{names: map[string]string{"author": "作者", "publisher": "发布者"}}
	handler := New(Config{Marketplace: marketplace, PublisherNames: names})

	list := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/marketplace/asset-list?scope=public&page=1&size=2", "", principal, ""), http.StatusOK, "ok")
	if names.calls != 1 || len(names.ids) != 3 {
		t.Fatalf("name lookup calls=%d ids=%v, want one deduplicated batch", names.calls, names.ids)
	}
	items := list.Data.([]any)
	first := items[0].(map[string]any)
	firstRelease := first["releases"].([]any)[0].(map[string]any)
	if first["authorUserId"] != "author" || first["authorDisplayName"] != "作者" || firstRelease["publishedBy"] != "publisher" || firstRelease["publishedByDisplayName"] != "发布者" {
		t.Fatalf("first asset projection = %#v", first)
	}
	secondRelease := items[1].(map[string]any)["releases"].([]any)[0].(map[string]any)
	if secondRelease["publishedBy"] != "deleted" || secondRelease["publishedByDisplayName"] != nil {
		t.Fatalf("missing user projection = %#v", secondRelease)
	}
	if strings.Contains(strings.ToLower(listString(t, list)), "email") {
		t.Fatalf("Marketplace response contains email: %#v", list.Data)
	}

	get := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/marketplace/asset-get?assetId=asset-a", "", principal, ""), http.StatusOK, "ok")
	got := get.Data.(map[string]any)
	if got["authorDisplayName"] != "作者" || got["releases"].([]any)[0].(map[string]any)["publishedByDisplayName"] != "发布者" {
		t.Fatalf("get projection = %#v", got)
	}
	if names.calls != 2 || len(names.ids) != 2 {
		t.Fatalf("get lookup calls=%d ids=%v", names.calls, names.ids)
	}

	names.err = errors.New("identity unavailable")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/marketplace/asset-get?assetId=asset-a", "", principal, ""), http.StatusInternalServerError, "marketplace.publisher_lookup_failed")
}

func listString(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

type capabilityEnvelope struct {
	Code  string `json:"code"`
	Info  string `json:"info"`
	Data  any    `json:"data"`
	Total *int   `json:"total"`
}

func serveCapability(handler http.Handler, method, target, body string, principal iam.Principal, idempotencyKey string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	if principal.SubjectID != "" {
		req = req.WithContext(iam.WithPrincipal(req.Context(), principal))
	}
	writer := httptest.NewRecorder()
	handler.ServeHTTP(writer, req)
	return writer
}

func assertCapabilityEnvelope(t *testing.T, recorder *httptest.ResponseRecorder, status int, code string) capabilityEnvelope {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status = %d, want %d, body=%s", recorder.Code, status, recorder.Body.String())
	}
	var body capabilityEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid envelope: %v; body=%s", err, recorder.Body.String())
	}
	if body.Code != code {
		t.Fatalf("code = %q, want %q, body=%s", body.Code, code, recorder.Body.String())
	}
	return body
}

type fakeCapabilities struct {
	saved capabilityregistry.SaveDraftRequest
	items []capabilityregistry.Capability
}

func (f *fakeCapabilities) List(context.Context, iam.Principal, capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error) {
	if f.items != nil {
		return f.items, nil
	}
	return []capabilityregistry.Capability{{ID: "capability-a", Name: "a"}, {ID: "capability-b", Name: "b"}}, nil
}
func (f *fakeCapabilities) GetManaged(context.Context, iam.Principal, capabilityregistry.Scope, string, capabilityregistry.Kind, string) (capabilityregistry.Capability, error) {
	return capabilityregistry.Capability{}, errors.New("not implemented")
}
func (f *fakeCapabilities) GetReleaseBundle(context.Context, iam.Principal, capabilityregistry.ReleaseBundleRequest) (capabilityregistry.ReleaseBundle, error) {
	return capabilityregistry.ReleaseBundle{}, errors.New("not implemented")
}
func (f *fakeCapabilities) GetInstallableSkillBundle(context.Context, iam.Principal, capabilityregistry.ReleaseBundleRequest) (capabilityregistry.InstallableSkillBundle, error) {
	return capabilityregistry.InstallableSkillBundle{}, errors.New("not implemented")
}
func (f *fakeCapabilities) SaveDraft(_ context.Context, _ iam.Principal, request capabilityregistry.SaveDraftRequest) (capabilityregistry.Capability, error) {
	f.saved = request
	return capabilityregistry.Capability{ID: "capability-a", Name: request.Name}, nil
}
func (f *fakeCapabilities) Publish(context.Context, iam.Principal, capabilityregistry.PublishRequest) (capabilityregistry.Capability, error) {
	return capabilityregistry.Capability{ID: "capability-a"}, nil
}
func (f *fakeCapabilities) Delete(context.Context, iam.Principal, capabilityregistry.DeleteRequest) error {
	return nil
}
func (f *fakeCapabilities) Yank(context.Context, iam.Principal, capabilityregistry.MutationRequest) (capabilityregistry.Capability, error) {
	return capabilityregistry.Capability{ID: "capability-a"}, nil
}
func (f *fakeCapabilities) Deprecate(context.Context, iam.Principal, capabilityregistry.MutationRequest) (capabilityregistry.Capability, error) {
	return capabilityregistry.Capability{ID: "capability-a"}, nil
}
func (f *fakeCapabilities) Resolve(context.Context, iam.Principal, capabilityregistry.ResolveRequest) (capabilityregistry.ResolveResult, error) {
	return capabilityregistry.ResolveResult{}, nil
}

type fakeSkillWorkspace struct{}

func (fakeSkillWorkspace) Create(context.Context, iam.Principal, skillworkspace.CreateRequest) (skillworkspace.Draft, error) {
	return skillworkspace.Draft{ID: "draft-a"}, nil
}
func (fakeSkillWorkspace) Restore(context.Context, iam.Principal, skillworkspace.RestoreRequest) (skillworkspace.Draft, error) {
	return skillworkspace.Draft{ID: "draft-a"}, nil
}
func (fakeSkillWorkspace) List(context.Context, iam.Principal, skillworkspace.ListRequest) ([]skillworkspace.DraftSummary, error) {
	return []skillworkspace.DraftSummary{{ID: "draft-a"}, {ID: "draft-b"}}, nil
}
func (fakeSkillWorkspace) Get(context.Context, iam.Principal, skillworkspace.GetRequest) (skillworkspace.Draft, error) {
	return skillworkspace.Draft{ID: "draft-a"}, nil
}
func (fakeSkillWorkspace) Delete(context.Context, iam.Principal, skillworkspace.DeleteRequest) error {
	return nil
}
func (fakeSkillWorkspace) Unpublish(context.Context, iam.Principal, skillworkspace.UnpublishRequest) error {
	return nil
}
func (fakeSkillWorkspace) Save(context.Context, iam.Principal, skillworkspace.SaveRequest) (skillworkspace.Draft, error) {
	return skillworkspace.Draft{}, nil
}

func (fakeSkillWorkspace) SaveFile(context.Context, iam.Principal, skillworkspace.SaveFileRequest) (skillworkspace.Draft, error) {
	return skillworkspace.Draft{ID: "draft-a"}, nil
}
func (fakeSkillWorkspace) DeleteFile(context.Context, iam.Principal, skillworkspace.DeleteFileRequest) (skillworkspace.Draft, error) {
	return skillworkspace.Draft{ID: "draft-a"}, nil
}
func (fakeSkillWorkspace) UploadZIP(context.Context, iam.Principal, skillworkspace.UploadZIPRequest) (skillworkspace.Draft, error) {
	return skillworkspace.Draft{ID: "draft-a"}, nil
}
func (fakeSkillWorkspace) Validate(context.Context, iam.Principal, skillworkspace.ValidateRequest) (skillworkspace.Draft, error) {
	return skillworkspace.Draft{ID: "draft-a"}, nil
}
func (fakeSkillWorkspace) Publish(context.Context, iam.Principal, skillworkspace.PublishRequest) (skillworkspace.PublishResult, error) {
	return skillworkspace.PublishResult{}, nil
}

type fakeSkillSync struct{}

func (fakeSkillSync) ListSourceViews(context.Context, iam.Principal, string) ([]skillsync.SourceView, error) {
	return []skillsync.SourceView{{Source: skillsync.Source{ID: "source-a"}}, {Source: skillsync.Source{ID: "source-b"}}}, nil
}
func (fakeSkillSync) SaveSource(context.Context, iam.Principal, skillsync.SaveSourceRequest) (skillsync.Source, error) {
	return skillsync.Source{ID: "source-a"}, nil
}
func (fakeSkillSync) SyncSources(context.Context, iam.Principal, string, []string) ([]skillsync.BatchResult, error) {
	return []skillsync.BatchResult{}, nil
}

type fakeMarketplace struct {
	err         error
	listRequest assetlibrary.ListRequest
	items       []assetlibrary.Asset
	upload      assetlibrary.UploadPackageRequest
	uploadErr   error
}

func (f *fakeMarketplace) UploadPackage(_ context.Context, _ iam.Principal, request assetlibrary.UploadPackageRequest) (assetlibrary.Asset, error) {
	f.upload = request
	return assetlibrary.Asset{ID: request.AssetID}, f.uploadErr
}

func (*fakeMarketplace) Create(context.Context, iam.Principal, assetlibrary.CreateRequest) (assetlibrary.Asset, error) {
	return assetlibrary.Asset{ID: "asset-a"}, nil
}
func (*fakeMarketplace) Publish(context.Context, iam.Principal, assetlibrary.PublishRequest) (assetlibrary.Asset, error) {
	return assetlibrary.Asset{}, nil
}
func (f *fakeMarketplace) Get(context.Context, iam.Principal, string) (assetlibrary.Asset, error) {
	if len(f.items) > 0 {
		return f.items[0], nil
	}
	return assetlibrary.Asset{ID: "asset-a"}, nil
}
func (f *fakeMarketplace) List(_ context.Context, _ iam.Principal, request assetlibrary.ListRequest) ([]assetlibrary.Asset, error) {
	f.listRequest = request
	if f.items != nil {
		return f.items, nil
	}
	return []assetlibrary.Asset{{ID: "asset-a"}, {ID: "asset-b"}}, nil
}
func (f *fakeMarketplace) SaveDraft(context.Context, iam.Principal, assetlibrary.SaveDraftRequest) (assetlibrary.Asset, error) {
	if f.err != nil {
		return assetlibrary.Asset{}, f.err
	}
	return assetlibrary.Asset{ID: "asset-a"}, nil
}
func (*fakeMarketplace) Promote(context.Context, iam.Principal, assetlibrary.PromoteRequest) (assetlibrary.Asset, error) {
	return assetlibrary.Asset{ID: "asset-a"}, nil
}
func (*fakeMarketplace) DeleteDraft(context.Context, iam.Principal, assetlibrary.LifecycleRequest) error {
	return nil
}
func (*fakeMarketplace) DiscardDraft(context.Context, iam.Principal, assetlibrary.LifecycleRequest) (assetlibrary.Asset, error) {
	return assetlibrary.Asset{ID: "asset-a"}, nil
}
func (*fakeMarketplace) Unpublish(context.Context, iam.Principal, assetlibrary.LifecycleRequest) (assetlibrary.Asset, error) {
	return assetlibrary.Asset{ID: "asset-a", Status: assetlibrary.StatusUnpublished}, nil
}

type fakeToolchains struct{}

func (fakeToolchains) ListReleases(context.Context, iam.Principal) ([]toolchain.Release, error) {
	return []toolchain.Release{{ID: "toolchain-a"}, {ID: "toolchain-b"}}, nil
}

type fakeSkillWorkspaceWithItems struct {
	fakeSkillWorkspace
	items []skillworkspace.DraftSummary
}

func (f fakeSkillWorkspaceWithItems) List(context.Context, iam.Principal, skillworkspace.ListRequest) ([]skillworkspace.DraftSummary, error) {
	return f.items, nil
}

func (f fakeSkillWorkspaceWithItems) Get(context.Context, iam.Principal, skillworkspace.GetRequest) (skillworkspace.Draft, error) {
	if len(f.items) == 0 {
		return skillworkspace.Draft{ID: "draft-a"}, nil
	}
	item := f.items[0]
	return skillworkspace.Draft{ID: item.ID, Name: item.Name, Owner: item.Owner, OwnerUserID: item.OwnerUserID, UpdatedBy: item.UpdatedBy}, nil
}

func TestCapabilityAndDraftActorDisplayNamesProjection(t *testing.T) {
	t.Parallel()
	member := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceMember}}}
	adminID := "e50b22b0-774d-4e57-b807-8073e5d293d7"
	ownerID := "11111111-2222-4333-8444-555555555555"
	names := &fakePublisherNames{names: map[string]string{adminID: "Alice", ownerID: "Bob"}}
	handler := New(Config{
		Capabilities: &fakeCapabilities{items: []capabilityregistry.Capability{
			{ID: "cap-1", Name: "grafana-readonly", Owner: ownerID, OwnerUserID: ownerID, UpdatedBy: adminID},
		}},
		SkillWorkspace: fakeSkillWorkspaceWithItems{items: []skillworkspace.DraftSummary{
			{ID: "cap-1", Name: "grafana-readonly", Owner: ownerID, OwnerUserID: ownerID, UpdatedBy: adminID},
		}},
		Marketplace: &fakeMarketplace{items: []assetlibrary.Asset{
			{ID: "asset-1", AuthorUserID: ownerID, UpdatedBy: adminID, Releases: []assetlibrary.Release{{ID: "rel-1", PublishedBy: adminID}}},
		}},
		PublisherNames: names,
	})

	capBody := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/capability/list?workspaceId=workspace-a&page=1&size=10", "", member, ""), http.StatusOK, "ok")
	capFirst := capBody.Data.([]any)[0].(map[string]any)
	if capFirst["ownerDisplayName"] != "Bob" || capFirst["updatedByDisplayName"] != "Alice" {
		t.Fatalf("capability projection = %#v", capFirst)
	}

	draftBody := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/capability/skill-draft-list?workspaceId=workspace-a&page=1&size=10", "", member, ""), http.StatusOK, "ok")
	draftFirst := draftBody.Data.([]any)[0].(map[string]any)
	if draftFirst["ownerDisplayName"] != "Bob" || draftFirst["updatedByDisplayName"] != "Alice" {
		t.Fatalf("skill draft projection = %#v", draftFirst)
	}

	assetBody := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/marketplace/asset-list?scope=public&page=1&size=10", "", member, ""), http.StatusOK, "ok")
	assetFirst := assetBody.Data.([]any)[0].(map[string]any)
	if assetFirst["updatedByDisplayName"] != "Alice" {
		t.Fatalf("marketplace asset projection = %#v", assetFirst)
	}

	names.err = errors.New("lookup down")
	fallbackBody := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/capability/list?workspaceId=workspace-a&page=1&size=10", "", member, ""), http.StatusOK, "ok")
	fallbackFirst := fallbackBody.Data.([]any)[0].(map[string]any)
	if fallbackFirst["updatedBy"] != adminID || fallbackFirst["updatedByDisplayName"] != nil {
		t.Fatalf("fallback projection = %#v", fallbackFirst)
	}

	// Single skill draft get also projects ownerDisplayName / updatedByDisplayName.
	names.err = nil
	getBody := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/capability/skill-draft-get?workspaceId=workspace-a&capabilityId=cap-1", "", member, ""), http.StatusOK, "ok")
	getMap := getBody.Data.(map[string]any)
	if getMap["ownerDisplayName"] != "Bob" || getMap["updatedByDisplayName"] != "Alice" {
		t.Fatalf("skill draft get projection = %#v", getMap)
	}
}
