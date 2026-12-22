package identity

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

func (s *Service) RevokeWorkspaceInvitation(ctx context.Context, principal Principal, workspaceID, invitationID string) error {
	if !canManageWorkspace(principal, workspaceID) {
		return ErrForbidden
	}
	return s.repository.RevokeInvitation(ctx, invitationID, workspaceID, s.now().UTC())
}

func (s *Service) PreviewInvitation(ctx context.Context, token string) (InvitationPreview, error) {
	invitation, err := s.invitationForToken(ctx, token)
	if err != nil {
		return InvitationPreview{}, err
	}
	return InvitationPreview{WorkspaceID: invitation.WorkspaceID, Email: invitation.Email, Role: invitation.Role, ExpiresAt: invitation.ExpiresAt}, nil
}

func (s *Service) AcceptWorkspaceInvitation(ctx context.Context, token, displayName, password string) (LoginResult, error) {
	invitation, err := s.invitationForToken(ctx, token)
	if err != nil {
		return LoginResult{}, err
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" || len(displayName) > 128 || len(password) < 12 || len(password) > 128 {
		return LoginResult{}, ErrInvalid
	}
	now := s.now().UTC()
	err = s.repository.WithTx(ctx, func(repo Repository) error {
		return acceptInvitationInTx(ctx, repo, invitation, displayName, password, now)
	})
	if err != nil {
		return LoginResult{}, err
	}
	if s.invitationAcceptedBinder != nil {
		if bindErr := s.invitationAcceptedBinder(ctx, invitation.ID, invitation.WorkspaceID, invitation.Email); bindErr != nil {
			return LoginResult{}, bindErr
		}
	}
	return s.Login(ctx, invitation.Email, password)
}

func acceptInvitationInTx(ctx context.Context, repo Repository, invitation WorkspaceInvitation, displayName, password string, now time.Time) error {
	workspace, err := repo.FindWorkspace(ctx, invitation.WorkspaceID)
	if err != nil {
		return err
	}
	user, err := ensureInvitationUser(ctx, repo, invitation.Email, displayName, password, now)
	if err != nil {
		return err
	}
	if err = repo.UpsertOrganizationMembership(ctx, OrganizationMembership{OrganizationID: workspace.OrganizationID, UserID: user.ID, Role: OrganizationMember, CreatedAt: now}); err != nil {
		return err
	}
	if err = repo.UpsertMembership(ctx, Membership{UserID: user.ID, WorkspaceID: invitation.WorkspaceID, OrganizationID: workspace.OrganizationID, Role: invitation.Role, CreatedAt: now}); err != nil {
		return err
	}
	return repo.AcceptInvitation(ctx, invitation.ID, now)
}

func ensureInvitationUser(ctx context.Context, repo Repository, email, displayName, password string, now time.Time) (User, error) {
	user, err := repo.FindUserByEmail(ctx, email)
	if errors.Is(err, ErrNotFound) {
		return createInvitedUser(ctx, repo, email, displayName, password, now)
	}
	if err != nil || user.Status != UserActive || user.IsService() || !verifyPassword(user.PasswordHash, password) {
		return User{}, ErrAuthenticationFailed
	}
	return user, nil
}

func createInvitedUser(ctx context.Context, repo Repository, email, displayName, password string, now time.Time) (User, error) {
	hash, err := hashPassword(password)
	if err != nil {
		return User{}, err
	}
	id, err := newUUID()
	if err != nil {
		return User{}, err
	}
	user := User{ID: id, Email: email, DisplayName: displayName, Status: UserActive, PasswordHash: hash, CreatedAt: now, UpdatedAt: now}
	if err = repo.CreateUser(ctx, user); err != nil {
		return User{}, err
	}
	return user, nil
}

func (s *Service) invitationForToken(ctx context.Context, token string) (WorkspaceInvitation, error) {
	if token == "" {
		return WorkspaceInvitation{}, ErrInvalid
	}
	hash := sha256.Sum256([]byte(token))
	invitation, err := s.repository.FindInvitationByTokenHash(ctx, hash[:])
	if err != nil || invitation.AcceptedAt != nil || invitation.RevokedAt != nil || !s.now().UTC().Before(invitation.ExpiresAt) {
		return WorkspaceInvitation{}, ErrNotFound
	}
	return invitation, nil
}

func (s *Service) InvitationHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.PathValue("token")
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			preview, err := s.PreviewInvitation(r.Context(), token)
			if err != nil {
				writeWorkspaceAccessError(w, err)
				return
			}
			_ = json.NewEncoder(w).Encode(preview)
			return
		}
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		preview, err := s.PreviewInvitation(r.Context(), token)
		if err != nil {
			writeWorkspaceAccessError(w, err)
			return
		}
		var input struct {
			DisplayName string `json:"displayName"`
			Password    string `json:"password"`
		}
		if err := jsonDecodeLimited(w, r, &input); err != nil {
			writeWorkspaceAccessError(w, ErrInvalid)
			return
		}
		result, err := s.AcceptWorkspaceInvitation(r.Context(), token, input.DisplayName, input.Password)
		if err != nil {
			writeWorkspaceAccessError(w, err)
			return
		}
		// #nosec G124 -- 兼容无 TLS 终止反代与本地 HTTP 环境（Secure 按 r.TLS != nil 设置），已启用 HttpOnly 与 SameSiteStrictMode。
		http.SetCookie(w, &http.Cookie{Name: browserSessionCookie, Value: result.Token, Path: "/", Expires: result.ExpiresAt, MaxAge: int(time.Until(result.ExpiresAt).Seconds()), HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
		_ = json.NewEncoder(w).Encode(map[string]string{"workspaceId": preview.WorkspaceID})
	})
}

func writeWorkspaceAccessError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrForbidden):
		http.Error(w, "forbidden", http.StatusForbidden)
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, ErrConflict), errors.Is(err, ErrLastWorkspaceAdmin):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, ErrInvalid), errors.Is(err, ErrAuthenticationFailed):
		http.Error(w, "invalid request", http.StatusBadRequest)
	default:
		http.Error(w, "workspace access operation failed", http.StatusInternalServerError)
	}
}
