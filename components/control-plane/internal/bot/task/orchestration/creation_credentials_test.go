package remotetask

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func availableCreationModel(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
	return llmgateway.ResolvedModel{Secret: "model-fixture-secret"}, nil
}

func credentialRegistryFixture(t *testing.T) *llmgateway.Registry {
	t.Helper()
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: bytes.Repeat([]byte("k"), 32)})
	if err != nil {
		t.Fatal(err)
	}
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin})
	gateway := llmgateway.Gateway{ID: "platform", Name: "LLM Gateway", BaseURL: "https://gateway.example/v1", Models: map[string]llmgateway.Model{
		"deepseek-v4-flash": {SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, ProviderID: "openai", ModelID: "deepseek-v4-flash"},
	}}
	if _, err = registry.Save(admin, llmgateway.SaveRequest{Gateway: gateway}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: gateway.ID, APIKey: "platform-fixture-secret"}); err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestCreateChecksPersonalModelCredentialBeforeAcceptance(t *testing.T) {
	manager, repository, _, request := creationPolicyFixture(t)
	registry := credentialRegistryFixture(t)
	manager.resolveModel, manager.resolveGit = registry.ResolveForUser, testGitResolver
	request.ModelRef = taskcontract.ModelRef{GatewayID: "platform", Model: "deepseek-v4-flash"}
	request.IdempotencyKey = "credential-preflight"
	taskID, err := manager.Create(t.Context(), request)
	if err == nil || taskID != "" || len(repository.records) != 0 || len(repository.jobs) != 0 {
		t.Fatalf("missing personal credential was accepted: task=%q error=%v records=%d jobs=%d", taskID, err, len(repository.records), len(repository.jobs))
	}
	assertCredentialRequirements(t, err, "llm")
	member := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: request.CreatedByUserID})
	if _, err = registry.SetCurrent(member, llmgateway.SetCredentialRequest{GatewayID: "platform", APIKey: "personal-fixture-secret"}); err != nil {
		t.Fatal(err)
	}
	taskID, err = manager.Create(t.Context(), request)
	if err != nil || taskID == "" || len(repository.records) != 1 || len(repository.jobs) != 1 {
		t.Fatalf("configured credential was rejected: task=%q error=%v", taskID, err)
	}
	for _, record := range repository.records {
		payload, marshalErr := json.Marshal(record)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		if strings.Contains(string(payload), "fixture-secret") {
			t.Fatal("preflight persisted a plaintext credential")
		}
	}
}

func TestCreateChecksPersonalGitCredentialBeforeAcceptance(t *testing.T) {
	manager, repository, _, request := creationPolicyFixture(t)
	manager.resolveModel = availableCreationModel
	manager.resolveGit = func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
		return gitconnector.ResolvedCredential{}, gitconnector.ErrSecretUnavailable
	}
	taskID, err := manager.Create(t.Context(), request)
	if err == nil || taskID != "" || len(repository.records) != 0 || len(repository.jobs) != 0 {
		t.Fatalf("missing Git credential was accepted: task=%q error=%v", taskID, err)
	}
	assertCredentialRequirements(t, err, "git")
}

func assertCredentialRequirements(t *testing.T, err error, kinds ...string) {
	t.Helper()
	var required *taskcontract.TaskCredentialsRequiredError
	if !errors.As(err, &required) || !errors.Is(err, taskcontract.ErrTaskCredentialsRequired) {
		t.Fatalf("missing configuration error = %v", err)
	}
	if len(required.Missing) != len(kinds) || required.ConfigurationLink != "/w/workspace-a/connectors" {
		t.Fatalf("configuration guidance = %#v", required)
	}
	for index, kind := range kinds {
		if required.Missing[index].Kind != kind || required.Missing[index].Message == "" {
			t.Fatalf("missing configuration = %#v", required.Missing)
		}
	}
}

