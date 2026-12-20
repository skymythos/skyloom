package remotetask

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestToolchainPreflightRejectsBeforePlanning(t *testing.T) {
	for _, tc := range []struct {
		name        string
		failure     error
		invalidLock bool
	}{
		{"incompatible", toolchain.ErrNoMatch, false},
		{"unavailable", errors.New("catalog unavailable"), false},
		{"invalid lock", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, accepted := toolchainPreflightFixture()
			planned := false
			manager.planFlow = func(context.Context, CreateRequest, string) (flowplanner.Snapshot, error) {
				planned = true
				return flowplanner.Snapshot{}, errors.New("planner must not run")
			}
			manager.resolveToolchain = func(context.Context, CreateRequest, gitconnector.ResolvedCredential, string, string, RuntimeSelection) (toolchain.Lock, error) {
				if tc.invalidLock {
					return toolchain.Lock{}, nil
				}
				return toolchain.Lock{}, tc.failure
			}
			_, err := manager.createTaskPipeline(t.Context(), nil, accepted)
			if planned {
				t.Fatal("incompatible environment reached model planning")
			}
			if err == nil {
				t.Fatal("preflight failure ignored")
			}
			if tc.failure != nil && !errors.Is(err, tc.failure) {
				t.Fatalf("cause lost: %v", err)
			}
		})
	}
}

func TestToolchainPreflightRechecksAfterPlanning(t *testing.T) {
	manager, accepted := toolchainPreflightFixture()
	planned := false
	calls := 0
	manager.resolveGitRevision = func(context.Context, gitconnector.ResolvedCredential, string, string) (string, error) {
		if planned {
			return strings.Repeat("f", 40), nil
		}
		return testToolchainLock().RepositoryRevision, nil
	}
	manager.planFlow = func(_ context.Context, r CreateRequest, _ string) (flowplanner.Snapshot, error) {
		if calls != 1 {
			t.Fatalf("expected preflight before planning, calls=%d", calls)
		}
		planned = true
		return flowplanner.Snapshot{ExecutionCapabilities: r.ExecutionCapabilities.Clone()}, nil
	}
	manager.resolveToolchain = func(_ context.Context, r CreateRequest, _ gitconnector.ResolvedCredential, _ string, revision string, _ RuntimeSelection) (toolchain.Lock, error) {
		calls++
		if r.Git.BaseRevision != revision {
			t.Fatal("toolchain request lost resolved revision")
		}
		if planned {
			if revision != strings.Repeat("f", 40) {
				t.Fatal("final check reused stale branch revision")
			}
			return toolchain.Lock{}, toolchain.ErrNoMatch
		}
		return testToolchainLock(), nil
	}
	_, err := manager.createTaskPipeline(t.Context(), nil, accepted)
	if !errors.Is(err, toolchain.ErrNoMatch) || calls != 2 {
		t.Fatalf("stale preflight was trusted: calls=%d err=%v", calls, err)
	}
}

func TestToolchainRejectionsDoNotAutoRetry(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{toolchain.ErrNoMatch, "toolchain_incompatible"},
		{toolchain.ErrInvalid, "toolchain_invalid"},
		{toolchain.ErrForbidden, "toolchain_forbidden"},
	} {
		err := fmt.Errorf("preflight task environment: %w", tc.err)
		if !creationPolicyRejected(err) || creationFailureCode(err) != tc.code {
			t.Fatalf("wrong disposition for %v: code=%s", err, creationFailureCode(err))
		}
	}
	if creationPolicyRejected(errors.New("catalog unavailable")) {
		t.Fatal("transient service error must remain retryable")
	}
}

func toolchainPreflightFixture() (*Manager, persistedRecord) {
	manager := &Manager{
		now: time.Now, runnerImage: "runner:test", tokenKey: []byte("0123456789abcdef0123456789abcdef"),
		resolveGit: testGitResolver, resolveGitRevision: testGitRevisionResolver,
		resolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, Model: "coding", ProviderID: "openai", ModelID: "gpt-5", Protocol: runnerv1.ModelProtocolOpenAIResponses, ContextWindowTokens: 200000, MaxOutputTokens: 16000, BaseURL: "https://gateway.example/v1"}, nil
		},
	}
	req := CreateRequest{CreatedByUserID: "user", WorkspaceID: "workspace", Repository: "org/repo", BaseBranch: "main", FlowID: "test-flow", FlowVersion: "1.0.0", ExecutableFlow: testExecutableFlow()}
	return manager, persistedRecord{TaskID: "task-preflight", WorkspaceID: req.WorkspaceID, SandboxID: "sandbox-preflight", Request: req}
}

func TestToolchainPreflightPersistsFailureWithoutAutomaticRetry(t *testing.T) {
	manager, repository, _, request := creationPolicyFixture(t)
	fixture, _ := toolchainPreflightFixture()
	manager.runnerImage = fixture.runnerImage
	manager.resolveModel = fixture.resolveModel
	manager.resolveGit = fixture.resolveGit
	manager.resolveGitRevision = fixture.resolveGitRevision
	manager.creationLeaseTTL = time.Minute
	manager.planFlow = func(context.Context, CreateRequest, string) (flowplanner.Snapshot, error) {
		t.Fatal("planning must not run")
		return flowplanner.Snapshot{}, nil
	}
	manager.resolveToolchain = func(context.Context, CreateRequest, gitconnector.ResolvedCredential, string, string, RuntimeSelection) (toolchain.Lock, error) {
		return toolchain.Lock{}, fmt.Errorf("go minimum is unavailable: %w", toolchain.ErrNoMatch)
	}
	id, err := manager.Create(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "test", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	manager.processCreation(lease)
	record, err := repository.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if record.Creation.Status != CreationFailed || record.Creation.Failure == nil || record.Creation.Failure.Code != "toolchain_incompatible" || record.Creation.Failure.Retryable || record.Creation.RetryAt != nil {
		t.Fatalf("unexpected durable failure: %+v", record.Creation)
	}
	if record.FrozenLifecycleSpec != nil || record.Request.Git.BaseRevision != "" || record.ToolchainLock.SchemaVersion != "" {
		t.Fatal("preflight persisted frozen inputs")
	}
	// 管理员修正环境后仍可显式重试同一个 Task；这里只禁止无意义自动重试。
	if err = manager.RetryCreation(t.Context(), request.WorkspaceID, id); err != nil {
		t.Fatalf("manual retry disabled: %v", err)
	}
}
