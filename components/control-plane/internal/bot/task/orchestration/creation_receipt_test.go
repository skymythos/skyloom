package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
)

func TestCreationReceiptMemoryAndPostgres(t *testing.T) {
	for _, backend := range []string{"memory", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			m, memory, policies, q := creationPolicyFixture(t)
			if backend == "postgres" {
				repo, _, ws := newPostgresCreationFixture(t, "receipt")
				m.repository, m.creationRepository, q.WorkspaceID = repo, repo, ws
			} else {
				m.repository, m.creationRepository = memory, memory
			}
			q.IdempotencyKey = "proposal:receipt"
			q.RequirementText = "approved intent"
			q.CreationSource = &taskcontract.TaskCreationSource{Kind: "chat_proposal", ProposalID: "p1", ConversationID: "c1", WorkspaceID: q.WorkspaceID, UserID: q.CreatedByUserID}
			ctx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: q.CreatedByUserID, WorkspaceIDs: []string{q.WorkspaceID}})
			id, err := m.Create(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = m.Create(t.Context(), q); !errors.Is(err, taskpolicy.ErrForbidden) {
				t.Fatalf("receipt without current principal: %v", err)
			}
			policies.enabled = false
			m.authorizeCreation = func(context.Context, CreateRequest) (context.Context, error) { return nil, taskpolicy.ErrForbidden }
			retry, err := m.Create(ctx, q)
			if err != nil || retry != id {
				t.Fatalf("committed receipt lost: %q %v", retry, err)
			}
			changed := q
			changed.RequirementText = "different"
			if _, err = m.Create(ctx, changed); !errors.Is(err, ErrTaskCreationConflict) {
				t.Fatalf("changed intent: %v", err)
			}
			changed = q
			source := *q.CreationSource
			source.ProposalID = "other"
			changed.CreationSource = &source
			if _, err = m.Create(ctx, changed); !errors.Is(err, ErrTaskCreationConflict) {
				t.Fatalf("changed source: %v", err)
			}
			denied := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: q.CreatedByUserID, WorkspaceIDs: []string{"other"}})
			if _, err = m.Create(denied, q); !errors.Is(err, taskpolicy.ErrForbidden) {
				t.Fatalf("revoked access: %v", err)
			}
		})
	}
}

type failingRunIndex struct{ observabilityrun.Repository }

func (failingRunIndex) GetByTask(context.Context, string) (observabilityrun.Run, error) {
	return observabilityrun.Run{}, errors.New("index unavailable")
}

func TestCreationReceiptSurvivesObservabilityFailure(t *testing.T) {
	m, repository, _, q := creationPolicyFixture(t)
	m.observabilityRuns = observabilityrun.NewService(failingRunIndex{}, time.Now)
	q.IdempotencyKey = "index-failure"
	ctx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: q.CreatedByUserID, WorkspaceIDs: []string{q.WorkspaceID}})
	id, err := m.Create(ctx, q)
	if err != nil || id == "" {
		t.Fatalf("accepted ID hidden: %q %v", id, err)
	}
	if _, err = repository.Get(t.Context(), id); err != nil {
		t.Fatalf("accepted task missing: %v", err)
	}
	retry, err := m.Create(ctx, q)
	if err != nil || retry != id {
		t.Fatalf("retry receipt: %q %v", retry, err)
	}
}

func TestCreationContractPreservesLegacyZeroExecutionTarget(t *testing.T) {
	raw, err := json.Marshal(taskcontract.CreateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]json.RawMessage
	if err = json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	if _, ok := value["executionTarget"]; !ok {
		t.Fatalf("legacy zero target omitted: %s", raw)
	}
}

func TestLegacyProposalReceiptRequiresTrustedStableBinding(t *testing.T) {
	for _, backend := range []string{"memory", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			m, _, policies, q := creationPolicyFixture(t)
			if backend == "postgres" {
				repo, _, ws := newPostgresCreationFixture(t, "legacy-receipt")
				m.repository, m.creationRepository, q.WorkspaceID = repo, repo, ws
			}
			q.IdempotencyKey = "workspace-agent-proposal:p1"
			q.Documents = []taskcontract.TaskDocument{{Kind: "markdown", Role: "primary", Title: "plan", Source: "inline", Version: "1", Content: "approved"}}
			ctx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: q.CreatedByUserID, WorkspaceIDs: []string{q.WorkspaceID}})
			if _, err := m.Create(ctx, q); !errors.Is(err, taskpolicy.ErrForbidden) {
				t.Fatalf("public reserved key accepted: %v", err)
			}
			legacy := CreateRequest{WorkspaceID: q.WorkspaceID, CreatedByUserID: q.CreatedByUserID, Repository: q.Repository, BaseBranch: q.BaseBranch, ModelRef: llmgateway.ModelRef{GatewayID: q.ModelRef.GatewayID, Model: q.ModelRef.Model}, Documents: q.Documents}
			digest, err := creationRequestSHA256(legacy)
			if err != nil {
				t.Fatal(err)
			}
			id := "legacy-" + q.WorkspaceID
			_, err = m.creationRepository.AcceptCreation(t.Context(), creationAcceptRequest{Record: persistedRecord{TaskID: id, WorkspaceID: q.WorkspaceID, SandboxID: "sandbox-" + id, Request: legacy}, RunID: "run-" + id, IdempotencyKey: q.IdempotencyKey, RequestSHA256: digest, InitialStep: string(CreationAccepted)})
			if err != nil {
				t.Fatal(err)
			}
			policies.enabled = false
			q.CreationSource = &taskcontract.TaskCreationSource{Kind: "chat_proposal", ProposalID: "p1", ConversationID: "c1", WorkspaceID: q.WorkspaceID, UserID: q.CreatedByUserID}
			got, err := m.Create(ctx, q)
			if err != nil || got != id {
				t.Fatalf("legacy receipt: %q %v", got, err)
			}
			q.CreationSource.ProposalID = "other"
			if _, err = m.Create(ctx, q); !errors.Is(err, ErrTaskCreationConflict) {
				t.Fatalf("different proposal accepted: %v", err)
			}
		})
	}
}

func TestProposalTaskRebuildRejectsAnotherCreator(t *testing.T) {
	source := &taskcontract.TaskCreationSource{Kind: "chat_proposal", ProposalID: "p1", ConversationID: "c1", WorkspaceID: "workspace", UserID: "owner"}
	record := persistedRecord{TaskID: "task", WorkspaceID: "workspace", Request: CreateRequest{CreatedByUserID: "owner", CreationSource: source}}
	m := &Manager{records: map[string]persistedRecord{"task": record}}
	if _, err := m.Rebuild(t.Context(), "workspace", "task", "other"); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatalf("cross-user rebuild: %v", err)
	}
}
