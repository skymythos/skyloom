package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/taskruntime"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSkyBotPersonalTaskCanonicalHTTPResult(t *testing.T) {
	t.Parallel()
	manager, store := skyBotTaskE2E(t)
	const ws, model = "personal-e2e", "gpt-fixture-subscription"
	owner := skyBotTaskMember("owner", ws)
	device := authorizeSkyBotTestDevice(t, store, owner.SubjectID)
	handler := taskruntime.New(taskruntime.Services{
		Tasks: manager.Application(), PersonalRunnerBrowser: func(r *http.Request) (identity.Principal, bool) {
			return owner, r.Header.Get("X-Test-Browser") == "yes"
		},
	})
	input := map[string]any{"workspaceId": ws, "title": "Personal text task", "modelSource": "subscription",
		"modelRef": map[string]string{"model": model}, "runtimeId": "codex", "requirementText": "text only"}
	create := "/api/v1/task/create"
	// Simulates a delegating automation caller that carries the human's effective
	// principal but does not hold that person's current Console session.
	req := taskE2ERequest(t, handler, owner, http.MethodPost, create, input, false)
	if req.Code != http.StatusForbidden {
		t.Fatalf("delegated task accepted without browser authentication: %d %s", req.Code, req.Body)
	}
	accepted := taskE2EData[map[string]string](t, taskE2ERequest(t, handler, owner, http.MethodPost, create, input, true), http.StatusAccepted)
	id := accepted["taskId"]
	if id == "" {
		t.Fatal("ordinary task creation did not return a Task ID")
	}
	job := waitSkyBotDeviceClaim(t, store, device.Token)
	if job.Runtime != skybotpersonal.RuntimeCodex || job.Usage != skybotpersonal.UsageTask || job.Model != model || job.Prompt != "text only" {
		t.Fatalf("device got the wrong Task binding: %+v", job)
	}
	const reply = "CODEX_RESULT_IN_ORIGINAL_TASK"
	if err := store.Complete(t.Context(), device.Token, job.ID, skybotpersonal.Completion{OK: true, Reply: reply}); err != nil {
		t.Fatal(err)
	}
	resultPath := "/api/v1/task/get-snapshot?workspaceId=" + ws + "&taskId=" + id
	waitSkyBotTaskResult(t, handler, owner, resultPath, id, reply)
	other := taskE2ERequest(t, handler, skyBotTaskMember("other", ws), http.MethodGet, resultPath, nil, false)
	if other.Code < 400 || bytes.Contains(other.Body.Bytes(), []byte(reply)) {
		t.Fatalf("another member could read the personal Task: %d %s", other.Code, other.Body)
	}
}

func skyBotTaskE2E(t *testing.T) (*remotetask.Manager, *skybotpersonal.Store) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id)
		VALUES('personal-e2e','Personal',false,now(),now(),'00000000-0000-4000-8000-000000000001')`); err != nil {
		t.Fatal(err)
	}
	repository, err := remotetask.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	store := skybotpersonal.NewStore(pool)
	if err := store.Migrate(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	manager, err := remotetask.New(t.Context(), remotetask.Config{
		Repository: repository, Provider: &executionFakeProvider{name: "e2e"},
		ModelPolicies: noPersonalTaskModelPolicy{}, RunnerTokenKey: bytes.Repeat([]byte{1}, 32),
		AuthorizeCreation: func(ctx context.Context, _ remotetask.CreateRequest) (context.Context, error) { return ctx, nil },
		ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{}, errors.New("unexpected cloud model lookup for personal task")
		},
		ResolveGit: func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
			return gitconnector.ResolvedCredential{}, errors.New("unexpected cloud repository lookup for personal task")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.SetPersonalTaskExecutor(store); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	return manager, store
}

type noPersonalTaskModelPolicy struct{}

func (noPersonalTaskModelPolicy) ListModelPolicies(context.Context, identity.Principal, string) ([]modelpolicy.ModelPolicy, error) {
	return nil, nil
}

func skyBotTaskMember(user, workspace string) identity.Principal {
	return identity.Principal{SubjectID: user, Status: identity.UserActive, WorkspaceIDs: []string{workspace},
		Memberships: []identity.Membership{{WorkspaceID: workspace, Role: identity.WorkspaceMember}}}
}

func waitSkyBotTaskResult(t *testing.T, handler http.Handler, owner identity.Principal, path, id, reply string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		result := taskE2EData[taskcontract.Snapshot](t, taskE2ERequest(t, handler, owner, http.MethodGet, path, nil, false), http.StatusOK)
		if result.TaskID == id && result.Status == taskcontract.TaskCompleted && result.PersonalSubscription != nil && result.PersonalSubscription.Result == reply {
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("Task result was not returned through the original record: %+v", result)
		}
	}
}

func taskE2ERequest(t *testing.T, handler http.Handler, principal identity.Principal, method, path string, input any, browser bool) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(identity.WithPrincipal(t.Context(), principal), method, path, bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", "personal-task-e2e")
	if browser {
		r.Header.Set("X-Test-Browser", "yes")
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func taskE2EData[T any](t *testing.T, w *httptest.ResponseRecorder, status int) T {
	t.Helper()
	if w.Code != status {
		t.Fatalf("HTTP %d, want %d: %s", w.Code, status, w.Body)
	}
	var value struct {
		Data T `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return value.Data
}
