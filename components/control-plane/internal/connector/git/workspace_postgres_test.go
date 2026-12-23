package gitconnector_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func workspacePostgresFixture(t *testing.T) (*gitconnector.PostgresRepository, string) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	iamRepository := identity.NewPostgresRepository(pool)
	if err := iamRepository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	service := identity.NewService(iamRepository)
	if _, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "workspace-git@example.test", DisplayName: "Git", Password: "correct horse battery staple", OrganizationName: "Team", OrganizationSlug: "team"}); err != nil {
		t.Fatal(err)
	}
	workspaces, err := iamRepository.ListWorkspaces(t.Context(), identity.DefaultOrganizationID, false)
	if err != nil || len(workspaces) != 1 {
		t.Fatalf("workspaces %#v %v", workspaces, err)
	}
	repository := gitconnector.NewPostgresRepository(pool)
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.SaveConnector(t.Context(), gitconnector.Connector{ID: "git", Name: "Git", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Enabled: true}, 0); err != nil {
		t.Fatal(err)
	}
	return repository, workspaces[0].ID
}

func TestWorkspaceGitPostgresCASAndRevokedHistory(t *testing.T) {
	repository, workspaceID := workspacePostgresFixture(t)
	value := gitconnector.EncryptedWorkspaceCredential{WorkspaceID: workspaceID, ConnectorID: "git", Ciphertext: "cipher", WrappedDEK: "wrapped", KeyVersion: "v1", Configured: true, UpdatedAt: time.Now().UTC()}
	if _, err := repository.SaveWorkspaceCredential(t.Context(), value, 9); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("missing CAS: %v", err)
	}
	if _, err := repository.GetWorkspaceCredential(t.Context(), workspaceID, "git", 0); !errors.Is(err, gitconnector.ErrNotFound) {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	var group sync.WaitGroup
	for range 2 {
		group.Go(func() {
			_, err := repository.SaveWorkspaceCredential(t.Context(), value, 0)
			results <- err
		})
	}
	group.Wait()
	close(results)
	wins, conflicts := 0, 0
	for err := range results {
		if err == nil {
			wins++
		} else if errors.Is(err, gitconnector.ErrRevisionConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("CAS wins %d conflicts %d", wins, conflicts)
	}
	if _, err := repository.SaveWorkspaceCredential(t.Context(), value, 1); err != nil {
		t.Fatal(err)
	}
	old, err := repository.GetWorkspaceCredential(t.Context(), workspaceID, "git", 1)
	if err != nil || old.Revision != 1 {
		t.Fatal(err)
	}
	value.Configured, value.Ciphertext, value.WrappedDEK = false, "", ""
	if _, err := repository.SaveWorkspaceCredential(t.Context(), value, 2); err != nil {
		t.Fatal(err)
	}
	value.Configured, value.Ciphertext, value.WrappedDEK = true, "new-cipher", "new-wrap"
	if _, err := repository.SaveWorkspaceCredential(t.Context(), value, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetWorkspaceCredential(t.Context(), workspaceID, "git", 1); !errors.Is(err, gitconnector.ErrNotFound) {
		t.Fatal("revoked version revived", err)
	}
	if _, err := repository.GetWorkspaceCredential(t.Context(), workspaceID, "git", 99); !errors.Is(err, gitconnector.ErrNotFound) {
		t.Fatal(err)
	}
}
