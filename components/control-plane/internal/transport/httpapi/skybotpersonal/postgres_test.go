package skybotpersonal

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	store "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresBrowserDeviceChatAndTask(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	db := store.NewStore(pool)
	if err := db.Migrate(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	fixture := deviceHTTP{t: t, mux: runnerMux(db, runnerPrincipal("owner"), func(_ context.Context, subject string) (iam.Principal, error) {
		return runnerPrincipal(subject), nil
	})}
	fixture.connect()

	for _, kind := range []struct {
		usage, runtime, route string
	}{
		{store.UsageChat, store.RuntimePi, "chat/run"},
		{store.UsageTask, store.RuntimeCodex, "task/run"},
	} {
		body := inputBody("workspace", kind.runtime, "")
		accepted := deviceCall[map[string]string](fixture, http.MethodPost, kind.route, body, http.StatusAccepted)
		job := deviceCall[claimResult](fixture, http.MethodPost, "device/claim", "{}", http.StatusOK).Job
		if job == nil || job.Usage != kind.usage || job.Runtime != kind.runtime || job.ID != accepted["jobId"] || job.Prompt != "test" {
			t.Fatalf("device received a different execution intent: %+v", job)
		}
		deviceCall[any](fixture, http.MethodPost, "device/complete", fmt.Sprintf(`{"jobId":%q,"ok":true,"reply":"verified"}`, job.ID), http.StatusOK)
		finished := deviceCall[map[string]any](fixture, http.MethodGet, "result?workspaceId=workspace&jobId="+job.ID, "", http.StatusOK)
		if finished["state"] != "finished" || finished["reply"] != "verified" {
			t.Fatalf("unexpected terminal state: %v", finished)
		}
	}
	unsupported := requestRunner(t, fixture.mux, http.MethodPost, "task/run", `{"workspaceId":"workspace","runtime":"codex","model":"pi-only","prompt":"test"}`, "")
	if unsupported.Code != http.StatusConflict {
		// The original key was reserved for a different Task by the normal submit path.
		t.Fatalf("same task key accepted a different model: %d", unsupported.Code)
	}
	req := httptest.NewRequest(http.MethodPost, prefix+"task/run", strings.NewReader(`{"workspaceId":"workspace","runtime":"codex","model":"pi-only","prompt":"test"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "different-task")
	rec := httptest.NewRecorder()
	fixture.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("Codex accepted a model absent from its subscription catalog: %d", rec.Code)
	}
	if rec := requestRunner(t, fixture.mux, http.MethodPost, "automation/run", inputBody("workspace", "codex", ""), ""); rec.Code < 400 {
		t.Fatalf("automation route unexpectedly available: %d", rec.Code)
	}
}

type deviceHTTP struct {
	t     *testing.T
	mux   *http.ServeMux
	token string
}

func (f *deviceHTTP) connect() {
	f.t.Helper()
	pairing := deviceCall[store.Pairing](*f, http.MethodPost, "pair", "{}", http.StatusCreated)
	f.token = deviceCall[store.Device](*f, http.MethodPost, "device/pair", fmt.Sprintf(`{"code":%q}`, pairing.Code), http.StatusCreated).Token
	empty := deviceCall[claimResult](*f, http.MethodPost, "device/claim", "{}", http.StatusOK)
	if empty.Job != nil {
		f.t.Fatal("pairing alone unexpectedly dispatched a job")
	}
	deviceCall[any](*f, http.MethodPost, "connect", "{}", http.StatusAccepted)
	job := deviceCall[claimResult](*f, http.MethodPost, "device/claim", "{}", http.StatusOK).Job
	if job == nil || job.Kind != store.KindConnect {
		f.t.Fatal("device did not receive explicit authorization command")
	}
	response := fmt.Sprintf(`{"jobId":%q,"ok":true,"connected":true,"models":[{"id":"gpt-test","displayName":"Test","runtimes":["pi","codex"]},{"id":"pi-only","displayName":"Pi only","runtimes":["pi"]}]}`, job.ID)
	deviceCall[any](*f, http.MethodPost, "device/complete", response, http.StatusOK)
	status := deviceCall[store.Status](*f, http.MethodGet, "status", "", http.StatusOK)
	if !status.Online || !status.Connected || len(status.Models) != 2 {
		f.t.Fatalf("models were not projected: %+v", status)
	}
}

func deviceCall[T any](f deviceHTTP, method, route, body string, expected int) T {
	f.t.Helper()
	rec := requestRunner(f.t, f.mux, method, route, body, f.token)
	if rec.Code != expected {
		f.t.Fatalf("unexpected %s status %d, expected %d: %s", route, rec.Code, expected, rec.Body)
	}
	var envelope struct {
		Code string `json:"code"`
		Data T      `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil || envelope.Code != "ok" {
		f.t.Fatalf("invalid %s response: %v", route, err)
	}
	return envelope.Data
}
