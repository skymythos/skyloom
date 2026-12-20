package identity

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"
)

// SessionAuthenticationTime 返回有效会话最初认证时间，不延长会话或签发新会话。
// 例如复用一小时前的会话 → 原 CreatedAt；已撤销或过期 → ErrAuthenticationFailed。
func (s *Service) SessionAuthenticationTime(ctx context.Context, token string) (time.Time, error) {
	hash := sha256.Sum256([]byte(token))
	session, err := s.repository.FindSessionByTokenHash(ctx, hash[:])
	if errors.Is(err, ErrNotFound) {
		return time.Time{}, ErrAuthenticationFailed
	}
	if err != nil {
		return time.Time{}, err
	}
	now := s.now().UTC()
	if session.RevokedAt != nil || !now.Before(session.IdleExpires) || !now.Before(session.AbsoluteEnds) {
		return time.Time{}, ErrAuthenticationFailed
	}
	return session.CreatedAt, nil
}
