package workspaceagent_test

import (
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"testing"
)

func applyClonePathMigration(t *testing.T, repository *workspaceagent.PostgresRepository, name string) {
	t.Helper()
	body, err := workspaceagent.MigrationFiles.ReadFile("migrations/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.PoolForTest().Exec(t.Context(), string(body)); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresRepositoryDirectoryNamesUpgrade038AndReplay039(t *testing.T) {
	repository, pool, workspace, user := newPostgresFixture(t, "clone-directory-names")
	legacyRepository := repository
	// 去除 039 标记，重建已发布 038 的原约束，先证明该版本确实拒绝 .github。
	if _, err := pool.Exec(t.Context(), `COMMENT ON CONSTRAINT workspace_agent_repository_clone_jobs_path_check ON workspace_agent_repository_clone_jobs IS NULL`); err != nil {
		t.Fatal(err)
	}
	applyClonePathMigration(t, repository, "038_repository_clone_nested_paths.sql")
	before := map[string]string{}
	for _, directory := range []string{"legacy checkout", "repo-1111111111111111", "repo-2222222222222222/MyRepo"} {
		value := projectClonePathRecord(workspace, user, directory)
		if _, err := legacyRepository.CreateRepositoryClone(t.Context(), value, 20); err != nil {
			t.Fatal(err)
		}
		before[value.ID] = clonePathRowSnapshot(t, pool, value.ID)
	}
	hidden := projectClonePathRecord(workspace, user, "repo-3333333333333333/.github")
	_, err := legacyRepository.CreateRepositoryClone(t.Context(), hidden, 20)
	requireClonePathCheckFailure(t, err, "workspace_agent_repository_clone_jobs_path_check")
	applyClonePathMigration(t, repository, "039_repository_clone_directory_names.sql")
	for _, value := range []workspaceagent.RepositoryCloneRecord{hidden, projectClonePathRecord(workspace, user, "repo-4444444444444444/-Repo"), projectClonePathRecord(workspace, user, "repo-5555555555555555/_Repo")} {
		if _, err := legacyRepository.CreateRepositoryClone(t.Context(), value, 20); err != nil {
			t.Fatal(err)
		}
		before[value.ID] = clonePathRowSnapshot(t, pool, value.ID)
	}
	for attempt := range 2 {
		applyClonePathMigration(t, repository, "039_repository_clone_directory_names.sql")
		if err := repository.Migrate(t.Context()); err != nil {
			t.Fatalf("full migration replay %d: %v", attempt, err)
		}
		for id, snapshot := range before {
			if got := clonePathRowSnapshot(t, pool, id); got != snapshot {
				t.Fatalf("replay changed row %s: before=%s after=%s", id, snapshot, got)
			}
		}
		replayed, err := legacyRepository.CreateRepositoryClone(t.Context(), hidden, 20)
		if err != nil || replayed.ID != hidden.ID || replayed.Path != hidden.Path {
			t.Fatalf("hidden directory replay=%+v err=%v", replayed, err)
		}
	}
}
