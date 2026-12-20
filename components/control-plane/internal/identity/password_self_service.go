package identity

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// PasswordError 表示自助密码操作被拒绝的原因。
type PasswordError struct{ Code string }

func (e *PasswordError) Error() string { return e.Code }

// PasswordConfigured 查询有效浏览器会话所属用户是否设置了密码。
func (s *Service) PasswordConfigured(ctx context.Context, token string) (bool, error) {
	_, user, err := s.passwordSession(ctx, s.repository, token)
	if err != nil {
		return false, err
	}
	return user.PasswordHash != "", nil
}

// ChangePassword 在事务内验证有效会话，已有密码时还须验证旧密码，再按版本保存。
// 首次设密只要求当前会话有效；例如企业 IM 登录一小时后仍可直接设置密码。
func (s *Service) ChangePassword(ctx context.Context, token, current, next string) error {
	if len(next) < 12 || len(next) > 128 {
		return &PasswordError{Code: "password_invalid"}
	}
	return s.repository.WithTx(ctx, func(repo Repository) error {
		_, user, err := s.passwordSession(ctx, repo, token)
		if err != nil {
			return err
		}
		if user.PasswordHash != "" {
			if !verifyPassword(user.PasswordHash, current) {
				return &PasswordError{Code: "current_password_invalid"}
			}
		}
		hash, err := hashPassword(next)
		if err != nil {
			return err
		}
		user.PasswordHash = hash
		user.UpdatedAt = s.now().UTC()
		_, err = repo.SaveUser(ctx, user, user.Revision)
		return err
	})
}

// passwordSession 校验密码操作使用的浏览器会话；外部登录与密码登录共享此边界。
func (s *Service) passwordSession(ctx context.Context, repo Repository, token string) (Session, User, error) {
	hash := sha256.Sum256([]byte(token))
	session, err := repo.FindSessionByTokenHash(ctx, hash[:])
	if errors.Is(err, ErrNotFound) {
		return Session{}, User{}, ErrAuthenticationFailed
	}
	if err != nil {
		return Session{}, User{}, err
	}
	now := s.now()
	if session.ID == "" || session.RevokedAt != nil || !now.Before(session.IdleExpires) || !now.Before(session.AbsoluteEnds) {
		return Session{}, User{}, ErrAuthenticationFailed
	}
	user, err := passwordSessionUser(ctx, repo, session.UserID)
	return session, user, err
}

func passwordSessionUser(ctx context.Context, repo Repository, userID string) (User, error) {
	user, err := repo.FindUserByID(ctx, userID)
	if errors.Is(err, ErrNotFound) {
		return User{}, ErrAuthenticationFailed
	}
	if err != nil {
		return User{}, err
	}
	if user.Status != UserActive || user.IsService() {
		return User{}, ErrAuthenticationFailed
	}
	return user, nil
}

// PasswordHandler 只接受真实浏览器会话，并对写入校验同源请求。
func (s *Service) PasswordHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token := BrowserSessionCredential(r)
		if token == "" {
			passwordHTTPError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if r.Method == http.MethodPost && !passwordSameOrigin(r) {
			passwordHTTPError(w, http.StatusForbidden, "invalid_origin")
			return
		}
		if r.Method == http.MethodGet {
			s.passwordStatus(w, r, token)
			return
		}
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var input struct {
			Current string `json:"currentPassword"`
			New     string `json:"newPassword"`
		}
		if err := jsonDecodeLimited(w, r, &input); err != nil {
			passwordHTTPError(w, http.StatusBadRequest, "password_invalid")
			return
		}
		if err := s.ChangePassword(r.Context(), token, input.Current, input.New); err != nil {
			passwordWriteError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func passwordSameOrigin(r *http.Request) bool {
	origin, err := url.Parse(r.Header.Get("Origin"))
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" || !strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]), "application/json") {
		return false
	}
	return err == nil && origin.User == nil && (origin.Scheme == "https" || origin.Scheme == "http") && strings.EqualFold(origin.Host, r.Host) && origin.Path == "" && origin.RawQuery == "" && origin.Fragment == ""
}
func passwordWriteError(w http.ResponseWriter, err error) {
	var passwordErr *PasswordError
	switch {
	case errors.Is(err, ErrAuthenticationFailed):
		passwordHTTPError(w, http.StatusUnauthorized, "unauthorized")
	case errors.As(err, &passwordErr):
		passwordHTTPError(w, http.StatusBadRequest, passwordErr.Code)
	default:
		passwordHTTPError(w, http.StatusServiceUnavailable, "unavailable")
	}
}
func passwordHTTPError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code})
}

func (s *Service) passwordStatus(w http.ResponseWriter, r *http.Request, token string) {
	configured, err := s.PasswordConfigured(r.Context(), token)
	if err != nil {
		passwordWriteError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"hasPassword": configured})
}
