package identity

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	BrowserSessionCookie = browserSessionCookie
	MaxBrowserSessions   = maxBrowserSessions
)

var (
	IdentityMigration             = identityMigration
	ExternalIdentityMigration     = externalIdentityMigration
	FindPublicWorkspace           = findPublicWorkspace
	HashPassword                  = hashPassword
	NewUUID                       = newUUID
	AdvanceOnboarding             = advanceOnboarding
	IdentityMigrations            = identityMigrations
	DefaultWorkspaceNameMigration = defaultWorkspaceNameMigration
)

func Now(s *Service) time.Time { return s.now() }

func SetNow(s *Service, fn func() time.Time) { s.now = fn }

func GetRepository(s *Service) Repository { return s.repository }

func SetRepository(s *Service, r Repository) { s.repository = r }

func IssueSession(ctx context.Context, s *Service, repository Repository, userID string) (LoginResult, error) {
	return s.issueSession(ctx, repository, userID)
}

func PoolForTest(r *PostgresRepository) *pgxpool.Pool { return r.pool }

func ExecForTest(ctx context.Context, r *PostgresRepository, sql string, args ...any) error {
	_, err := r.query.Exec(ctx, sql, args...)
	return err
}

func SeedBrowserSessionsForTest(a *StaticBearerAuthenticator, now time.Time) {
	a.sessions["expired"] = browserSession{expiresAt: now.Add(-time.Minute)}
	for index := range maxBrowserSessions {
		a.sessions[string(rune(index+1))] = browserSession{expiresAt: now.Add(time.Duration(index+1) * time.Minute)}
	}
}

func BrowserSessionCount(a *StaticBearerAuthenticator) int {
	a.sessionsMu.Lock()
	defer a.sessionsMu.Unlock()
	return len(a.sessions)
}

func HasBrowserSession(a *StaticBearerAuthenticator, key string) bool {
	a.sessionsMu.Lock()
	defer a.sessionsMu.Unlock()
	_, exists := a.sessions[key]
	return exists
}
