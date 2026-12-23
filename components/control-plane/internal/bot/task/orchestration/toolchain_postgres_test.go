package remotetask

import (
	"context"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
)

func TestPostgresReplacementToolchainPreservesOmittedEmptyDecisions(t *testing.T) {
	repository, pool, workspace := newPostgresCreationFixture(t, "toolchain-empty")
	record := validV1PersistedRecord()
	record.WorkspaceID, record.Request.WorkspaceID = workspace, workspace
	record.ToolchainLock = testToolchainLock()
	record.ToolchainLock.Inputs = []toolchain.Input{}
	for index := range record.ToolchainLock.Components {
		record.ToolchainLock.Components[index].Activation = map[string]string{}
	}
	if _, err := repository.Create(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := reloaded.Get(t.Context(), record.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{resolveToolchain: func(context.Context, CreateRequest, gitconnector.ResolvedCredential, string, string, RuntimeSelection) (toolchain.Lock, error) {
		return record.ToolchainLock, nil
	}}
	runtime := RuntimeSelection{RunnerImage: "registry.example/runner@" + record.ToolchainLock.Components[0].RunnerImageDigest}
	if _, err := manager.prepareReplacementToolchain(t.Context(), record.Request, frozen.ToolchainLock, gitconnector.ResolvedCredential{}, record.Request.Repository, runtime); err != nil {
		t.Fatalf("persisted empty optional fields prevented replacement: %v", err)
	}
}
