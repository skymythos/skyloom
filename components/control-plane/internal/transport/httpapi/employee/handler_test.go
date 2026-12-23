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

type directoryFixture struct {
	Directory
	lastOwner string
	lastPage  domain.ListRequest
}

func (d *directoryFixture) List(_ context.Context, p iam.Principal, r domain.ListRequest) (domain.Page, error) {
	d.lastOwner = p.SubjectID
	d.lastPage = r
	return domain.Page{Items: []domain.View{{Instance: domain.Instance{EmployeeID: "root", OwnerUserID: p.SubjectID, Kind: domain.Root}}}, Total: 1}, nil
}
func (d *directoryFixture) Get(_ context.Context, p iam.Principal, id string, _ domain.ExecutionScope) (domain.View, error) {
	d.lastOwner = p.SubjectID
	if id == "foreign" {
		return domain.View{}, domain.ErrNotFound
	}
	return domain.View{Instance: domain.Instance{EmployeeID: id, OwnerUserID: p.SubjectID}}, nil
}
func (d *directoryFixture) Hire(_ context.Context, p iam.Principal, key string, r domain.HireRequest) (domain.View, error) {
	d.lastOwner = p.SubjectID
	return domain.View{Instance: domain.Instance{EmployeeID: "hired", OwnerUserID: p.SubjectID, Kind: domain.Professional}}, nil
}
func TestEmployeeHTTPContract(t *testing.T) {
	fixture := &directoryFixture{}
	handler := New(Config{Service: fixture})
	cases := []struct {
		name, method, path, body, key string
		auth                          bool
		status                        int
		code                          string
	}{
		{"auth", http.MethodGet, "/api/v1/employees/list", "", "", false, 401, "auth.unauthenticated"},
		{"verb", http.MethodDelete, "/api/v1/employees/get", "", "", true, 405, "request.method_not_allowed"},
		{"owner query", http.MethodGet, "/api/v1/employees/list?ownerUserId=bob", "", "", true, 400, "employee.invalid_request"},
		{"pagination", http.MethodGet, "/api/v1/employees/list?size=101", "", "", true, 400, "employee.invalid_request"},
		{"missing key", http.MethodPost, "/api/v1/employees/hire", `{}`, "", true, 400, "request.idempotency_key_required"},
		{"body owner", http.MethodPost, "/api/v1/employees/hire", `{"ownerUserId":"bob"}`, "key", true, 400, "employee.invalid_request"},
		{"unwired experience", http.MethodGet, "/api/v1/employees/experience?employeeId=own", "", "", true, 503, "employee.unavailable"},
		{"cross employee before experience", http.MethodGet, "/api/v1/employees/experience?employeeId=foreign", "", "", true, 404, "employee.not_found"},
		{"unwired records", http.MethodGet, "/api/v1/employees/work-records?employeeId=own", "", "", true, 503, "employee.unavailable"},
		{"list", http.MethodGet, "/api/v1/employees/list", "", "", true, 200, "ok"},
		{"old binding rejected", http.MethodPost, "/api/v1/employees/hire", `{"roleRef":{"assetId":"asset","version":"1.0.0"}}`, "old", true, 400, "employee.invalid_request"},
		{"hire", http.MethodPost, "/api/v1/employees/hire", `{"templateId":"asset"}`, "key", true, 200, "ok"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			r.Header.Set("Content-Type", "application/json")
			if c.key != "" {
				r.Header.Set("Idempotency-Key", c.key)
			}
			if c.auth {
				r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "alice"}))
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			var envelope struct {
				Code  string          `json:"code"`
				Data  json.RawMessage `json:"data"`
				Total *int            `json:"total"`
			}
			if e := json.Unmarshal(w.Body.Bytes(), &envelope); e != nil {
				t.Fatal(e)
			}
			if w.Code != c.status || envelope.Code != c.code {
				t.Fatalf("status/code %d %s: %s", w.Code, envelope.Code, w.Body.String())
			}
			if c.name == "list" && (envelope.Total == nil || *envelope.Total != 1 || fixture.lastOwner != "alice" || fixture.lastPage.Page != 1 || fixture.lastPage.Size != 20) {
				t.Fatalf("list envelope/identity: %s", w.Body.String())
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("private data cache header missing")
			}
		})
	}
}