func TestCreateReportsAllMissingCredentialsBeforeAcceptance(t *testing.T) {
	manager, repository, _, request := creationPolicyFixture(t)
	manager.resolveModel = func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
		return llmgateway.ResolvedModel{}, llmgateway.ErrSecretUnavailable
	}
	manager.resolveGit = func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
		return gitconnector.ResolvedCredential{}, gitconnector.ErrNotFound
	}
	_, err := manager.Create(t.Context(), request)
	assertCredentialRequirements(t, err, "llm", "git")
	if len(repository.records) != 0 || len(repository.jobs) != 0 || len(manager.records) != 0 {
		t.Fatal("credential check created a task")
	}
}

func TestCredentialPreflightPreservesDependencyAndSelectionFailures(t *testing.T) {
	repositoryFailure := errors.New("credential storage unavailable")
	for _, test := range []struct {
		name     string
		modelErr error
		gitErr   error
	}{
		{"model storage unavailable", repositoryFailure, nil},
		{"model not found", llmgateway.ErrNotFound, nil},
		{"Git storage unavailable", nil, repositoryFailure},
		{"Git authorization denied", nil, gitconnector.ErrForbidden},
		{"Git account selection ambiguous", nil, gitconnector.ErrConnectionAmbiguous},
		{"Git revision conflict", nil, gitconnector.ErrRevisionConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager, repository, _, request := creationPolicyFixture(t)
			manager.resolveModel = func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
				return llmgateway.ResolvedModel{}, test.modelErr
			}
			manager.resolveGit = func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
				return gitconnector.ResolvedCredential{}, test.gitErr
			}
			_, err := manager.Create(t.Context(), request)
			cause := test.modelErr
			if cause == nil {
				cause = test.gitErr
			}
			if !errors.Is(err, cause) || errors.Is(err, taskcontract.ErrTaskCredentialsRequired) || len(repository.records) != 0 {
				t.Fatalf("dependency failure = %v", err)
			}
		})
	}
}

func TestCredentialPreflightUsesTaskOwnerAndRequestedGitAccount(t *testing.T) {
	manager, repository, _, request := creationPolicyFixture(t)
	request.Repository = "owner/repo"
	modelChecked, gitChecked := false, false
	manager.resolveModel = func(ctx context.Context, owner string, _ llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
		principal, ok := iam.PrincipalFromContext(ctx)
		modelChecked = ok && principal.SubjectID == request.CreatedByUserID && owner == principal.SubjectID
		return llmgateway.ResolvedModel{}, nil
	}
	manager.resolveGit = func(ctx context.Context, owner, repositoryURL string, selected *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
		principal, ok := iam.PrincipalFromContext(ctx)
		gitChecked = ok && owner == principal.SubjectID && repositoryURL == "https://github.com/owner/repo.git" && selected != nil && selected.ConnectorID == "account-a" && selected.ConnectorRevision == 0
		return gitconnector.ResolvedCredential{Anonymous: true}, nil
	}
	input := CreateRequest{CreatedByUserID: request.CreatedByUserID, WorkspaceID: request.WorkspaceID, Repository: request.Repository, BaseBranch: request.BaseBranch, ModelRef: llmgateway.ModelRef{GatewayID: "gateway", Model: "model"}, Git: GitSelection{ConnectorID: "account-a", ConnectorRevision: 999}}
	if _, err := manager.createTask(t.Context(), input); err != nil || !modelChecked || !gitChecked || len(repository.records) != 1 {
		t.Fatalf("authorized preflight error=%v model=%v Git=%v", err, modelChecked, gitChecked)
	}
}

func TestCredentialRevokedAfterAcceptanceDoesNotRetry(t *testing.T) {
	manager, repository, _, request := creationPolicyFixture(t)
	taskID, err := manager.Create(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	manager.resolveModel = func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
		return llmgateway.ResolvedModel{}, llmgateway.ErrSecretUnavailable
	}
	lease, err := repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "test", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	manager.processCreation(lease)
	record, err := repository.Get(t.Context(), taskID)
	if err != nil || record.Creation.Status != CreationFailed || record.Creation.Failure == nil || record.Creation.Failure.Retryable || record.Creation.Attempts != 1 {
		t.Fatalf("revoked credential creation=%#v error=%v", record.Creation, err)
	}
}
