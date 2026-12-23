package employee

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type previewHandlerFixture struct {
	*directoryFixture
	request domain.PreviewRequest
	calls   int
}

func (f *previewHandlerFixture) Preview(_ context.Context, _ iam.Principal, request domain.PreviewRequest) (domain.PreviewResult, error) {
	f.calls++
	f.request = request
	return domain.PreviewResult{Output: "真实回答", Model: "model-a", Dependencies: []domain.PreviewDependency{}, Limitations: []string{}, Persisted: false}, nil
}

func servePreview(t *testing.T, handler *Handler, method, body string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(method, "/api/v1/employees/preview", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "alice"}))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var envelope struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	return w.Code, envelope.Code
}

func TestEmployeePreviewHTTPContract(t *testing.T) {
	fixture := &previewHandlerFixture{directoryFixture: &directoryFixture{}}
	handler := New(Config{Service: fixture})
	body := `{"workspaceId":"ws","displayName":"研究助理","prompt":"总结","configuration":{"responsibility":"核对来源","instructions":"先核对来源","capabilities":[]}}`
	status, code := servePreview(t, handler, http.MethodPost, body)
	if status != http.StatusOK || code != "ok" {
		t.Fatalf("preview = %d %s", status, code)
	}
	if fixture.calls != 1 || fixture.request.WorkspaceID != "ws" || fixture.request.Prompt != "总结" {
		t.Fatalf("preview request = %#v", fixture.request)
	}
	if status, code = servePreview(t, handler, http.MethodPost, `{"displayName":`); status != http.StatusBadRequest || code != "employee.invalid_request" {
		t.Fatalf("invalid preview = %d %s", status, code)
	}
	if status, code = servePreview(t, handler, http.MethodGet, ""); status != http.StatusMethodNotAllowed || code != "request.method_not_allowed" {
		t.Fatalf("get preview = %d %s", status, code)
	}
}

func TestEmployeePreviewRequiresWiredService(t *testing.T) {
	handler := New(Config{Service: &directoryFixture{}})
	body := `{"displayName":"研究助理","prompt":"总结","configuration":{"responsibility":"","instructions":"先核对来源","capabilities":[]}}`
	status, code := servePreview(t, handler, http.MethodPost, body)
	if status != http.StatusServiceUnavailable || code != "employee.unavailable" {
		t.Fatalf("unwired preview = %d %s", status, code)
	}
}
