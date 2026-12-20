package learning

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
)

type recallHTTPQuery struct {
	input domain.RecallQuery
	err   error
}

func (f *recallHTTPQuery) Recalls(_ context.Context, _ iam.Principal, q domain.RecallQuery) (domain.RecallPage, error) {
	f.input = q
	return domain.RecallPage{Items: []domain.RecallEvent{}, HasMore: true, NextCursor: "scanned"}, f.err
}
func TestRecallHTTPStrictQueryAndCursorPage(t *testing.T) {
	query := &recallHTTPQuery{}
	h := &Handler{Recalls: query}
	principal := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	send := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil).WithContext(iam.WithPrincipal(t.Context(), principal))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := send("/api/v1/learning/recalls?workspaceId=ws&employeeId=root")
	if w.Code != 200 || query.input.Size != 10 {
		t.Fatalf("default query %+v %s", query.input, w.Body)
	}
	var got struct {
		Data domain.RecallPage `json:"data"`
	}
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Data.HasMore || got.Data.NextCursor != "scanned" || got.Data.Items == nil {
		t.Fatalf("filtered page lost %s", w.Body)
	}
	for _, suffix := range []string{"&size=0", "&size=21", "&size=bad", "&extra=not_allowed"} {
		if v := send("/api/v1/learning/recalls?workspaceId=ws&employeeId=root" + suffix); v.Code != 400 {
			t.Fatalf("accepted %s: %d", suffix, v.Code)
		}
	}
	query.err = employee.ErrUnavailable
	if v := send("/api/v1/learning/recalls?workspaceId=ws&employeeId=root"); v.Code != 503 {
		t.Fatalf("error hidden %d", v.Code)
	}
	query.err = employee.ErrSourceRuntimeUnavailable
	if v := send("/api/v1/learning/recalls?workspaceId=ws&employeeId=root"); v.Code != 503 || !json.Valid(v.Body.Bytes()) || !containsRuntimeUnavailableCode(v.Body.String()) {
		t.Fatalf("runtime unavailable code hidden %d %s", v.Code, v.Body.String())
	}
}

func containsRuntimeUnavailableCode(body string) bool {
	var envelope struct {
		Code string `json:"code"`
	}
	return json.Unmarshal([]byte(body), &envelope) == nil && envelope.Code == "chat.agent_server_unavailable"
}
func TestRecallWireEmptyExperienceAndExplicitFalse(t *testing.T) {
	selection := domain.RecallSelection{Kind: "experience", ID: "old", Revision: 1, SourceState: "unavailable", Verification: &domain.RecallVerification{State: "not_recorded"}}
	raw, err := json.Marshal(selection)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if json.Unmarshal(raw, &got) != nil || string(got["sources"]) != "[]" {
		t.Fatalf("experience lost required empty sources %s", raw)
	}
	evidence := domain.RecallEvidence{ID: "source", Source: domain.Source{WorkspaceID: "ws"}, Role: "source"}
	raw, _ = json.Marshal(evidence)
	if json.Unmarshal(raw, &got) != nil || string(got["testsExecuted"]) != "false" {
		t.Fatalf("known false lost %s", raw)
	}
	if _, exists := got["capturedAt"]; exists {
		t.Fatalf("invented zero timestamp %s", raw)
	}
	raw, _ = json.Marshal(domain.RecallSelection{Kind: "memory", ID: "m"})
	got = map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &got)
	if _, exists := got["sources"]; exists {
		t.Fatal("memory mixed experience fields")
	}
}

func TestRecallHTTPUnavailableDependenciesRemainFailures(t *testing.T) {
	principal := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	h := &Handler{}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/learning/recalls?workspaceId=ws&employeeId=root", nil).WithContext(iam.WithPrincipal(t.Context(), principal))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 503 {
		t.Fatalf("missing query dependency became success %d", w.Code)
	}
	found := false
	for _, path := range h.Paths() {
		if path == "GET /api/v1/learning/recalls" {
			found = true
		}
	}
	if !found {
		t.Fatal("recall route not registered")
	}
}
