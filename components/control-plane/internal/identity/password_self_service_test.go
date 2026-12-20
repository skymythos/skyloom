package identity_test

import (
	"context"
	"errors"
	"fmt"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type passwordFixture struct {
	repo     *identitytest.MemoryRepository
	identity *identity.Service
	user     identity.User
	session  identity.LoginResult
}

func newPasswordFixture(t *testing.T) passwordFixture {
	t.Helper()
	repo := identitytest.NewMemoryRepository()
	service := identity.NewService(repo)
	user, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.Login(t.Context(), user.Email, "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	return passwordFixture{repo: repo, identity: service, user: user, session: session}
}

func TestPasswordHTTP(t *testing.T) {
	f := newPasswordFixture(t)
	handler := f.identity.PasswordHandler()
	request := func(method, body, token, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://fusion.example/auth/password", strings.NewReader(body))
		if token != "" {
			r.AddCookie(&http.Cookie{Name: identity.BrowserSessionCookie, Value: token})
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	post := func(current, next string) *httptest.ResponseRecorder {
		return request("POST", `{"currentPassword":"`+current+`","newPassword":"`+next+`"}`, f.session.Token, "https://fusion.example")
	}
	if w := request("GET", "", f.session.Token, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"hasPassword":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("POST", `{}`, "", "https://fusion.example"); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := request("POST", `{}`, f.session.Token, "https://evil.example"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := post("wrong", "new password long enough"); w.Code != 400 || !strings.Contains(w.Body.String(), "current_password_invalid") {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, err := f.identity.Login(t.Context(), f.user.Email, "correct horse battery staple"); err != nil {
		t.Fatal(err)
	}
	if w := post("correct horse battery staple", "new password long enough"); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, err := f.identity.Login(t.Context(), f.user.Email, "correct horse battery staple"); err == nil {
		t.Fatal("old password accepted")
	}
	if _, err := f.identity.Login(t.Context(), f.user.Email, "new password long enough"); err != nil {
		t.Fatal(err)
	}
	if err := f.identity.Logout(t.Context(), f.session.Token); err != nil {
		t.Fatal(err)
	}
	if w := post("new password long enough", "another password long enough"); w.Code != 401 {
		t.Fatal(w.Code, w.Body.String())
	}
}

// 首次设密不限制登录后的时间窗口，有效会话在一小时后仍可设置密码。
func TestPasswordFirstSettingAfterOneHour(t *testing.T) {
	f := newPasswordFixture(t)
	user, err := f.repo.FindUserByID(t.Context(), f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	user.PasswordHash = ""
	if _, err := f.repo.SaveUser(t.Context(), user, user.Revision); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	identity.SetNow(f.identity, func() time.Time { return now.Add(time.Hour) })
	if err := f.identity.ChangePassword(t.Context(), f.session.Token, "", "first password long enough"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.identity.Login(t.Context(), user.Email, "first password long enough"); err != nil {
		t.Fatal(err)
	}
}

// 企业 IM 开户六分钟后，通过原会话首次设密；随后可密码登录，且修改必须验证旧密码。
func TestEnterpriseLoginFirstPasswordWithoutTimeWindow(t *testing.T) {
	repo := identitytest.NewMemoryRepository()
	service := identity.NewService(repo)
	if _, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	identity.SetNow(service, func() time.Time { return now })
	external := identity.ExternalIdentity{ConnectionID: "lark-primary", Provider: "lark", Issuer: "tenant-a", Subject: "im-member", Email: "im-member@example.com", DisplayName: "IM Member"}
	login, err := service.ExternalLogin(t.Context(), external, identity.ExternalLoginConfig{AutoProvision: true})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(6 * time.Minute)
	r := httptest.NewRequest(http.MethodPost, "https://fusion.example/auth/password", strings.NewReader(`{"currentPassword":"","newPassword":"first password long enough"}`))
	r.AddCookie(&http.Cookie{Name: identity.BrowserSessionCookie, Value: login.Token})
	r.Header.Set("Origin", "https://fusion.example")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	service.PasswordHandler().ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("first password status=%d %s", w.Code, w.Body.String())
	}
	if _, err = service.Login(t.Context(), external.Email, "first password long enough"); err != nil {
		t.Fatal(err)
	}
	if err = service.ChangePassword(t.Context(), login.Token, "", "another password long enough"); err == nil || err.Error() != "current_password_invalid" {
		t.Fatalf("password overwrite without current password: %v", err)
	}
	configured, err := service.PasswordConfigured(t.Context(), login.Token)
	if err != nil || !configured {
		t.Fatalf("configured=%t err=%v", configured, err)
	}
	if _, err = service.ExternalLogin(t.Context(), external, identity.ExternalLoginConfig{}); err != nil {
		t.Fatalf("enterprise sign-in after setting password: %v", err)
	}
}

func TestPasswordHTTPRejectsUnsafeRequests(t *testing.T) {
	f := newPasswordFixture(t)
	for _, tc := range []struct{ name, origin, contentType string }{
		{"missing origin", "", "application/json"},
		{"wrong content type", "https://fusion.example", "text/plain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "https://fusion.example/auth/password", strings.NewReader(`{"currentPassword":"correct horse battery staple","newPassword":"new password long enough"}`))
			r.AddCookie(&http.Cookie{Name: identity.BrowserSessionCookie, Value: f.session.Token})
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("Content-Type", tc.contentType)
			w := httptest.NewRecorder()
			f.identity.PasswordHandler().ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
		})
	}
	if _, err := f.identity.Login(t.Context(), f.user.Email, "correct horse battery staple"); err != nil {
		t.Fatal(err)
	}
}

type passwordReadFailureRepository struct {
	identity.Repository
	operation string
	failure   error
}

func (r passwordReadFailureRepository) WithTx(ctx context.Context, fn func(identity.Repository) error) error {
	return r.Repository.WithTx(ctx, func(repo identity.Repository) error {
		r.Repository = repo
		return fn(r)
	})
}

func (r passwordReadFailureRepository) FindSessionByTokenHash(ctx context.Context, hash []byte) (identity.Session, error) {
	if r.operation == "session" {
		return identity.Session{}, r.failure
	}
	return r.Repository.FindSessionByTokenHash(ctx, hash)
}

func (r passwordReadFailureRepository) FindUserByID(ctx context.Context, userID string) (identity.User, error) {
	if r.operation == "user" {
		return identity.User{}, r.failure
	}
	return r.Repository.FindUserByID(ctx, userID)
}

func TestPasswordRepositoryFailuresPreserveErrorAndPassword(t *testing.T) {
	for _, operation := range []string{"session", "user"} {
		t.Run(operation, func(t *testing.T) {
			f := newPasswordFixture(t)
			before, err := f.repo.FindUserByID(t.Context(), f.user.ID)
			if err != nil {
				t.Fatal(err)
			}
			failure := errors.New("repository temporarily unavailable")
			identity.SetRepository(f.identity, passwordReadFailureRepository{Repository: f.repo, operation: operation, failure: failure})
			if _, err := f.identity.PasswordConfigured(t.Context(), f.session.Token); !errors.Is(err, failure) {
				t.Fatalf("password status lost repository error: %v", err)
			}
			if err := f.identity.ChangePassword(t.Context(), f.session.Token, "correct horse battery staple", "another password long enough"); !errors.Is(err, failure) {
				t.Fatalf("password write lost repository error: %v", err)
			}
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				r := httptest.NewRequest(method, "https://fusion.example/auth/password", strings.NewReader(`{"currentPassword":"correct horse battery staple","newPassword":"another password long enough"}`))
				r.AddCookie(&http.Cookie{Name: identity.BrowserSessionCookie, Value: f.session.Token})
				r.Header.Set("Origin", "https://fusion.example")
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				f.identity.PasswordHandler().ServeHTTP(w, r)
				if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"code":"unavailable"`) {
					t.Fatalf("%s returned %d: %s", method, w.Code, w.Body.String())
				}
			}
			user, err := f.repo.FindUserByID(t.Context(), f.user.ID)
			if err != nil || user.PasswordHash != before.PasswordHash {
				t.Fatalf("repository failure changed password: %v", err)
			}
		})
	}
}

func TestPasswordOperationsRejectUnavailablePrincipal(t *testing.T) {
	for _, mode := range []string{"missing-session", "empty-session", "absolute-expiry", "missing-user", "service-user"} {
		t.Run(mode, func(t *testing.T) {
			f := newPasswordFixture(t)
			switch mode {
			case "missing-session":
				f.repo.ClearSessions()
			case "empty-session", "absolute-expiry":
				f.repo.MutateSessionsForTest(func(session identity.Session) identity.Session {
					if mode == "empty-session" {
						session.ID = ""
					} else {
						session.AbsoluteEnds = identity.Now(f.identity).Add(-time.Second)
					}
					return session
				})
			case "missing-user":
				f.repo.DeleteUserForTest(f.user.ID)
			case "service-user":
				f.repo.MutateUserForTest(f.user.ID, func(user identity.User) identity.User {
					user.Kind = identity.UserKindService
					return user
				})
			}
			if _, err := f.identity.PasswordConfigured(t.Context(), f.session.Token); !errors.Is(err, identity.ErrAuthenticationFailed) {
				t.Fatalf("password status accepted unavailable principal: %v", err)
			}
			if err := f.identity.ChangePassword(t.Context(), f.session.Token, "correct horse battery staple", "another password long enough"); !errors.Is(err, identity.ErrAuthenticationFailed) {
				t.Fatalf("password write accepted unavailable principal: %v", err)
			}
		})
	}
}

func TestPasswordLengthBoundaries(t *testing.T) {
	for _, tc := range []struct {
		length int
		valid  bool
	}{{11, false}, {12, true}, {128, true}, {129, false}} {
		t.Run(fmt.Sprintf("length_%d", tc.length), func(t *testing.T) {
			f := newPasswordFixture(t)
			next := strings.Repeat("x", tc.length)
			err := f.identity.ChangePassword(t.Context(), f.session.Token, "correct horse battery staple", next)
			if tc.valid {
				if err != nil {
					t.Fatal(err)
				}
				if _, err = f.identity.Login(t.Context(), f.user.Email, next); err != nil {
					t.Fatal(err)
				}
			} else {
				var passwordErr *identity.PasswordError
				if !errors.As(err, &passwordErr) || passwordErr.Code != "password_invalid" {
					t.Fatalf("unexpected error: %v", err)
				}
				if _, err = f.identity.Login(t.Context(), f.user.Email, "correct horse battery staple"); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// 取消首次设密的时间窗口后，过期/撤销会话与停用账号仍不得首次设密或修改密码。
func TestPasswordRejectsInvalidSessionAndSuspendedUser(t *testing.T) {
	for _, mode := range []string{"expired", "revoked", "suspended"} {
		for _, hasPassword := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/password=%t", mode, hasPassword), func(t *testing.T) {
				f := newPasswordFixture(t)
				user, err := f.repo.FindUserByID(t.Context(), f.user.ID)
				if err != nil {
					t.Fatal(err)
				}
				if !hasPassword {
					user.PasswordHash = ""
				}
				if mode == "suspended" {
					user.Status = identity.UserSuspended
				}
				if _, err = f.repo.SaveUser(t.Context(), user, user.Revision); err != nil {
					t.Fatal(err)
				}
				originalHash := user.PasswordHash
				if mode == "expired" {
					identity.SetNow(f.identity, func() time.Time { return f.session.ExpiresAt.Add(time.Second) })
				}
				if mode == "revoked" {
					if err = f.identity.Logout(t.Context(), f.session.Token); err != nil {
						t.Fatal(err)
					}
				}
				r := httptest.NewRequest(http.MethodPost, "https://fusion.example/auth/password", strings.NewReader(`{"currentPassword":"correct horse battery staple","newPassword":"new password long enough"}`))
				r.AddCookie(&http.Cookie{Name: identity.BrowserSessionCookie, Value: f.session.Token})
				r.Header.Set("Origin", "https://fusion.example")
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				f.identity.PasswordHandler().ServeHTTP(w, r)
				if w.Code != http.StatusUnauthorized {
					t.Fatalf("status %d: %s", w.Code, w.Body.String())
				}
				user, err = f.repo.FindUserByID(t.Context(), f.user.ID)
				if err != nil {
					t.Fatal(err)
				}
				if user.PasswordHash != originalHash {
					t.Fatal("password changed")
				}
			})
		}
	}
}
