package taskruntime

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

type queryObservabilityRuns struct{ query observabilityrun.Query }

func (s *queryObservabilityRuns) ListObservabilityRuns(context.Context, string) ([]observabilityrun.Run, error) {
	return nil, nil
}
func (s *queryObservabilityRuns) ResolveObservabilityRunByTask(context.Context, string, string) (observabilityrun.Run, error) {
	return observabilityrun.Run{}, observabilityrun.ErrRunNotFound
}
func (s *queryObservabilityRuns) GetObservabilityRun(context.Context, string, string) (taskcontract.ObservabilityRunDetail, error) {
	return taskcontract.ObservabilityRunDetail{}, observabilityrun.ErrRunNotFound
}
func (s *queryObservabilityRuns) PurgeObservabilityRun(context.Context, string, string, string) error {
	return nil
}
func (s *queryObservabilityRuns) QueryObservabilityRuns(_ context.Context, q observabilityrun.Query) (observabilityrun.Page, error) {
	s.query = q
	return observabilityrun.Page{}, nil
}
func (s *queryObservabilityRuns) QueryObservabilitySessions(_ context.Context, q observabilityrun.Query) (observabilityrun.SessionPage, error) {
	s.query = q
	return observabilityrun.SessionPage{}, nil
}
func (s *queryObservabilityRuns) WorkspaceObservability(_ context.Context, q observabilityrun.Query, _ *time.Location, _ time.Duration) (observabilityrun.WorkspaceReport, error) {
	s.query = q
	return observabilityrun.WorkspaceReport{Buckets: []observabilityrun.Bucket{}, Models: []observabilityrun.ModelCost{}}, nil
}
func (*queryObservabilityRuns) ObservabilityStatus(context.Context) map[string]any {
	return map[string]any{}
}

type failingObservabilityRuns struct{}

func (failingObservabilityRuns) ListObservabilityRuns(context.Context, string) ([]observabilityrun.Run, error) {
	return nil, errors.New("run index unavailable")
}
func (failingObservabilityRuns) ResolveObservabilityRunByTask(context.Context, string, string) (observabilityrun.Run, error) {
	return observabilityrun.Run{}, errors.New("run index unavailable")
}
func (failingObservabilityRuns) GetObservabilityRun(context.Context, string, string) (taskcontract.ObservabilityRunDetail, error) {
	return taskcontract.ObservabilityRunDetail{}, errors.New("run index unavailable")
}
func (failingObservabilityRuns) PurgeObservabilityRun(context.Context, string, string, string) error {
	return errors.New("run index unavailable")
}

type countingObservability struct{ calls int }

func (s *countingObservability) Observability(context.Context, string, string) (observability.Report, error) {
	s.calls++
	return observability.Report{}, nil
}

type countingContent struct{ calls int }

func (s *countingContent) ObservabilityContent(context.Context, string, string) (observability.Content, error) {
	s.calls++
	return observability.Content{}, nil
}

func TestLegacyObservabilityFailsClosedWhenRunOwnerCannotResolve(t *testing.T) {
	metadata, content := &countingObservability{}, &countingContent{}
	handler := New(Services{Tasks: taskcontract.Application{Observability: metadata, ObservabilityRuns: failingObservabilityRuns{}}, ObservabilityContent: content})
	for _, test := range []struct {
		path string
		body string
	}{
		{path: "/api/v1/observability/task-trace", body: `{"workspaceId":"w","taskId":"turn-private"}`},
		{path: "/api/v1/observability/task-content", body: `{"workspaceId":"w","taskId":"turn-private","reveal":true}`},
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, authenticatedRequest(http.MethodPost, test.path, []byte(test.body)))
		if recorder.Code != http.StatusInternalServerError {
			t.Fatalf("%s status=%d body=%s", test.path, recorder.Code, recorder.Body.String())
		}
		assertCode(t, recorder, "observability.run_resolve_failed")
	}
	if metadata.calls != 0 || content.calls != 0 {
		t.Fatalf("protected backend was reached: metadata=%d content=%d", metadata.calls, content.calls)
	}
}

func TestWorkspaceAggregationCarriesOwnerFilterBeforeQuery(t *testing.T) {
	service := &queryObservabilityRuns{}
	handler := New(Services{Tasks: taskcontract.Application{ObservabilityRuns: service}})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authenticatedRequest(http.MethodGet, "/api/v1/observability/workspace-overview?workspaceId=w&from=2026-09-01T00%3A00%3A00Z&to=2026-09-02T00%3A00%3A00Z&timezone=Asia%2FShanghai&scope=all", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if service.query.OwnerUserID != "user-1" || service.query.WorkspaceID != "w" || !service.query.From.Equal(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("query=%#v", service.query)
	}
}

func TestSessionFilterSelectsOwnedPersistentConversationKinds(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/v1/observability/sessions-list?workspaceId=w&from=2026-09-01T00%3A00%3A00Z&to=2026-09-02T00%3A00%3A00Z", nil)
	values, err := decode.Query(request, decode.Spec{Fields: observabilityFilterFields})
	if err != nil {
		t.Fatal(err)
	}
	filter, _, _, err := observabilityFilter(values, "user-1", true)
	if err != nil {
		t.Fatal(err)
	}
	if !filter.SessionOnly || filter.OwnerUserID != "user-1" || filter.WorkloadKind != "" {
		t.Fatalf("filter=%#v", filter)
	}
}

// 已退役的助手范围和助手筛选不再被接受。
func TestRetiredAssistantScopeAndFilterAreRejected(t *testing.T) {
	service := &queryObservabilityRuns{}
	handler := New(Services{Tasks: taskcontract.Application{ObservabilityRuns: service}})
	for _, query := range []string{"scope=agent_cowork", "agentCoworkId=acw-1"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, authenticatedRequest(http.MethodGet, "/api/v1/observability/runs-list?workspaceId=w&from=2026-09-01T00%3A00%3A00Z&to=2026-09-02T00%3A00%3A00Z&"+query, nil))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s: status=%d body=%s", query, recorder.Code, recorder.Body.String())
		}
	}
}

func TestTaskContextReturnsPaginatedContextReport(t *testing.T) {
	metadata := &countingObservability{}
	handler := New(Services{Tasks: taskcontract.Application{Observability: metadata}})
	request := authenticatedRequest(http.MethodPost, "/api/v1/observability/task-context", []byte(`{"workspaceId":"w","taskId":"task-1","limit":20,"offset":0}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, want := range []string{`"requests":[]`, `"offset":0`, `"limit":20`, `"total":0`} {
		if !strings.Contains(body, want) {
			t.Fatalf("task-context response missing %s: %s", want, body)
		}
	}
	if metadata.calls != 1 {
		t.Fatalf("observability calls = %d, want 1", metadata.calls)
	}
}

func TestWorkspaceOverviewSupportsManagedAgentScopeAndWorkloadFilter(t *testing.T) {
	service := &queryObservabilityRuns{}
	handler := New(Services{Tasks: taskcontract.Application{ObservabilityRuns: service}})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authenticatedRequest(http.MethodGet, "/api/v1/observability/workspace-overview?workspaceId=w&from=2026-09-01T00%3A00%3A00Z&to=2026-09-02T00%3A00%3A00Z&scope=managed_agent&workloadId=ma-1", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if service.query.WorkloadKind != observabilityrun.WorkloadKindManagedAgent || service.query.WorkloadID != "ma-1" {
		t.Fatalf("unexpected query=%#v", service.query)
	}
}
