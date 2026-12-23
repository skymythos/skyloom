package knowledgesync

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	idempotencytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotencytest"
	openapikeyhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/openapikey"
)

func tokenTestRequest(t *testing.T, mux http.Handler, token, body, key string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-sync/import", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	out := httptest.NewRecorder()
	mux.ServeHTTP(out, req)
	return out
}

func issueSyncKey(t *testing.T, f *knowledgeSyncApplicationFixture, taskID string, days int) openapikey.CreatedKey {
	t.Helper()
	created, err := f.openApiKeys.Create(t.Context(), f.owner, openapikey.CreateInput{
		WorkspaceID:   knowledgeSyncApplicationWorkspace,
		Name:          "Sync Import Key",
		ExpiresInDays: &days,
		Grants: []openapikey.Grant{{
			Scope:        openapikey.ScopeKnowledgeSyncImport,
			ResourceType: openapikey.ResourceKnowledgeSyncTask,
			ResourceIDs:  []string{taskID},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func TestKnowledgeSyncImportOpenApiKeyHTTP(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	task := f.save(t, f.apiRequest())
	created := issueSyncKey(t, f, task.ID, 90)
	h := SyncHTTP{Service: f.service}
	mux := http.NewServeMux()
	session := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(iam.WithPrincipal(r.Context(), f.owner)))
		})
	}
	RegisterSyncRoutes(mux, h, session, h.ImportMiddleware(session, idempotencytest.NewMemoryStore()))
	payload, _ := json.Marshal(knowledgeSyncImportRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, TaskID: task.ID, ExternalDocumentID: "record", Title: "Title", Content: "body"})
	body := string(payload)
	first := tokenTestRequest(t, mux, created.Token, body, "key")
	if first.Code != http.StatusOK || len(f.documents(t)) != 1 {
		t.Fatalf("first status=%d body=%s", first.Code, first.Body.String())
	}
	replay := tokenTestRequest(t, mux, created.Token, body, "key")
	if replay.Code != http.StatusOK || replay.Header().Get("Idempotency-Replayed") != "true" || f.backend.publishes != 1 {
		t.Fatalf("replay status=%d", replay.Code)
	}
	if got := tokenTestRequest(t, mux, created.Token, strings.Replace(body, "body", "changed", 1), "key"); got.Code != http.StatusConflict {
		t.Fatalf("conflict=%d", got.Code)
	}
	if got := tokenTestRequest(t, mux, "wrong", body, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("wrong with session=%d", got.Code)
	}
	if got := tokenTestRequest(t, mux, created.Token, strings.Replace(body, task.ID, "other", 1), ""); got.Code != http.StatusForbidden {
		t.Fatalf("cross task=%d", got.Code)
	}
	if got := tokenTestRequest(t, mux, created.Token, strings.Replace(body, knowledgeSyncApplicationWorkspace, "other", 1), ""); got.Code != http.StatusForbidden {
		t.Fatalf("cross workspace=%d", got.Code)
	}
	rotated, err := f.openApiKeys.Rotate(t.Context(), f.owner, openapikey.RotateInput{WorkspaceID: knowledgeSyncApplicationWorkspace, KeyID: created.Key.ID, ExpectedRevision: created.Key.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if got := tokenTestRequest(t, mux, created.Token, body, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("old=%d", got.Code)
	}
	if got := tokenTestRequest(t, mux, rotated.Token, body, "key"); got.Code != http.StatusOK || got.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("same key id preserves idempotency actor: status=%d replayed=%q", got.Code, got.Header().Get("Idempotency-Replayed"))
	}
	if _, err = f.openApiKeys.Revoke(t.Context(), f.owner, knowledgeSyncApplicationWorkspace, rotated.Key.ID, rotated.Key.Revision); err != nil {
		t.Fatal(err)
	}
	if got := tokenTestRequest(t, mux, rotated.Token, body, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("revoked=%d", got.Code)
	}
}

func TestKnowledgeSyncLegacyKskTargetHashAndLifecycle(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	task := f.save(t, f.apiRequest())
	root, err := f.repository.GetRoot(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw := "ksk_" + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	sum := sha256.Sum256([]byte(raw))
	now := time.Now().UTC()
	_, err = f.openApiKeyStore.Create(t.Context(), openapikey.CreateRecordInput{
		Key: openapikey.Key{
			ID:                "key-ksk-1",
			WorkspaceID:       knowledgeSyncApplicationWorkspace,
			Name:              "Legacy KSK",
			DisplayPrefix:     "ksk_........",
			HashScheme:        openapikey.HashSchemeLegacyKsk,
			Revision:          1,
			CreatedBy:         f.owner.SubjectID,
			CreatedAt:         now,
			ExpiresAt:         now.Add(24 * time.Hour),
			LegacySource:      "document_sync_import_tokens",
			LegacyConstraints: &openapikey.LegacyConstraints{TargetHash: knowledgeSyncTargetHash(root)},
			Grants: []openapikey.Grant{{
				Scope:        openapikey.ScopeKnowledgeSyncImport,
				ResourceType: openapikey.ResourceKnowledgeSyncTask,
				ResourceIDs:  []string{task.ID},
			}},
		},
		SecretHash: sum[:],
	})
	if err != nil {
		t.Fatal(err)
	}
	caller, err := f.openApiKeys.Authenticate(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	ctx := openapikeyhttp.WithRawBearer(openapikey.WithCaller(t.Context(), caller), raw)
	if err = f.service.validateImportGrant(ctx, root); err != nil {
		t.Fatalf("valid legacy_ksk failed: %v", err)
	}
	// 篡改同步目标目录后，存量 LegacyConstraints.TargetHash 必须拒绝导入。
	root.Task.FolderPath = "tampered-folder"
	if err = f.service.validateImportGrant(ctx, root); !errors.Is(err, openapikey.ErrResourceForbidden) {
		t.Fatalf("changed target: %v", err)
	}
	root.Task.FolderPath = "synced"
	root.Paused = true
	if err = f.service.validateImportGrant(ctx, root); !errors.Is(err, openapikey.ErrResourceForbidden) {
		t.Fatalf("paused task: %v", err)
	}
	root.Paused = false
	root.Task.Deleted = true
	if err = f.service.validateImportGrant(ctx, root); !errors.Is(err, openapikey.ErrResourceForbidden) {
		t.Fatalf("deleted task: %v", err)
	}
	root.Task.Deleted = false
	if err = f.identityRepository.UpsertMembership(ctx, iam.Membership{UserID: f.owner.SubjectID, WorkspaceID: knowledgeSyncApplicationWorkspace, OrganizationID: iam.DefaultOrganizationID, Role: iam.WorkspaceMember}); err != nil {
		t.Fatal(err)
	}
	if err = f.service.validateImportGrant(ctx, root); !errors.Is(err, openapikey.ErrOwnerInactive) {
		t.Fatalf("downgraded creator: %v", err)
	}
}
