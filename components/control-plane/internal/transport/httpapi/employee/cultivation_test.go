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

type cultivationFixture struct {
	err     error
	lastKey string
}

func (f *cultivationFixture) CultivationGet(_ context.Context, _ iam.Principal, id string, _ domain.ExecutionScope) (domain.Cultivation, error) {
	return domain.Cultivation{EmployeeID: id}, f.err
}

func (f *cultivationFixture) CultivationSave(_ context.Context, _ iam.Principal, key string, r domain.CultivationSaveRequest) (domain.Cultivation, error) {
	f.lastKey = key
	return domain.Cultivation{EmployeeID: r.EmployeeID}, f.err
}

func (f *cultivationFixture) CultivationPrepare(_ context.Context, _ iam.Principal, _ string, r domain.CultivationPrepareRequest) (domain.Cultivation, error) {
	return domain.Cultivation{EmployeeID: r.EmployeeID}, f.err
}

func (f *cultivationFixture) CultivationEdit(_ context.Context, _ iam.Principal, _ string, r domain.CultivationEditRequest) (domain.Cultivation, error) {
	return domain.Cultivation{EmployeeID: r.EmployeeID}, f.err
}

func (f *cultivationFixture) CultivationPropose(_ context.Context, _ iam.Principal, key string, r domain.CultivationProposeRequest) (domain.Cultivation, error) {
	f.lastKey = key
	return domain.Cultivation{EmployeeID: r.EmployeeID}, f.err
}

func (f *cultivationFixture) CultivationVerify(_ context.Context, _ iam.Principal, _ string, r domain.CultivationVerifyRequest) (domain.Cultivation, error) {
	return domain.Cultivation{EmployeeID: r.EmployeeID}, f.err
}

func (f *cultivationFixture) CultivationApply(_ context.Context, _ iam.Principal, _ string, r domain.CultivationApplyRequest) (domain.Cultivation, error) {
	return domain.Cultivation{EmployeeID: r.EmployeeID}, f.err
}

func TestCultivationHTTPContract(t *testing.T) {
	fixture := &cultivationFixture{}
	handler := New(Config{Service: &directoryFixture{}, Cultivation: fixture})
	cases := []struct {
		name, method, path, body, key, code string
		status                              int
	}{
		{"get", http.MethodGet, "/api/v1/cultivation/get?employeeId=emp", "", "", "ok", 200},
		{"missing employee", http.MethodGet, "/api/v1/cultivation/get", "", "", "cultivation.invalid", 400},
		{"missing idempotency key", http.MethodPost, "/api/v1/cultivation/save", `{}`, "", "request.idempotency_key_required", 400},
		{"save", http.MethodPost, "/api/v1/cultivation/save", `{"employeeId":"emp","materials":[]}`, "save-key", "ok", 200},
		{"get method", http.MethodPost, "/api/v1/cultivation/get", `{}`, "key", "request.method_not_allowed", 405},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			response := serveCultivation(t, handler, c.method, c.path, c.body, c.key)
			if response.Code != c.status || response.CodeText != c.code {
				t.Fatalf("status/code %d %s: %s", response.Code, response.CodeText, response.Body)
			}
		})
	}
	if fixture.lastKey != "save-key" {
		t.Fatalf("idempotency key was not forwarded: %q", fixture.lastKey)
	}
}

func TestCultivationProposeHTTPContract(t *testing.T) {
	fixture := &cultivationFixture{}
	handler := New(Config{Service: &directoryFixture{}, Cultivation: fixture})
	body := `{"employeeId":"emp","expectedRevision":2,"expectedEmployeeRevision":1,"changes":[{"target":"role","after":"new instructions"}]}`
	response := serveCultivation(t, handler, http.MethodPost, "/api/v1/cultivation/propose", body, "propose-key")
	if response.Code != http.StatusOK || response.CodeText != "ok" {
		t.Fatalf("propose status/code = %d %s: %s", response.Code, response.CodeText, response.Body)
	}
	if fixture.lastKey != "propose-key" {
		t.Fatalf("propose idempotency key = %q", fixture.lastKey)
	}
	missing := serveCultivation(t, handler, http.MethodPost, "/api/v1/cultivation/propose", body, "")
	if missing.Code != http.StatusBadRequest || missing.CodeText != "request.idempotency_key_required" {
		t.Fatalf("missing key = %d %s: %s", missing.Code, missing.CodeText, missing.Body)
	}
}

func TestCultivationHTTPErrorMapping(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{domain.ErrReadOnly, 403, "cultivation.read_only"},
		{domain.ErrForbidden, 403, "auth.forbidden"},
		{domain.ErrNotFound, 404, "cultivation.not_found"},
		{domain.ErrRevisionConflict, 409, "cultivation.employee_conflict"},
		{domain.ErrIdempotencyConflict, 409, "cultivation.conflict"},
		{domain.ErrNotReady, 409, "cultivation.suggestion_unverified"},
		{domain.ErrUnavailable, 503, "cultivation.unavailable"},
		{domain.ErrPersonalCredentialRequired, 422, "personal_credential_required"},
	}
	for _, c := range cases {
		handler := New(Config{Service: &directoryFixture{}, Cultivation: &cultivationFixture{err: c.err}})
		response := serveCultivation(t, handler, http.MethodPost, "/api/v1/cultivation/verify", `{"employeeId":"emp"}`, "key")
		if response.Code != c.status || response.CodeText != c.code {
			t.Fatalf("%v mapping = %d %s: %s", c.err, response.Code, response.CodeText, response.Body)
		}
	}
	unwired := New(Config{Service: &directoryFixture{}})
	response := serveCultivation(t, unwired, http.MethodGet, "/api/v1/cultivation/get?employeeId=emp", "", "")
	if response.Code != 503 || response.CodeText != "cultivation.unavailable" {
		t.Fatalf("unwired = %d %s", response.Code, response.CodeText)
	}
}

type cultivationResponse struct {
	Code     int
	CodeText string
	Body     string
}

func serveCultivation(t *testing.T, handler *Handler, method, path, body, key string) cultivationResponse {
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
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	return cultivationResponse{Code: w.Code, CodeText: envelope.Code, Body: w.Body.String()}
}
