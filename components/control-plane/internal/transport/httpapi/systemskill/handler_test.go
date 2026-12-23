package systemskillhttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type settingsStub struct {
	setting capabilityregistry.SystemSetting
	saved   capabilityregistry.SystemSettingSaveRequest
}

func (s *settingsStub) GetSystemSetting(_ context.Context, _ iam.Principal, id string) (capabilityregistry.SystemSetting, error) {
	value := s.setting
	value.CapabilityID = id
	return value, nil
}

func (s *settingsStub) SaveSystemSetting(_ context.Context, principal iam.Principal, request capabilityregistry.SystemSettingSaveRequest) (capabilityregistry.SystemSetting, error) {
	if !principal.HasRole(iam.RolePlatformAdmin) {
		return capabilityregistry.SystemSetting{}, capabilityregistry.ErrForbidden
	}
	s.saved = request
	return capabilityregistry.SystemSetting{CapabilityID: request.CapabilityID, System: request.System, Enabled: request.Enabled, Revision: request.ExpectedRevision + 1}, nil
}

func TestSystemSkillHTTPReadAndSaveContract(t *testing.T) {
	stub := &settingsStub{}
	handler := New(stub)
	member := iam.Principal{SubjectID: "member"}
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RolePlatformAdmin}}
	serve := func(method, path, body string, principal iam.Principal) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if principal.SubjectID != "" {
			req = req.WithContext(iam.WithPrincipal(req.Context(), principal))
		}
		writer := httptest.NewRecorder()
		handler.ServeHTTP(writer, req)
		var envelope map[string]any
		if err := json.Unmarshal(writer.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		return writer.Code, envelope
	}
	if status, body := serve(http.MethodGet, "/api/v1/skill/system-settings-get?capabilityId=public%3A%3Askill%3Areview", "", member); status != 200 || body["code"] != "ok" || body["data"].(map[string]any)["capabilityId"] != "public::skill:review" {
		t.Fatalf("member get = %d %#v", status, body)
	}
	if status, _ := serve(http.MethodGet, "/api/v1/skill/system-settings-get?capabilityId=a&unknown=1", "", member); status != 400 {
		t.Fatalf("unknown query status = %d", status)
	}
	if status, _ := serve(http.MethodPost, "/api/v1/skill/system-settings-save", `{"capabilityId":"public::skill:review","system":true,"enabled":true,"expectedRevision":0}`, member); status != 403 {
		t.Fatalf("member save status = %d", status)
	}
	if status, _ := serve(http.MethodPost, "/api/v1/skill/system-settings-save", `{"capabilityId":"public::skill:review","system":true,"enabled":true,"expectedRevision":0,"extra":1}`, admin); status != 400 {
		t.Fatalf("unknown body status = %d", status)
	}
	if status, body := serve(http.MethodPost, "/api/v1/skill/system-settings-save", `{"capabilityId":"public::skill:review","system":true,"enabled":true,"expectedRevision":0}`, admin); status != 200 || body["data"].(map[string]any)["revision"] != float64(1) || !stub.saved.Enabled {
		t.Fatalf("admin save = %d %#v, request %#v", status, body, stub.saved)
	}
	if status, _ := serve(http.MethodGet, "/api/v1/skill/system-settings-get?capabilityId=a", "", iam.Principal{}); status != 401 {
		t.Fatalf("anonymous get status = %d", status)
	}
}
