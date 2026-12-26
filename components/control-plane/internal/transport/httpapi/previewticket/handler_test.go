package previewticket

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/previewtoken"
)

type stubManagedLookup struct {
	owners map[string]string
}

func (s stubManagedLookup) LookupSandboxOwner(_ context.Context, clusterID, sandboxID string) (string, string, bool, error) {
	if ws, ok := s.owners[clusterID+"~"+sandboxID]; ok {
		return ws, "", true, nil
	}
	if clusterID == "" {
		if ws, ok := s.owners[sandboxID]; ok {
			return ws, "", true, nil
		}
	}
	return "", "", false, nil
}

type stubTaskLookup struct {
	owners map[string]string
}

func (s stubTaskLookup) LookupSandboxWorkspace(clusterID, sandboxID string) (string, string, bool) {
	if ws, ok := s.owners[clusterID+"~"+sandboxID]; ok {
		return ws, "", true
	}
	if ws, ok := s.owners[sandboxID]; ok {
		return ws, "", true
	}
	return "", "", false
}

type stubTaskHandles struct {
	handles []sandbox.Handle
}

func (s stubTaskHandles) List(context.Context) ([]sandbox.Handle, error) {
	return s.handles, nil
}

type stubDevLookup struct {
	owned map[string]string
}

func (s stubDevLookup) OwnsSandbox(_ context.Context, userID, sandboxID string) (bool, error) {
	return s.owned[userID] == sandboxID, nil
}

func TestPreviewTicketIssuesValidTokenAndBlocksForbiddenTargets(t *testing.T) {
	t.Parallel()
	const signingKey = "preview-signing-key-32-bytes-minimum!!"
	h, err := New(Config{
		PreviewBaseURL: "http://preview.fusion.localhost:18083",
		ConsoleHost:    "console.fusion.localhost",
		SigningKey:     []byte(signingKey),
		TTL:            15 * time.Minute,
		AuthorizeSandbox: NewSandboxAuthorizer(SandboxAuthorizerDeps{
			ManagedRuns: stubManagedLookup{owners: map[string]string{"sb-99": "ws-1", "cluster-a~e2b-77": "ws-2"}},
			TaskHandles: stubTaskHandles{},
			Tasks:       stubTaskLookup{owners: map[string]string{"task-sb": "ws-1"}},
			Development: stubDevLookup{owned: map[string]string{"u-1": "dev-1"}},
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, OpenPath+"?sandboxId=sb1&port=3000", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauth.Code)
	}

	authedCtx := iam.WithPrincipal(t.Context(), iam.Principal{
		SubjectID:    "u-1",
		WorkspaceIDs: []string{"ws-1"},
	})

	blocked := httptest.NewRecorder()
	h.ServeHTTP(blocked, httptest.NewRequest(http.MethodGet, OpenPath+"?sandboxId=sb-99&port=49983", nil).WithContext(authedCtx))
	if blocked.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for 49983, got %d", blocked.Code)
	}

	crossTenant := httptest.NewRecorder()
	crossReq := httptest.NewRequest(http.MethodPost, SessionPath, strings.NewReader(`{"sandboxId":"cluster-a~e2b-77","port":3000}`)).WithContext(authedCtx)
	crossReq.Header.Set("Content-Type", "application/json")
	crossReq.Host = "console.fusion.localhost:18080"
	h.ServeHTTP(crossTenant, crossReq)
	if crossTenant.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-workspace sandbox, got %d body=%s", crossTenant.Code, crossTenant.Body.String())
	}

	unknown := httptest.NewRecorder()
	unknownReq := httptest.NewRequest(http.MethodGet, OpenPath+"?sandboxId=unknown-sb&port=3000", nil).WithContext(authedCtx)
	unknownReq.Host = "console.fusion.localhost:18080"
	h.ServeHTTP(unknown, unknownReq)
	if unknown.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unknown sandbox, got %d", unknown.Code)
	}

	postRec := httptest.NewRecorder()
	postReq := httptest.NewRequest(http.MethodPost, SessionPath, strings.NewReader(`{"sandboxId":"sb-99","port":3000}`)).WithContext(authedCtx)
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Host = "console.fusion.localhost:18080"
	h.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST preview-sessions code=%d body=%s", postRec.Code, postRec.Body.String())
	}
	var env struct {
		Data struct {
			PreviewURL string `json:"previewUrl"`
		} `json:"data"`
	}
	if err := json.Unmarshal(postRec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(env.Data.PreviewURL)
	if err != nil || parsed.Host != "preview.fusion.localhost:18083" {
		t.Fatalf("unexpected previewUrl: %q", env.Data.PreviewURL)
	}
	ticket := parsed.Query().Get(previewtoken.TicketQueryParam)
	if err := previewtoken.Verify([]byte(signingKey), ticket, "sb-99", 3000, time.Now()); err != nil {
		t.Fatalf("issued ticket failed verification: %v", err)
	}

	openRec := httptest.NewRecorder()
	openReq := httptest.NewRequest(http.MethodGet, OpenPath+"?sandboxId=dev-1&port=3000", nil).WithContext(authedCtx)
	openReq.Host = "console.fusion.localhost:18080"
	h.ServeHTTP(openRec, openReq)
	if openRec.Code != http.StatusFound || !strings.HasPrefix(openRec.Header().Get("Location"), "http://preview.fusion.localhost:18083/preview/dev-1/3000/?") {
		t.Fatalf("open redirect code=%d loc=%q", openRec.Code, openRec.Header().Get("Location"))
	}

	noAuthz, err := New(Config{
		PreviewBaseURL: "http://preview.fusion.localhost:18083",
		ConsoleHost:    "console.fusion.localhost",
		SigningKey:     []byte(signingKey),
	})
	if err != nil {
		t.Fatal(err)
	}
	failClosed := httptest.NewRecorder()
	failReq := httptest.NewRequest(http.MethodGet, OpenPath+"?sandboxId=sb-99&port=3000", nil).WithContext(authedCtx)
	failReq.Host = "console.fusion.localhost:18080"
	noAuthz.ServeHTTP(failClosed, failReq)
	if failClosed.Code != http.StatusForbidden {
		t.Fatalf("expected fail-closed 403 without AuthorizeSandbox, got %d", failClosed.Code)
	}
}
