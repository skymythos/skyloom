package agentshttp

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// readStore 记录运行列表的查询，并保存草稿。
type readStore struct {
	agentsservice.Store
	query agentsservice.RunQuery
	page  agentsservice.RunPage
}

func (s *readStore) ListRuns(_ context.Context, query agentsservice.RunQuery) (agentsservice.RunPage, error) {
	s.query = query
	return s.page, nil
}
func (s *readStore) GetDefinition(context.Context, string, string) (automation.Definition, error) {
	return automation.Definition{}, agentsservice.ErrNotFound
}
func (s *readStore) SaveDefinition(_ context.Context, def automation.Definition, _ uint64) (automation.Definition, error) {
	return def, nil
}

func serveRead(h Handler, method, path, body string, p iam.Principal) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r = r.WithContext(iam.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestFlowSummaryListReturnsOverviews(t *testing.T) {
	published := uint64(2)
	h := Handler{Service: &agentsservice.Service{Lifecycle: &fakeLifecycle{published: &published}}}
	w := serveRead(h, "GET", "/api/v1/cowork/flow-summary-list?workspaceId=w", "", workspaceMember())
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"publishedRevision":2`) || !strings.Contains(w.Body.String(), `"lastRun":null`) || !strings.Contains(w.Body.String(), `"total":1`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = serveRead(h, "GET", "/api/v1/cowork/flow-summary-list?workspaceId=other", "", workspaceMember()); w.Code != 403 {
		t.Fatal(w.Code, w.Body.String())
	}
	h = Handler{Service: &agentsservice.Service{}}
	if w = serveRead(h, "GET", "/api/v1/cowork/flow-summary-list?workspaceId=w", "", workspaceMember()); w.Code != 503 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestRunListReadsFiltersAndReturnsNextCursor(t *testing.T) {
	cursor := agentsservice.EncodeRunCursor(agentsservice.RunCursor{CreatedAt: "2026-10-09T00:00:00Z", ID: "run-9"})
	done := "Done"
	usage := &automation.Usage{InputTokens: 20, OutputTokens: 10, CostMicros: 700000, CostKnown: false}
	store := &readStore{page: agentsservice.RunPage{Runs: []agentsservice.RunListItem{{Run: automation.Run{ID: "run-8", DefinitionName: "Flow", ActiveMillis: 65000, Usage: usage}, ConclusionText: &done}}, NextCursor: "next"}}
	h := Handler{Service: &agentsservice.Service{Store: store}}
	w := serveRead(h, "GET", "/api/v1/cowork/run-list?workspaceId=w&definitionId=d&status=failed&status=waiting&limit=20&before="+cursor, "", workspaceMember())
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var body struct {
		Data       []agentsservice.RunListItem `json:"data"`
		Total      int                         `json:"total"`
		NextCursor string                      `json:"nextCursor"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Total != 1 || body.NextCursor != "next" || body.Data[0].DefinitionName != "Flow" ||
		!strings.Contains(w.Body.String(), `"conclusion":"Done"`) {
		t.Fatal(w.Body.String(), err)
	}
	if !reflect.DeepEqual(body.Data[0].Usage, usage) || body.Data[0].ActiveMillis != 65000 {
		t.Fatal("recorded metrics missing", w.Body.String())
	}
	want := agentsservice.RunQuery{WorkspaceID: "w", DefinitionID: "d", Statuses: []string{"failed", "waiting"}, Limit: 20, Before: &agentsservice.RunCursor{CreatedAt: "2026-10-09T00:00:00Z", ID: "run-9"}}
	if !reflect.DeepEqual(store.query, want) {
		t.Fatalf("query = %#v", store.query)
	}
	store.page.NextCursor, store.page.Runs[0].ConclusionText = "", nil
	if w = serveRead(h, "GET", "/api/v1/cowork/run-list?workspaceId=w", "", workspaceMember()); w.Code != 200 || strings.Contains(w.Body.String(), "nextCursor") ||
		!strings.Contains(w.Body.String(), `"conclusion":null`) || store.query.Limit != agentsservice.MaxRunPage {
		t.Fatal("default list changed", w.Body.String(), store.query)
	}
	if w = serveRead(h, "GET", "/api/v1/cowork/run-list?workspaceId=w&limit=200", "", workspaceMember()); w.Code != 200 || store.query.Limit != agentsservice.MaxRunPage {
		t.Fatal("limit=200", w.Code, w.Body.String())
	}
	for _, query := range []string{"limit=0", "limit=-1", "limit=201", "limit=x", "before=%25", "status=done"} {
		if w = serveRead(h, "GET", "/api/v1/cowork/run-list?workspaceId=w&"+query, "", workspaceMember()); w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"cowork.invalid"`) {
			t.Fatal(query, w.Code, w.Body.String())
		}
	}
	if w = serveRead(h, "GET", "/api/v1/cowork/run-list?workspaceId=other", "", workspaceMember()); w.Code != 403 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestDefinitionSaveRequiresRuntimeDependenciesAndReadsCurrentState(t *testing.T) {
	published := uint64(4)
	lifecycle := &fakeLifecycle{paused: true, published: &published}
	h := Handler{Service: &agentsservice.Service{Store: &readStore{}, Lifecycle: lifecycle}}
	definition := `{"id":"d","workspaceId":"w","name":"Flow","description":"","revision":0,"executionClass":"job","activation":"manual","workGraph":{"workNodes":[{"id":"a","name":"A","agentRef":{"employeeId":"employee","employeeRevision":1},"task":"p","inputs":[],"outputs":[],"timeout":"1m","retries":"0"}],"edges":[]}}`
	w := serveRead(h, "POST", "/api/v1/cowork/definition-save", `{"workspaceId":"w","definition":`+definition+`,"expectedRevision":0}`, workspaceMember())
	if w.Code != 503 || !strings.Contains(w.Body.String(), `"code":"cowork.unavailable"`) ||
		!strings.Contains(w.Body.String(), "Automation execution service is temporarily unavailable.") ||
		strings.Contains(w.Body.String(), "independent Worker") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = serveRead(h, "GET", "/api/v1/cowork/definition-get?workspaceId=w&definitionId=d", "", workspaceMember()); !strings.Contains(w.Body.String(), `"publishedRevision":4`) {
		t.Fatal(w.Code, w.Body.String())
	}
	// 未配置 Employee 解析器时拒绝检查。
	if w = serveRead(h, "POST", "/api/v1/cowork/definition-check", `{"workspaceId":"w","definition":`+definition+`}`, workspaceMember()); w.Code != 503 {
		t.Fatal(w.Code, w.Body.String())
	}
}

type runGetStore struct {
	agentsservice.Store
	run automation.Run
}

func (s runGetStore) GetRun(context.Context, string, string) (automation.Run, error) {
	return s.run, nil
}

type fakeDeliveries struct{ delivery agentsservice.RunDelivery }

func (f fakeDeliveries) FlowDelivery(context.Context, string, string) (agentsservice.RunDelivery, bool, error) {
	return f.delivery, true, nil
}

// run-get 返回 Run 本身，并为带 deliverTo 的终态 Run 加上 delivery；没有 deliverTo 时
// 响应中没有 delivery 字段。
func TestRunGetReturnsDeliveryOnlyForDeliveredRuns(t *testing.T) {
	updated := time.Date(2026, 10, 12, 8, 0, 0, 0, time.UTC)
	run := automation.Run{ID: "run-1", WorkspaceID: "w", Status: "succeeded", DeliverTo: &automation.DeliverTarget{ExternalChatID: "chat"}}
	service := &agentsservice.Service{Store: runGetStore{run: run}, Deliveries: fakeDeliveries{agentsservice.RunDelivery{Status: agentsservice.DeliveryFailed, Attempts: 8, LastError: "delivery failed: forbidden", UpdatedAt: updated}}}
	w := serveRead(Handler{Service: service}, "GET", "/api/v1/cowork/run-get?workspaceId=w&runId=run-1", "", workspaceMember())
	var body struct {
		Data struct {
			ID       string                     `json:"id"`
			Delivery *agentsservice.RunDelivery `json:"delivery"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 || body.Data.ID != "run-1" || body.Data.Delivery == nil ||
		*body.Data.Delivery != (agentsservice.RunDelivery{Status: "failed", Attempts: 8, LastError: "delivery failed: forbidden", UpdatedAt: updated}) {
		t.Fatal(w.Code, w.Body.String(), err)
	}
	run.DeliverTo = nil
	service.Store = runGetStore{run: run}
	if w = serveRead(Handler{Service: service}, "GET", "/api/v1/cowork/run-get?workspaceId=w&runId=run-1", "", workspaceMember()); w.Code != 200 || strings.Contains(w.Body.String(), "delivery") {
		t.Fatal(w.Code, w.Body.String())
	}
}

type captureRunListStore struct {
	agentsservice.Store
	query agentsservice.RunQuery
	runs  []agentsservice.RunListItem
}

func (s *captureRunListStore) ListRuns(_ context.Context, q agentsservice.RunQuery) (agentsservice.RunPage, error) {
	s.query = q
	return agentsservice.RunPage{Runs: s.runs}, nil
}

func TestMachineOpenApiKeyRunReadsEnforceScopeAndHideDelivery(t *testing.T) {
	run := automation.Run{
		ID: "run-1", WorkspaceID: "w", DefinitionID: "flow-allowed", Status: "succeeded",
		DeliverTo: &automation.DeliverTarget{ExternalChatID: "chat"},
	}
	store := &captureRunListStore{runs: []agentsservice.RunListItem{{Run: run}}}
	service := &agentsservice.Service{
		Store:      runGetStore{run: run},
		Deliveries: fakeDeliveries{agentsservice.RunDelivery{Status: agentsservice.DeliveryFailed}},
	}
	caller := openapikey.Caller{
		KeyID: "key-1", WorkspaceID: "w", OwnerSubjectID: "admin",
		Grants: []openapikey.Grant{{Scope: openapikey.ScopeAutomationRunsRead, ResourceType: openapikey.ResourceAutomationFlow, ResourceIDs: []string{"flow-allowed"}}},
	}

	req := httptest.NewRequest("GET", "/api/v1/cowork/run-get?workspaceId=w&runId=run-1", nil)
	req = req.WithContext(openapikey.WithCaller(req.Context(), caller))
	rec := httptest.NewRecorder()
	Handler{Service: service}.ServeHTTP(rec, req)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "delivery") {
		t.Fatalf("run-get machine = %d %s", rec.Code, rec.Body.String())
	}

	// 未授权流程的 run 被拒绝
	runOther := run
	runOther.DefinitionID = "flow-other"
	service.Store = runGetStore{run: runOther}
	rec = httptest.NewRecorder()
	Handler{Service: service}.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("expected 403 for foreign definition, got %d %s", rec.Code, rec.Body.String())
	}

	// run-list 未指定 definitionId 时自动缩窄至 AllowedDefinitionIDs；指定未授权 definitionId 返回 403
	listSvc := &agentsservice.Service{Store: store}
	listReq := httptest.NewRequest("GET", "/api/v1/cowork/run-list?workspaceId=w", nil)
	listReq = listReq.WithContext(openapikey.WithCaller(listReq.Context(), caller))
	rec = httptest.NewRecorder()
	Handler{Service: listSvc}.ServeHTTP(rec, listReq)
	if rec.Code != 200 || len(store.query.AllowedDefinitionIDs) != 1 || store.query.AllowedDefinitionIDs[0] != "flow-allowed" {
		t.Fatalf("run-list scoping failed: code=%d query=%+v", rec.Code, store.query)
	}

	deniedList := httptest.NewRequest("GET", "/api/v1/cowork/run-list?workspaceId=w&definitionId=flow-other", nil)
	deniedList = deniedList.WithContext(openapikey.WithCaller(deniedList.Context(), caller))
	rec = httptest.NewRecorder()
	Handler{Service: listSvc}.ServeHTTP(rec, deniedList)
	if rec.Code != 403 {
		t.Fatalf("expected 403 for disallowed definitionId, got %d %s", rec.Code, rec.Body.String())
	}
}
