package identity_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

const postgresInitialPassword = "original password long enough"

type postgresPasswordFixture struct {
	repository *identity.PostgresRepository
	service    *identity.Service
	user       identity.User
	token      string
}

func newPostgresPasswordFixture(t *testing.T) postgresPasswordFixture {
	t.Helper()
	pool, repository, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	service := identity.NewService(repository)
	user, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: postgresInitialPassword, OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	login, err := service.Login(t.Context(), user.Email, postgresInitialPassword)
	if err != nil {
		t.Fatal(err)
	}
	return postgresPasswordFixture{repository: repository, service: service, user: user, token: login.Token}
}

func (f postgresPasswordFixture) request(t *testing.T, method, current, next string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	if method == http.MethodPost {
		if err := json.NewEncoder(&body).Encode(map[string]string{"currentPassword": current, "newPassword": next}); err != nil {
			t.Fatal(err)
		}
	}
	r := httptest.NewRequest(method, "https://fusion.example/auth/password", &body)
	r.AddCookie(&http.Cookie{Name: identity.BrowserSessionCookie, Value: f.token})
	r.Header.Set("Origin", "https://fusion.example")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.service.PasswordHandler().ServeHTTP(w, r)
	return w
}

// 真实 PostgreSQL 必须在首次设密成功后回读已配置状态，不能只更新浏览器缓存。
func TestPostgresFirstPasswordPersistsAfterRefresh(t *testing.T) {
	f := newPostgresPasswordFixture(t)
	external := identity.ExternalIdentity{ConnectionID: "lark-primary", Provider: "lark", Issuer: "tenant-a", Subject: "im-member", Email: "im-member@example.com", DisplayName: "IM Member"}
	login, err := f.service.ExternalLogin(t.Context(), external, identity.ExternalLoginConfig{AutoProvision: true})
	if err != nil {
		t.Fatal(err)
	}
	f.token = login.Token
	if w := f.request(t, http.MethodGet, "", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"hasPassword":false`) {
		t.Fatalf("initial password status=%d %s", w.Code, w.Body.String())
	}
	now := time.Now().Add(time.Hour)
	identity.SetNow(f.service, func() time.Time { return now })
	if w := f.request(t, http.MethodPost, "", "first password long enough"); w.Code != http.StatusNoContent {
		t.Fatalf("first password status=%d %s", w.Code, w.Body.String())
	}
	// 新建服务与仓库实例，模拟刷新后重新从持久化数据查询。
	f.service = identity.NewService(identity.NewPostgresRepository(identity.PoolForTest(f.repository)))
	if w := f.request(t, http.MethodGet, "", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"hasPassword":true`) {
		t.Fatalf("refreshed password status=%d %s", w.Code, w.Body.String())
	}
	if _, err := f.service.Login(t.Context(), external.Email, "first password long enough"); err != nil {
		t.Fatalf("first password login: %v", err)
	}
}

func TestPostgresPasswordChangeReplacesOnlyWithCorrectCurrentPassword(t *testing.T) {
	f := newPostgresPasswordFixture(t)
	if w := f.request(t, http.MethodPost, "wrong password", "changed password long enough"); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "current_password_invalid") {
		t.Fatalf("wrong current password status=%d %s", w.Code, w.Body.String())
	}
	if _, err := f.service.Login(t.Context(), f.user.Email, postgresInitialPassword); err != nil {
		t.Fatalf("rejected change must preserve the old password: %v", err)
	}
	if w := f.request(t, http.MethodPost, postgresInitialPassword, "changed password long enough"); w.Code != http.StatusNoContent {
		t.Fatalf("password change status=%d %s", w.Code, w.Body.String())
	}
	f.service = identity.NewService(identity.NewPostgresRepository(identity.PoolForTest(f.repository)))
	if _, err := f.service.Login(t.Context(), f.user.Email, postgresInitialPassword); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("old password must stop working: %v", err)
	}
	if _, err := f.service.Login(t.Context(), f.user.Email, "changed password long enough"); err != nil {
		t.Fatalf("changed password login: %v", err)
	}
	if w := f.request(t, http.MethodPost, "", "another password long enough"); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "current_password_invalid") {
		t.Fatalf("missing current password status=%d %s", w.Code, w.Body.String())
	}
}

func TestPostgresPasswordSurvivesStaleUserAndProfileUpdates(t *testing.T) {
	f := newPostgresPasswordFixture(t)
	if err := f.service.ChangePassword(t.Context(), f.token, postgresInitialPassword, "changed password long enough"); err != nil {
		t.Fatal(err)
	}
	stale := f.user
	stale.DisplayName = "Stale name"
	if _, err := f.repository.SaveUser(t.Context(), stale, stale.Revision); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("stale user update must conflict: %v", err)
	}
	principal := identity.Principal{SubjectID: f.user.ID}
	profile, err := f.service.GetAccountProfile(t.Context(), principal)
	if err != nil {
		t.Fatal(err)
	}
	profile.DisplayName = "Updated name"
	if _, err := f.service.SaveAccountProfile(t.Context(), principal, identity.SaveAccountProfileInput{Profile: profile, ExpectedRevision: profile.Revision, ExpectedUserRevision: profile.UserRevision}); err != nil {
		t.Fatalf("profile update: %v", err)
	}
	user, err := f.repository.FindUserByID(t.Context(), f.user.ID)
	if err != nil || user.DisplayName != profile.DisplayName {
		t.Fatalf("profile display name was not persisted: %v", err)
	}
	if _, err := identity.NewService(f.repository).Login(t.Context(), f.user.Email, "changed password long enough"); err != nil {
		t.Fatalf("user and profile updates must preserve the changed password: %v", err)
	}
}
