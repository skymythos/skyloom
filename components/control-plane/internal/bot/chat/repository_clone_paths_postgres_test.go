package workspaceagent_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func projectClonePathRecord(workspace, user, directory string) workspaceagent.RepositoryCloneRecord {
	now := time.Now().UTC()
	return workspaceagent.RepositoryCloneRecord{
		RepositoryCloneJob: workspaceagent.RepositoryCloneJob{ID: uuid.NewString(), Path: "repositories/" + directory, State: workspaceagent.RepositoryCloneQueued, CreatedAt: now, UpdatedAt: now},
		WorkspaceID:        workspace, ProjectID: "project-clone-paths", UserID: user,
		RequestID: uuid.NewString(), RequestSHA256: strings.Repeat("a", 64),
		URL: "https://git.example/Owner/MyRepo.git", Directory: directory, DestinationKey: directory,
	}
}

func clonePathRowSnapshot(t *testing.T, pool *pgxpool.Pool, id string) string {
	t.Helper()
	var snapshot string
	if err := pool.QueryRow(t.Context(), `SELECT row_to_json(job)::text FROM workspace_agent_repository_clone_jobs job WHERE id=$1`, id).Scan(&snapshot); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func requireClonePathCheckFailure(t *testing.T, err error, constraint string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != constraint {
		t.Fatalf("expected PostgreSQL CHECK %s, got %v", constraint, err)
	}
}

// 从线上旧约束升级，重复迁移同时保留旧行、新行和原请求的幂等身份。
func TestPostgresRepositoryClonePathMigrationPreservesLegacyJobsOnReplay(t *testing.T) {
	repository, pool, workspace, user := newPostgresFixture(t, "clone-path-upgrade")
	_, err := pool.Exec(t.Context(), `ALTER TABLE workspace_agent_repository_clone_jobs
		DROP CONSTRAINT workspace_agent_repository_clone_jobs_path_check,
		DROP CONSTRAINT workspace_agent_repository_clone_jobs_destination_key_check,
		ADD CONSTRAINT workspace_agent_repository_clone_jobs_path_check CHECK (path ~ '^repositories/[^/]+$'),
		ADD CONSTRAINT workspace_agent_repository_clone_jobs_destination_key_check CHECK (length(destination_key) BETWEEN 1 AND 128)`)
	if err != nil {
		t.Fatal(err)
	}
	legacyRepository := repository
	legacy := projectClonePathRecord(workspace, user, "repo-1111111111111111")
	if _, err = legacyRepository.CreateRepositoryClone(t.Context(), legacy, 20); err != nil {
		t.Fatal(err)
	}
	before := clonePathRowSnapshot(t, pool, legacy.ID)
	nested := projectClonePathRecord(workspace, user, "repo-2222222222222222/MyRepo")
	_, err = legacyRepository.CreateRepositoryClone(t.Context(), nested, 20)
	requireClonePathCheckFailure(t, err, "workspace_agent_repository_clone_jobs_path_check")
	for attempt := range 2 {
		if err = repository.Migrate(t.Context()); err != nil {
			t.Fatalf("migration %d: %v", attempt, err)
		}
		if after := clonePathRowSnapshot(t, pool, legacy.ID); after != before {
			t.Fatalf("migration changed legacy job: before=%s after=%s", before, after)
		}
		replayed, replayErr := legacyRepository.CreateRepositoryClone(t.Context(), legacy, 20)
		if replayErr != nil || replayed.ID != legacy.ID || replayed.Path != legacy.Path {
			t.Fatalf("legacy replay=%+v err=%v", replayed, replayErr)
		}
		created, createErr := legacyRepository.CreateRepositoryClone(t.Context(), nested, 20)
		if createErr != nil || created.ID != nested.ID || created.Path != nested.Path {
			t.Fatalf("nested create/replay=%+v err=%v", created, createErr)
		}
	}
}

// 升级前 PG 历史任务的最长原名和混合大小写原名仍可由兼容 worker 完成持久化生命周期。
func TestPostgresProjectCloneNestedPathsSurviveQueueLifecycle(t *testing.T) {
	repository, _, workspace, user := newPostgresFixture(t, "clone-nested-lifecycle")
	legacyRepository := repository
	queue := workspaceagent.ProjectRepositoryCloneQueue{PostgresRepository: repository}
	for _, leaf := range []string{strings.Repeat("N", 128), "MyRepo", ".github", "-Repo", "_Repo"} {
		t.Run(leaf, func(t *testing.T) {
			value := projectClonePathRecord(workspace, user, "repo-1111111111111111/"+leaf)
			created, err := legacyRepository.CreateRepositoryClone(t.Context(), value, 20)
			if err != nil || created.Path != value.Path || created.DestinationKey != value.DestinationKey {
				t.Fatalf("create=%+v err=%v", created, err)
			}
			replayed, err := legacyRepository.CreateRepositoryClone(t.Context(), value, 20)
			if err != nil || replayed.ID != created.ID {
				t.Fatalf("replay=%+v err=%v", replayed, err)
			}
			claimed, err := queue.ClaimRepositoryClone(t.Context(), "nested-worker", time.Minute, time.Now().UTC())
			if err != nil || claimed.ID != created.ID || claimed.Directory != value.Directory {
				t.Fatalf("claim=%+v err=%v", claimed, err)
			}
			if err = queue.CompleteRepositoryClone(t.Context(), claimed.ID, "nested-worker", workspaceagent.RepositoryCloneSucceeded, value.Path, "", time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
			listed, err := legacyRepository.ListProjectRepositoryClones(t.Context(), user, workspace, value.ProjectID, "")
			if err != nil {
				t.Fatal(err)
			}
			for _, job := range listed {
				if job.ID == created.ID && job.State == workspaceagent.RepositoryCloneSucceeded && job.Path == value.Path && job.DestinationKey == value.DestinationKey {
					return
				}
			}
			t.Fatalf("completed nested job missing: %+v", listed)
		})
	}
}

func TestPostgresRepositoryClonePathsRejectUnsafeNestedTargets(t *testing.T) {
	repository, _, workspace, user := newPostgresFixture(t, "clone-invalid-paths")
	legacyRepository := repository
	for _, directory := range []string{
		"owner/MyRepo", "repo-1234/MyRepo", "repo-1111111111111111/repo/deep",
		"repo-1111111111111111/", "repo-1111111111111111/.", "repo-1111111111111111/..",
		"repo-1111111111111111/.git", "repo-1111111111111111/.fusion",
		"repo-1111111111111111/My Repo", `repo-1111111111111111/My\Repo`,
		"repo-1111111111111111/" + strings.Repeat("N", 129),
	} {
		t.Run(directory, func(t *testing.T) {
			value := projectClonePathRecord(workspace, user, directory)
			// 独立检查 path 约束，避免超长目标同时命中 destination_key 约束。
			value.DestinationKey = "invalid-target"
			_, err := legacyRepository.CreateRepositoryClone(t.Context(), value, 20)
			requireClonePathCheckFailure(t, err, "workspace_agent_repository_clone_jobs_path_check")
		})
	}
	for _, destination := range []string{"", strings.Repeat("N", 151)} {
		value := projectClonePathRecord(workspace, user, "legacy")
		value.DestinationKey = destination
		_, err := legacyRepository.CreateRepositoryClone(t.Context(), value, 20)
		requireClonePathCheckFailure(t, err, "workspace_agent_repository_clone_jobs_destination_key_check")
	}
}
