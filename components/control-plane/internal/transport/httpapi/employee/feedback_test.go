package employee

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type feedbackHandlerFixture struct {
	*directoryFixture
	submit     domain.FeedbackSubmitRequest
	lastKey    string
	listQuery  domain.FeedbackQuery
	submitCall int
}

func (f *feedbackHandlerFixture) SubmitFeedback(_ context.Context, _ iam.Principal, key string, request domain.FeedbackSubmitRequest) (domain.Feedback, error) {
	f.submitCall++
	f.lastKey, f.submit = key, request
	return domain.Feedback{ID: "feedback", EmployeeID: request.EmployeeID, AuthorUserID: "alice", Content: request.Content}, nil
}

func (f *feedbackHandlerFixture) FeedbackList(_ context.Context, _ iam.Principal, query domain.FeedbackQuery) (domain.FeedbackPage, error) {
	f.listQuery = query
	return domain.FeedbackPage{Items: []domain.Feedback{{ID: "feedback", EmployeeID: query.EmployeeID, AuthorUserID: "alice", Content: "ok"}}, Total: 1}, nil
}

func serveFeedback(t *testing.T, handler *Handler, method, path, body, key string) (int, string, string) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "alice"}))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var envelope struct {
		Code  string `json:"code"`
		Total *int   `json:"total"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	total := ""
	if envelope.Total != nil {
		total = strconv.Itoa(*envelope.Total)
	}
	return w.Code, envelope.Code, total
}

func TestEmployeeFeedbackHTTPContract(t *testing.T) {
	fixture := &feedbackHandlerFixture{directoryFixture: &directoryFixture{}}
	handler := New(Config{Service: fixture})
	body := `{"employeeId":"emp","workspaceId":"ws","content":"反馈正文"}`
	status, code, _ := serveFeedback(t, handler, http.MethodPost, "/api/v1/employees/feedback", body, "feedback-key")
	if status != http.StatusOK || code != "ok" || fixture.submitCall != 1 || fixture.lastKey != "feedback-key" || fixture.submit.WorkspaceID != "ws" {
		t.Fatalf("submit = %d %s %#v key=%q", status, code, fixture.submit, fixture.lastKey)
	}
	if status, code, _ = serveFeedback(t, handler, http.MethodPost, "/api/v1/employees/feedback", body, ""); status != http.StatusBadRequest || code != "request.idempotency_key_required" {
		t.Fatalf("missing key = %d %s", status, code)
	}
	if status, code, _ = serveFeedback(t, handler, http.MethodPost, "/api/v1/employees/feedback", `{"employeeId":`, "key"); status != http.StatusBadRequest || code != "employee.invalid_request" {
		t.Fatalf("invalid body = %d %s", status, code)
	}
	status, code, total := serveFeedback(t, handler, http.MethodGet, "/api/v1/employees/feedback/list?employeeId=emp&workspaceId=ws&page=2&size=10", "", "")
	if status != http.StatusOK || code != "ok" || total != "1" || fixture.listQuery.EmployeeID != "emp" || fixture.listQuery.Page != 2 || fixture.listQuery.Size != 10 {
		t.Fatalf("list = %d %s total=%q query=%#v", status, code, total, fixture.listQuery)
	}
	if status, code, _ = serveFeedback(t, handler, http.MethodGet, "/api/v1/employees/feedback/list", "", ""); status != http.StatusBadRequest || code != "employee.invalid_request" {
		t.Fatalf("missing employee = %d %s", status, code)
	}
}

func TestEmployeeFeedbackRequiresWiredService(t *testing.T) {
	handler := New(Config{Service: &directoryFixture{}})
	status, code, _ := serveFeedback(t, handler, http.MethodGet, "/api/v1/employees/feedback/list?employeeId=emp", "", "")
	if status != http.StatusServiceUnavailable || code != "employee.unavailable" {
		t.Fatalf("unwired feedback = %d %s", status, code)
	}
}