func TestEmployeeListKindQuery(t *testing.T) {
	for _, kind := range []domain.Kind{"", domain.Root, domain.Professional} {
		t.Run(string(kind), func(t *testing.T) {
			fixture := &directoryFixture{}
			request := httptest.NewRequest(http.MethodGet, "/api/v1/employees/list?kind="+string(kind)+"&page=2&size=3&lifecycle=active", nil)
			request = request.WithContext(iam.WithPrincipal(request.Context(), iam.Principal{SubjectID: "alice"}))
			writer := httptest.NewRecorder()
			New(Config{Service: fixture}).ServeHTTP(writer, request)
			if writer.Code != http.StatusOK || fixture.lastOwner != "alice" || fixture.lastPage.Kind != kind || fixture.lastPage.Page != 2 || fixture.lastPage.Size != 3 || fixture.lastPage.Lifecycle != domain.Active {
				t.Fatalf("kind query: status=%d owner=%s request=%#v", writer.Code, fixture.lastOwner, fixture.lastPage)
			}
		})
	}
}

func TestEmployeeListRejectsInvalidKind(t *testing.T) {
	service := domain.New(domain.Config{Store: domain.NewPostgresStore(nil)})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/employees/list?kind=specialist", nil)
	request = request.WithContext(iam.WithPrincipal(request.Context(), iam.Principal{SubjectID: "alice"}))
	writer := httptest.NewRecorder()
	New(Config{Service: service}).ServeHTTP(writer, request)
	if writer.Code != http.StatusBadRequest || !strings.Contains(writer.Body.String(), "employee.invalid_request") {
		t.Fatalf("invalid kind response = %d %s", writer.Code, writer.Body.String())
	}
}

type workRecordsStub struct {
	page domain.WorkRecordsPage
	err  error
}

func (s workRecordsStub) WorkRecords(context.Context, iam.Principal, domain.WorkRecordsQuery) (domain.WorkRecordsPage, error) {
	return s.page, s.err
}

type learningPortStub struct {
	domain.LearningPort
	page domain.ExperiencePage
	err  error
}

func (s learningPortStub) Experience(context.Context, iam.Principal, domain.ExperienceQuery) (domain.ExperiencePage, error) {
	return s.page, s.err
}

func TestEmployeeUnavailableSourcesAndRuntimeCode(t *testing.T) {
	handler := New(Config{
		Service:  &directoryFixture{},
		Records:  workRecordsStub{page: domain.WorkRecordsPage{Items: []domain.WorkRecord{}, Total: 0, UnavailableSources: []string{domain.PersonalSandboxSource}}},
		Learning: learningPortStub{page: domain.ExperiencePage{Items: []domain.Experience{}, UnavailableSources: []string{domain.PersonalSandboxSource}}},
	})
	for _, path := range []string{"/api/v1/employees/work-records?employeeId=own", "/api/v1/employees/experience?employeeId=own"} {
		r := httptest.NewRequest(http.MethodGet, path, nil).WithContext(iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "alice"}))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"unavailableSources":["personal_sandbox"]`) {
			t.Fatalf("%s missing unavailableSources: %d %s", path, w.Code, w.Body.String())
		}
	}
	errHandler := New(Config{
		Service:  &directoryFixture{},
		Records:  workRecordsStub{err: domain.ErrSourceRuntimeUnavailable},
		Learning: learningPortStub{err: domain.ErrSourceRuntimeUnavailable},
	})
	for _, path := range []string{"/api/v1/employees/work-records?employeeId=own", "/api/v1/employees/experience?employeeId=own"} {
		r := httptest.NewRequest(http.MethodGet, path, nil).WithContext(iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "alice"}))
		w := httptest.NewRecorder()
		errHandler.ServeHTTP(w, r)
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"chat.agent_server_unavailable"`) {
			t.Fatalf("%s expected 503 chat.agent_server_unavailable: %d %s", path, w.Code, w.Body.String())
		}
	}
}
