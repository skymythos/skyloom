package remotetask

import (
	"errors"
	"reflect"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

func TestCreateAcceptsIndependentArtifactConfigurationAndRejectsChangedIntent(t *testing.T) {
	repository := newMemoryRecordRepository()
	manager := &Manager{
		creationRepository: repository,
		now:                time.Now,
		records:            map[string]persistedRecord{},
		authorizeCreation:  allowTaskCreationForTest,
		modelPolicies:      allowTaskModelsForTest{},
		resolveModel:       availableCreationModel,
		resolveGit:         testGitResolver,
	}
	selection := &artifactruntime.Selection{
		EnvironmentID: artifactruntime.DefaultEnvironmentID,
		Artifacts:     []artifactruntime.Binding{{Kind: "skill", ID: "selected-skill", Version: "1.0.0", TemplateVersion: "1.0.0"}},
	}
	request := taskcontract.CreateRequest{
		WorkspaceID: "workspace-a", CreatedByUserID: "user-a",
		Repository: "https://example.test/repo", BaseBranch: "main",
		IdempotencyKey: "artifact-selection", ArtifactConfiguration: selection,
	}
	taskID, err := manager.Create(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	selection.Artifacts[0].ID = "changed-after-acceptance"
	accepted, err := repository.Get(t.Context(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	want := artifactruntime.Selection{
		EnvironmentID: artifactruntime.DefaultEnvironmentID,
		Artifacts:     []artifactruntime.Binding{{Kind: "skill", ID: "selected-skill", Version: "1.0.0", TemplateVersion: "1.0.0"}},
	}
	if accepted.Request.ArtifactConfiguration == nil || !reflect.DeepEqual(*accepted.Request.ArtifactConfiguration, want) {
		t.Fatalf("accepted artifact configuration = %#v, want %#v", accepted.Request.ArtifactConfiguration, want)
	}
	request.ArtifactConfiguration = &want
	replayCtx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: request.CreatedByUserID, WorkspaceIDs: []string{request.WorkspaceID}})
	retriedID, err := manager.Create(replayCtx, request)
	if err != nil || retriedID != taskID {
		t.Fatalf("same selection retry = %q, %v; want %q", retriedID, err, taskID)
	}
	request.ArtifactConfiguration.Artifacts[0].ID = "another-skill"
	if _, err := manager.Create(replayCtx, request); !errors.Is(err, ErrTaskCreationConflict) {
		t.Fatalf("same key with different selection error = %v, want %v", err, ErrTaskCreationConflict)
	}
}

func TestCreationRequestSHA256PreservesLegacyHashWithoutArtifactConfiguration(t *testing.T) {
	request := CreateRequest{
		WorkspaceID: "workspace-a", ProjectID: "project-a", Title: "ship feature",
		FlowID: "feature-delivery", FlowVersion: "v1", Repository: "https://github.com/example/repo", BaseBranch: "main",
		FlowInputs:      map[string]string{"b": "2", "a": "1"},
		ModelRef:        llmgateway.ModelRef{GatewayID: "gateway-a", Model: "model-a"},
		CreatedByUserID: "user-a",
	}
	const legacyHash = "bbbfd605709b733cb47b8564547d3bfc50ea774d5133f56a3a7cf8927312526d"
	got, err := creationRequestSHA256(request)
	if err != nil || got != legacyHash {
		t.Fatalf("hash without artifact selection = %q, %v; want legacy %q", got, err, legacyHash)
	}
}
