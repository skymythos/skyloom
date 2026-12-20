package learning

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	personal "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

type formationHTTPPorts struct{}

func (formationHTTPPorts) Get(_ context.Context, p iam.Principal, id string, _ employee.ExecutionScope) (employee.View, error) {
	if id != "root" {
		return employee.View{}, employee.ErrNotFound
	}
	return employee.View{Instance: employee.Instance{EmployeeID: id, OwnerUserID: p.SubjectID, Kind: employee.Root}}, nil
}
func (formationHTTPPorts) EnsureRoot(_ context.Context, p iam.Principal) (employee.Instance, error) {
	return employee.Instance{EmployeeID: "root", OwnerUserID: p.SubjectID, Kind: employee.Root}, nil
}
func (formationHTTPPorts) Resolve(context.Context, iam.Principal, domain.Source) (domain.ResolvedSource, error) {
	return domain.ResolvedSource{}, employee.ErrForbidden
}
func (formationHTTPPorts) Distill(context.Context, personal.DistillationRequest) ([]personal.CandidateDraft, error) {
	return nil, nil
}

func (formationHTTPPorts) Plan(_ context.Context, _ iam.Principal, q domain.PlanningRequest) ([]domain.FormationPlan, error) {
	keys := []string{}
	for _, x := range q.Candidates {
		keys = append(keys, x.Key)
	}
	return []domain.FormationPlan{{Name: "检查员", Responsibility: q.Intent, ExperienceKeys: keys, MethodGroups: [][]string{keys}, OutputKind: "employee"}}, nil
}
func (formationHTTPPorts) Skill(context.Context, iam.Principal, domain.Formation, []employee.Experience) (domain.Artifact, error) {
	return domain.Artifact{Kind: "skill", ID: "skill"}, nil
}
func (formationHTTPPorts) Role(context.Context, iam.Principal, domain.Formation, []employee.Experience, domain.Artifact) (domain.Artifact, error) {
	return domain.Artifact{Kind: "role", ID: "role"}, nil
}
func (formationHTTPPorts) Hire(context.Context, iam.Principal, domain.Formation, domain.Artifact) (string, error) {
	return "formed-employee", nil
}
func formationHTTPFixture(t *testing.T) (*Handler, iam.Principal) {
	t.Helper()
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ports := formationHTTPPorts{}
	s, err := domain.New(domain.Config{Memory: memstore.New(), Records: backend, Employees: ports, Sources: ports, Distiller: ports, Planner: ports, Publisher: ports})
	if err != nil {
		t.Fatal(err)
	}
	p := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	_, err = s.CorrectExperience(t.Context(), p, "instruction", employee.CorrectExperienceRequest{EmployeeID: "root", Title: "检查发布", Content: "核对发布前的构建结果。", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws"}})
	if err != nil {
		t.Fatal(err)
	}
	return &Handler{Service: s}, p
}
func callFormationHTTP(t *testing.T, h *Handler, p iam.Principal, method, path, body, key string, status int) json.RawMessage {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r = r.WithContext(iam.WithPrincipal(r.Context(), p))
	r.Header.Set("Idempotency-Key", key)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s status=%d body=%s", method, path, w.Code, w.Body.String())
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	return envelope.Data
}
func TestFormationHTTPSourcePreviewConfirmAndHistory(t *testing.T) {
	h, p := formationHTTPFixture(t)
	raw := callFormationHTTP(t, h, p, http.MethodGet, "/api/v1/learning/sources?workspaceId=ws&page=1&size=1", "", "", 200)
	var sources domain.FormationSourcePage
	if err := json.Unmarshal(raw, &sources); err != nil {
		t.Fatal(err)
	}
	if sources.Total != 1 || !sources.Items[0].Available || sources.Size != 1 {
		t.Fatalf("sources %s", raw)
	}
	x := sources.Items[0]
	request, _ := json.Marshal(domain.FormRequest{EmployeeID: "root", WorkspaceID: "ws", Intent: "检查发布", RequireConfirmation: true, ExperienceRefs: []domain.ExperienceRef{{EmployeeID: x.EmployeeID, EntryID: x.EntryID, Revision: x.Revision}}})
	raw = callFormationHTTP(t, h, p, http.MethodPost, "/api/v1/learning/form", string(request), "form", 200)
	var queued domain.Formation
	if err := json.Unmarshal(raw, &queued); err != nil {
		t.Fatal(err)
	}
	preview, err := h.Service.Process(t.Context(), p, "root", queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw = callFormationHTTP(t, h, p, http.MethodGet, "/api/v1/learning/get?employeeId=root&operationId="+queued.ID, "", "", 200)
	var view map[string]json.RawMessage
	if err = json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	if string(view["state"]) != `"awaiting_confirmation"` || len(view["plan"]) == 0 || len(view["sourceDetails"]) == 0 {
		t.Fatalf("missing preview %s", raw)
	}
	confirm, _ := json.Marshal(map[string]any{"employeeId": "root", "operationId": queued.ID, "expectedRevision": preview.Revision})
	callFormationHTTP(t, h, p, http.MethodPost, "/api/v1/learning/confirm", string(confirm), "", 400)
	raw = callFormationHTTP(t, h, p, http.MethodPost, "/api/v1/learning/confirm", string(confirm), "confirm", 200)
	if strings.Contains(string(raw), "confirmCommandId") || strings.Contains(string(raw), "confirmFingerprint") {
		t.Fatalf("internal confirmation leaked %s", raw)
	}
	callFormationHTTP(t, h, p, http.MethodPost, "/api/v1/learning/confirm", string(confirm), "confirm", 200)
	raw = callFormationHTTP(t, h, p, http.MethodGet, "/api/v1/learning/list?workspaceId=ws&page=1&size=10", "", "", 200)
	var history struct {
		Items []json.RawMessage `json:"items"`
		Total int               `json:"total"`
	}
	if err = json.Unmarshal(raw, &history); err != nil || history.Total != 1 {
		t.Fatalf("history %s %v", raw, err)
	}
	if strings.Contains(string(history.Items[0]), "fingerprint") || strings.Contains(string(history.Items[0]), "leaseUntil") {
		t.Fatalf("history leaked %s", raw)
	}
}
func TestFormationHTTPCatalogRejectsInvalidPagingAndScope(t *testing.T) {
	h, p := formationHTTPFixture(t)
	for _, path := range []string{"/api/v1/learning/sources?workspaceId=ws&size=51", "/api/v1/learning/list?workspaceId=ws&page=abc", "/api/v1/learning/list?workspaceId=ws&page=0", "/api/v1/learning/sources?workspaceId=ws&size=0", "/api/v1/learning/sources"} {
		callFormationHTTP(t, h, p, http.MethodGet, path, "", "", 400)
	}
	callFormationHTTP(t, h, p, http.MethodGet, "/api/v1/learning/sources?workspaceId=other", "", "", 403)
}
