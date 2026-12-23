package skybotpersonal

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	store "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
)

type runnerFixture struct {
	runnerStore
	submitted store.Inference
	owner     string
	job       *store.Job
	complete  store.Completion
	canceled  string
}

func (f *runnerFixture) Submit(_ context.Context, owner string, input store.Inference) (store.Job, error) {
	f.owner, f.submitted = owner, input
	return store.Job{ID: "assigned"}, nil
}

func (f *runnerFixture) Claim(_ context.Context, token string) (*store.Job, error) {
	if token != "device-credential" {
		return nil, store.ErrUnauthorized
	}
	return f.job, nil
}

func (f *runnerFixture) ActiveJob(ctx context.Context, token, id string) (*store.Job, error) {
	job, err := f.Claim(ctx, token)
	if job != nil && job.ID != id {
		return nil, err
	}
	return job, err
}

func (f *runnerFixture) Cancel(_ context.Context, _, id string) error {
	f.canceled = id
	return nil
}

func (f *runnerFixture) Complete(_ context.Context, _, _ string, value store.Completion) error {
	f.complete = value
	return nil
}

func (f *runnerFixture) Status(_ context.Context, owner string) (store.Status, error) {
	f.owner = owner
	return store.Status{Enabled: true, Models: []store.Model{}}, nil
}

func TestSubscriptionRequestsAreBoundToHumanSkyBotChatAndTask(t *testing.T) {
	fixture := &runnerFixture{}
	mux := runnerMux(fixture, runnerPrincipal("owner"), nil)
	invoke := func(path, body string) *httptest.ResponseRecorder {
		return requestRunner(t, mux, http.MethodPost, path, body, "")
	}
	chat := inputBody("workspace", "", "")
	if rec := invoke("chat/run", chat); rec.Code != http.StatusAccepted {
		t.Fatalf("chat failed: %d %s", rec.Code, rec.Body)
	}
	if fixture.submitted.Usage != "skybot-chat" || fixture.submitted.Runtime != "pi" || fixture.owner != "owner" {
		t.Fatalf("chat was not frozen to the authenticated owner and Pi: %+v", fixture.submitted)
	}
	if rec := invoke("task/run", inputBody("workspace", "codex", "")); rec.Code != http.StatusAccepted {
		t.Fatalf("task failed: %d %s", rec.Code, rec.Body)
	}
	if fixture.submitted.Usage != "skybot-task" || fixture.submitted.Runtime != "codex" {
		t.Fatalf("task did not retain its runtime: %+v", fixture.submitted)
	}
	for path, body := range map[string]string{
		"task/run":       inputBody("other", "codex", ""),
		"chat/run":       inputBody("workspace", "", ","+`"usage":"automation"`),
		"automation/run": chat,
	} {
		if rec := invoke(path, body); rec.Code < 400 {
			t.Fatalf("non-SkyBot request returned %d for %s", rec.Code, path)
		}
	}
	principal := runnerPrincipal("service")
	principal.Kind = iam.UserKindService
	if rec := requestRunner(t, runnerMux(fixture, principal, nil), http.MethodPost, "chat/run", chat, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("service user returned %d", rec.Code)
	}
}

func TestDeviceClaimRevalidatesCurrentWorkspace(t *testing.T) {
	fixture := &runnerFixture{job: &store.Job{
		ID: "job-1", Kind: "inference", Usage: "skybot-task", Runtime: "codex",
		Model: "model", OwnerID: "owner", WorkspaceID: "workspace", Prompt: "private prompt",
	}}
	resolve := func(_ context.Context, subject string) (iam.Principal, error) {
		return runnerPrincipal(subject), nil
	}
	mux := runnerMux(fixture, runnerPrincipal("wrong"), resolve)
	if rec := requestRunner(t, mux, http.MethodPost, "device/claim", "{}", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("browser identity authorized a device, code %d", rec.Code)
	}
	rec := requestRunner(t, mux, http.MethodPost, "device/claim", "{}", "device-credential")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "private prompt") || strings.Contains(rec.Body.String(), "workspace") {
		t.Fatalf("unexpected device claim %d %s", rec.Code, rec.Body)
	}
	fixture.job.WorkspaceID = "other"
	rec = requestRunner(t, mux, http.MethodPost, "device/claim", "{}", "device-credential")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "private prompt") || fixture.complete.Error != "unauthorized" {
		t.Fatalf("revoked workspace claim leaked prompt: %d %s", rec.Code, rec.Body)
	}
	rec = requestRunner(t, mux, http.MethodPost, "device/claim", `{"activeJobId":"job-1"}`, "device-credential")
	if rec.Code != http.StatusOK || fixture.canceled != "job-1" || !strings.Contains(rec.Body.String(), `"cancelActive":true`) {
		t.Fatalf("revoked workspace did not cancel the in-flight job: %d %s", rec.Code, rec.Body)
	}
}

func TestStatusOwnerComesFromTheSession(t *testing.T) {
	fixture := &runnerFixture{}
	mux := runnerMux(fixture, runnerPrincipal("owner"), nil)
	rec := requestRunner(t, mux, http.MethodGet, "status?owner=other", "", "")
	if rec.Code != http.StatusOK || fixture.owner != "owner" || !strings.Contains(rec.Body.String(), `"enabled":true`) {
		t.Fatalf("unexpected status for %s: %d %s", fixture.owner, rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("personal connection status can be cached")
	}
}

func runnerPrincipal(id string) iam.Principal {
	return iam.Principal{SubjectID: id, Memberships: []iam.Membership{{WorkspaceID: "workspace", Role: iam.WorkspaceAdmin}}}
}

func runnerMux(fixture runnerStore, principal iam.Principal, resolve activePrincipal) *http.ServeMux {
	mux := http.NewServeMux()
	New(fixture, resolve).Register(mux, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(iam.WithPrincipal(r.Context(), principal)))
		})
	})
	return mux
}

func requestRunner(t *testing.T, mux *http.ServeMux, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, prefix+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "request")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func inputBody(workspace, runtime, extra string) string {
	return fmt.Sprintf(`{"workspaceId":%q,"runtime":%q,"model":"gpt-test","prompt":"test"%s}`, workspace, runtime, extra)
}
