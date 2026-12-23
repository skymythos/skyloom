package employee

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type authoringFixture struct {
	Directory
	owner, key string
	request    domain.SaveRequest
}

func (f *authoringFixture) Definition(_ context.Context, p iam.Principal, id string, _ domain.ExecutionScope) (domain.Definition, error) {
	f.owner = p.SubjectID
	return domain.Definition{EmployeeID: id, Configuration: domain.Configuration{Instructions: "Current instructions"}}, nil
}
func (f *authoringFixture) Save(_ context.Context, p iam.Principal, key string, r domain.SaveRequest) (domain.View, error) {
	f.owner = p.SubjectID
	f.key = key
	f.request = r
	return domain.View{Instance: domain.Instance{EmployeeID: r.EmployeeID, DisplayName: r.DisplayName}, CanTrain: true}, nil
}
func TestEmployeeAuthoringHTTP(t *testing.T) {
	fixture := &authoringFixture{}
	handler := New(Config{Service: fixture})
	for _, tc := range []struct {
		name, method, path, body, key string
		status                        int
		want                          string
	}{
		{"definition", "GET", "/api/v1/employees/definition?employeeId=employee&workspaceId=ws", "", "", 200, "Current instructions"},
		{"missing employee", "GET", "/api/v1/employees/definition", "", "", 400, "employee.invalid_request"},
		{"save", "POST", "/api/v1/employees/save", `{"employeeId":"employee","expectedRevision":1,"displayName":"New","workspaceId":"ws"}`, "key", 200, `"canTrain":true`},
		{"invalid body", "POST", "/api/v1/employees/save", `{"unknown":1}`, "key", 400, "employee.invalid_request"},
		{"missing key", "POST", "/api/v1/employees/save", `{}`, "", 400, "request.idempotency_key_required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Idempotency-Key", tc.key)
			r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "alice"}))
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("response = %d %s", w.Code, w.Body.String())
			}
			if tc.name == "save" && (fixture.key != "key" || fixture.owner != "alice" || fixture.request.DisplayName != "New") {
				t.Fatalf("command = %#v", fixture)
			}
		})
	}
}
func TestEmployeeAuthoringUnwired(t *testing.T) {
	handler := New(Config{Service: &directoryFixture{}})
	for _, method := range []string{"GET", "POST"} {
		path := "/api/v1/employees/definition?employeeId=e"
		if method == "POST" {
			path = "/api/v1/employees/save"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		r.Header.Set("Idempotency-Key", "key")
		r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "alice"}))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 503 {
			t.Fatalf("unwired = %d %s", w.Code, w.Body.String())
		}
	}
}
