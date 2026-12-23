package employee

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type avatarDirectory struct {
	Directory
	owner, key string
	request    domain.SetAvatarRequest
}

func (d *avatarDirectory) SetAvatar(_ context.Context, p iam.Principal, key string, r domain.SetAvatarRequest) (domain.Instance, error) {
	d.owner, d.key, d.request = p.SubjectID, key, r
	return domain.Instance{EmployeeID: r.EmployeeID, AvatarPreset: r.AvatarPreset, Revision: r.ExpectedRevision + 1}, nil
}
func TestSetAvatarHTTPContract(t *testing.T) {
	fixture := &avatarDirectory{}
	handler := New(Config{Service: fixture})
	for _, tc := range []struct {
		name, body, key string
		status          int
	}{
		{"success", `{"employeeId":"employee","expectedRevision":1,"avatarPreset":"cloud-rose"}`, "key", 200},
		{"missing key", `{}`, "", 400},
		{"unknown field", `{"unknown":true}`, "key", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/v1/employees/set-avatar", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Idempotency-Key", tc.key)
			r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "alice"}))
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status/body = %d %s", w.Code, w.Body.String())
			}
			if tc.status == 200 && (fixture.owner != "alice" || fixture.key != "key" || fixture.request.AvatarPreset != "cloud-rose" || !strings.Contains(w.Body.String(), `"avatarPreset":"cloud-rose"`)) {
				t.Fatalf("projection = %#v %s", fixture, w.Body.String())
			}
		})
	}
}
