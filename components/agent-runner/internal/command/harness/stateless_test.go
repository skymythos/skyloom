package harness

import (
	"errors"
	"testing"
)

func TestStatelessCloudModeBlocksLocalSQLiteStores(t *testing.T) {
	t.Parallel()

	localLookup := func(string) (string, bool) { return "", false }
	cloudLookup := func(string) (string, bool) { return "true", true }

	if IsStatelessCloudMode(localLookup) {
		t.Fatal("default local/skymythos mode must not enable stateless cloud guard")
	}
	if !IsStatelessCloudMode(cloudLookup) {
		t.Fatal("expected stateless cloud mode when FUSION_RUNNER_STATELESS_CLOUD=true")
	}
	for _, db := range []string{"conversations.sqlite", "projection.sqlite", "metadata-archive.sqlite3", "execution.db"} {
		if err := GuardCloudNoSQLite(localLookup, db); err != nil {
			t.Fatalf("local mode should allow %s, got %v", db, err)
		}
		if err := GuardCloudNoSQLite(cloudLookup, db); !errors.Is(err, ErrLocalSQLiteForbiddenInCloudMode) {
			t.Fatalf("cloud mode must block %s, got %v", db, err)
		}
	}
}

func TestExecuteSandboxBlockedInStatelessCloudMode(t *testing.T) {
	t.Setenv(EnvStatelessCloudRunner, "true")
	err := Execute("fusion-harness", []string{"sandbox"})
	if !errors.Is(err, ErrLocalSQLiteForbiddenInCloudMode) {
		t.Fatalf("Execute(sandbox) in stateless cloud mode = %v, want ErrLocalSQLiteForbiddenInCloudMode", err)
	}
}
