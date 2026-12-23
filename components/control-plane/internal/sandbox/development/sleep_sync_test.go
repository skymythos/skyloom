package developmentenvironment

import (
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

func TestTwoTierSleepPreservesEnvironmentGenerationAndIncrementsIncarnation(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	state := workspacesync.WorkspaceRuntimeState{
		EnvironmentGeneration: 7,
		SandboxIncarnation:    1,
		SandboxID:             "sb-old",
		Phase:                 workspacesync.PhaseRunning,
		RunningImageDigest:    "sha256:old",
		LastActivityAt:        now.Add(-20 * time.Minute),
	}
	action := EvaluateTwoTierSleep(state, "sha256:new", now, workspacesync.SleepPolicy{ClusterSupportsPause: true})
	if action != workspacesync.ActionDestroyForImageUpgrade {
		t.Fatalf("expected ActionDestroyForImageUpgrade, got %s", action)
	}
	engine := workspacesync.NewSyncEngine(transcriptstore.NewMemoryBlobSink())
	scope := workspacesync.TenantScope{OrgID: "org1", WorkspaceID: "ws1", UserID: "u1"}
	destroyed, syncRes, err := TransitionTwoTierSleep(t.Context(), engine, scope, state, action, nil, []workspacesync.LocalFile{
		{Layer: workspacesync.LayerRepositories, RelPath: "app.js", Content: []byte("console.log(1)")},
		{Layer: workspacesync.LayerRepositories, RelPath: ".ssh/id_rsa", Content: []byte("secret")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if destroyed.EnvironmentGeneration != 7 || destroyed.Phase != workspacesync.PhaseDestroyed || syncRes.ExcludedFiles != 1 {
		t.Fatalf("unexpected destroyed state=%+v syncRes=%+v", destroyed, syncRes)
	}
	woken := workspacesync.WakeWithFreshSandbox(destroyed, "sb-new", "sha256:new", now.Add(time.Minute))
	if woken.EnvironmentGeneration != 7 || woken.SandboxIncarnation != 2 || woken.SandboxID != "sb-new" {
		t.Fatalf("unexpected woken state=%+v", woken)
	}
}
