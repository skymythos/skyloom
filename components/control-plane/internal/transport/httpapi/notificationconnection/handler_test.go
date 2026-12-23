package notificationhttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	notifications "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
)

type repository struct{ record notifications.Record }

func (s *repository) Get(context.Context, string, uint64) (notifications.Record, error) {
	if s.record.ID == "" {
		return notifications.Record{}, notifications.ErrNotFound
	}
	return s.record, nil
}
func (s *repository) List(context.Context) ([]notifications.Record, error) {
	return []notifications.Record{s.record}, nil
}
func (s *repository) Save(_ context.Context, r notifications.Record, expected uint64) (notifications.Record, error) {
	if expected != s.record.Revision {
		return notifications.Record{}, notifications.ErrConflict
	}
	s.record = r
	return r, nil
}

func notificationHTTPFixture(t *testing.T) (Handler, *repository, iam.Principal) {
	t.Helper()
	cipher, err := gateway.NewAESKeyProvider("test", []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	store := &repository{}
	handler := Handler{Service: &notifications.Service{Store: store, Cipher: cipher}}
	member := notificationHTTPActor("member", "a", iam.WorkspaceMember)
	return handler, store, member
}

func notificationHTTPActor(subject, workspace string, role iam.WorkspaceRole) iam.Principal {
	return iam.Principal{SubjectID: subject, WorkspaceIDs: []string{workspace}, Memberships: []iam.Membership{{WorkspaceID: workspace, Role: role}}}
}

func serveNotificationRequest(h Handler, method, path, body string, p iam.Principal) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r = r.WithContext(iam.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestNotificationManagementAndUsableHTTPPermissions(t *testing.T) {
	handler, store, member := notificationHTTPFixture(t)
	secret := strings.Repeat("signing-secret-", 4)
	body := `{"connection":{"name":"notify","scope":"workspace","workspaceId":"a","url":"https://hooks.example/private","allowedFields":["status"],"enabled":true},"secret":"` + secret + `","expectedRevision":0}`
	w := serveNotificationRequest(handler, "POST", "/api/v1/notification-connections/save", body, member)
	if w.Code != 200 || strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), "hooks.example") || store.record.Ciphertext == secret || store.record.URL != "" {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, path := range []string{"list?scope=workspace&workspaceId=a", "usable?workspaceId=a"} {
		w = serveNotificationRequest(handler, "GET", "/api/v1/notification-connections/"+path, "", member)
		if w.Code != 200 || strings.Contains(w.Body.String(), "hooks.example") || strings.Contains(w.Body.String(), secret) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if w = serveNotificationRequest(handler, "GET", "/api/v1/notification-connections/usable?workspaceId=b", "", member); w.Code != 403 {
		t.Fatal(w.Code)
	}
	for _, invalid := range []string{strings.Replace(body, `"name":"notify"`, `"unknown":true,"name":"notify"`, 1), body + `{}`} {
		if w = serveNotificationRequest(handler, "POST", "/api/v1/notification-connections/save", invalid, member); w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
	// 配置响应不能意外序列化加密存储材料。
	raw, err := json.Marshal(store.record.Connection)
	if err != nil || strings.Contains(string(raw), "Ciphertext") {
		t.Fatal(string(raw), err)
	}
}

func saveNotificationHTTP(t *testing.T, h Handler, p iam.Principal, q notifications.SaveRequest) notifications.Connection {
	t.Helper()
	body, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	w := serveNotificationRequest(h, "POST", "/api/v1/notification-connections/save", string(body), p)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var result struct {
		Data notifications.Connection `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result.Data
}

func TestNotificationCrossMemberSaveUsesTrustedAudit(t *testing.T) {
	handler, store, creator := notificationHTTPFixture(t)
	forgedTime := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	input := notifications.Connection{Name: "notify", Scope: "workspace", WorkspaceID: "a", URL: "https://hooks.example/private", AllowedFields: []string{"status"}, Enabled: true, CreatedBy: "forged-creator", CreatedAt: forgedTime, UpdatedBy: "forged-editor", UpdatedAt: forgedTime}
	secret := strings.Repeat("s", 32)
	started := time.Now().UTC()
	created := saveNotificationHTTP(t, handler, creator, notifications.SaveRequest{Connection: input, Secret: &secret})
	if created.CreatedBy != creator.SubjectID || created.UpdatedBy != creator.SubjectID || !created.CreatedAt.Equal(created.UpdatedAt) || created.CreatedAt.Before(started) || created.CreatedAt.After(time.Now().UTC()) {
		t.Fatalf("untrusted creation audit: %+v", created)
	}
	editor := creator
	editor.SubjectID = "another-member"
	input = created
	input.Name, input.CreatedBy, input.UpdatedBy = "edited by another member", editor.SubjectID, creator.SubjectID
	input.CreatedAt, input.UpdatedAt = forgedTime, forgedTime
	started = time.Now().UTC()
	saved := saveNotificationHTTP(t, handler, editor, notifications.SaveRequest{Connection: input, ExpectedRevision: 1})
	if saved.CreatedBy != creator.SubjectID || !saved.CreatedAt.Equal(created.CreatedAt) || saved.UpdatedBy != editor.SubjectID || saved.UpdatedAt.Before(started) || saved.UpdatedAt.After(time.Now().UTC()) {
		t.Fatalf("untrusted cross-member audit: %+v", saved)
	}
	if saved.Revision != 2 || saved.Name != input.Name || !reflect.DeepEqual(store.record.Connection, saved) {
		t.Fatalf("saved=%+v persisted=%+v", saved, store.record.Connection)
	}
	w := serveNotificationRequest(handler, "GET", "/api/v1/notification-connections/list?scope=workspace&workspaceId=a", "", creator)
	var listed struct {
		Data []notifications.Connection `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil || w.Code != 200 || len(listed.Data) != 1 || !reflect.DeepEqual(listed.Data[0], saved) {
		t.Fatalf("listed=%s error=%v", w.Body.String(), err)
	}
	body, err := json.Marshal(notifications.SaveRequest{Connection: input, ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	w = serveNotificationRequest(handler, "POST", "/api/v1/notification-connections/save", string(body), creator)
	if w.Code != 409 || !reflect.DeepEqual(store.record.Connection, saved) {
		t.Fatalf("conflict changed audit: status=%d persisted=%+v", w.Code, store.record.Connection)
	}
}

func TestNotificationHTTPRejectsUnauthorizedManagement(t *testing.T) {
	service := notificationHTTPActor("service", "a", iam.WorkspaceAdmin)
	service.Kind, service.Roles = iam.UserKindService, []iam.Role{iam.RoleSystemAdmin}
	for _, tc := range []struct {
		name  string
		actor iam.Principal
		scope string
	}{
		{"viewer", notificationHTTPActor("viewer", "a", iam.WorkspaceViewer), "workspace"},
		{"outside", notificationHTTPActor("outside", "b", iam.WorkspaceAdmin), "workspace"},
		{"service", service, "workspace"},
		{"platform member", notificationHTTPActor("member", "a", iam.WorkspaceMember), "platform"},
		{"platform workspace admin", notificationHTTPActor("admin", "a", iam.WorkspaceAdmin), "platform"},
		{"platform service", service, "platform"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler, store, _ := notificationHTTPFixture(t)
			workspace := "a"
			if tc.scope == "platform" {
				workspace = ""
			}
			admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}, WorkspaceIDs: []string{"a"}}
			secret := strings.Repeat("s", 32)
			input := notifications.Connection{Name: "notify", Scope: tc.scope, WorkspaceID: workspace, URL: "https://hooks.example", AllowedFields: []string{"status"}, Enabled: true}
			original := saveNotificationHTTP(t, handler, admin, notifications.SaveRequest{Connection: input, Secret: &secret})
			path := "/api/v1/notification-connections/list?scope=" + tc.scope + "&workspaceId=" + workspace
			if w := serveNotificationRequest(handler, "GET", path, "", tc.actor); w.Code != 403 {
				t.Fatal(w.Code, w.Body.String())
			}
			for _, request := range []notifications.SaveRequest{{Connection: input, Secret: &secret}, {Connection: original, ExpectedRevision: 1}} {
				body, err := json.Marshal(request)
				if err != nil {
					t.Fatal(err)
				}
				w := serveNotificationRequest(handler, "POST", "/api/v1/notification-connections/save", string(body), tc.actor)
				if w.Code != 403 || !reflect.DeepEqual(store.record.Connection, original) {
					t.Fatalf("status=%d persisted=%+v", w.Code, store.record.Connection)
				}
			}
		})
	}
}

func TestNotificationHTTPFailureStatuses(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{
		{notifications.ErrInvalid, 400},
		{notifications.ErrConflict, 409},
		{notifications.ErrNotFound, 404},
		{notifications.ErrForbidden, 403},
		{errors.New("database unavailable"), 503},
	} {
		w := httptest.NewRecorder()
		failure(w, httptest.NewRequest("GET", "/", nil), tc.err)
		if w.Code != tc.status {
			t.Fatal(tc.err, w.Code)
		}
	}
}
