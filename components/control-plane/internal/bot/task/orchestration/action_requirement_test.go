package remotetask

import (
	"errors"
	"strings"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/requirement"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestCreatePreservesDirectRequirementAndRetryIntent(t *testing.T) {
	manager, repository, _, request := creationPolicyFixture(t)
	request.IdempotencyKey = "proposal:p1"
	request.FlowID, request.FlowVersion = "backend-tdd", "2.0.0"
	request.RequirementText = "  # Approved requirement\n\nKeep the content.  "
	id, err := manager.Create(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	record := repository.records[id]
	if record.Request.RequirementText != request.RequirementText || len(record.Request.Documents) != 1 || record.Request.Documents[0].Content != request.RequirementText || record.Request.Documents[0].Role != "primary" {
		t.Fatalf("request was not preserved: %+v", record.Request)
	}
	replayCtx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: request.CreatedByUserID, WorkspaceIDs: []string{request.WorkspaceID}})
	replay, err := manager.Create(replayCtx, request)
	if err != nil || replay != id {
		t.Fatalf("retry: %q %v", replay, err)
	}
	request.RequirementText = "# Different requirement"
	if _, err := manager.Create(replayCtx, request); !errors.Is(err, ErrTaskCreationConflict) {
		t.Fatalf("changed requirement did not conflict: %v", err)
	}
	store, err := requirement.NewFilesystemStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager.resolveRequirements = NewRequirementSnapshotResolver(store, nil)
	frozen := record.Request
	if err = manager.resolveRequirementSnapshot(t.Context(), &frozen, id); err != nil {
		t.Fatal(err)
	}
	materialized, err := store.Load(t.Context(), frozen.RequirementSnapshot.Ref)
	if err != nil || len(materialized.Documents) != 1 {
		t.Fatalf("load requirement: %+v %v", materialized, err)
	}
	if got := string(materialized.Files[materialized.Documents[0].Path]); got != "# Approved requirement\n\nKeep the content." {
		t.Fatalf("frozen body = %q", got)
	}
}

func TestCreateDirectRequirementDoesNotOverrideOtherSources(t *testing.T) {
	manager, repository, _, request := creationPolicyFixture(t)
	request.IdempotencyKey = "with-source"
	request.RequirementText = "extra context"
	request.Documents = []taskcontract.TaskDocument{{Kind: "prd", Role: "primary", Title: "original", Source: "inline", Version: "v1", Content: "original body"}}
	id, err := manager.Create(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	docs := repository.records[id].Request.Documents
	if len(docs) != 2 || docs[0] != request.Documents[0] || docs[1].Role != "supplemental" || docs[1].Content != request.RequirementText {
		t.Fatalf("sources = %+v", docs)
	}
	request.Documents[0].Content = "mutated"
	if docs[0].Content != "original body" {
		t.Fatal("caller mutation changed accepted request")
	}
}

func TestCreateRejectsInvalidDirectRequirement(t *testing.T) {
	for _, text := range []string{" \n ", strings.Repeat("x", (256<<10)+1)} {
		manager, repository, _, request := creationPolicyFixture(t)
		request.RequirementText = text
		if _, err := manager.Create(t.Context(), request); !errors.Is(err, executioncore.ErrInvalidIntent) || len(repository.records) != 0 {
			t.Fatalf("invalid requirement accepted: %v", err)
		}
	}
}

func TestCreatePersistsTrustedProposalSource(t *testing.T) {
	manager, repository, _, request := creationPolicyFixture(t)
	request.IdempotencyKey = "proposal:p1"
	request.CreationSource = &taskcontract.TaskCreationSource{Kind: "chat_proposal", ProposalID: "p1", ConversationID: "c1", WorkspaceID: request.WorkspaceID, UserID: request.CreatedByUserID}
	id, err := manager.Create(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	source := repository.records[id].Request.CreationSource
	if source == nil || *source != *request.CreationSource || repository.records[id].Request.ProjectID != "" {
		t.Fatalf("source = %+v", source)
	}
	request.CreationSource.ConversationID = "mutated"
	if source.ConversationID != "c1" {
		t.Fatal("caller mutated accepted source")
	}
	request.IdempotencyKey = "proposal:p2"
	request.CreationSource.WorkspaceID = "another-workspace"
	if _, err = manager.Create(t.Context(), request); !errors.Is(err, executioncore.ErrInvalidIntent) || len(repository.records) != 1 {
		t.Fatalf("invalid source accepted: %v", err)
	}
}

func TestProposalSourceDoesNotChangeLegacyCreationDigest(t *testing.T) {
	request := CreateRequest{WorkspaceID: "workspace-a", CreatedByUserID: "user-a", Title: "task"}
	old, err := creationRequestSHA256(request)
	if err != nil {
		t.Fatal(err)
	}
	request.CreationSource = &taskcontract.TaskCreationSource{Kind: "chat_proposal", ProposalID: "p1", ConversationID: "c1", WorkspaceID: "workspace-a", UserID: "user-a"}
	got, err := creationRequestSHA256(request)
	if err != nil || got != old {
		t.Fatalf("legacy digest changed: %q %q %v", old, got, err)
	}
}

func TestTaskProposalRequirementUsesOnlyApprovedInlineSources(t *testing.T) {
	record := persistedRecord{TaskID: "task", WorkspaceID: "workspace", RuntimeGeneration: 2, ActiveExecutionGeneration: 3, Request: CreateRequest{WorkspaceID: "workspace", CreatedByUserID: "owner", CreationSource: &taskcontract.TaskCreationSource{Kind: "chat_proposal", ProposalID: "proposal", ConversationID: "conversation", WorkspaceID: "workspace", UserID: "owner"}, Documents: []TaskDocument{
		{Source: "inline", Content: "approved goal"}, {Source: "Direct input", Content: "approved direct"},
		{Source: "Lark", URI: "https://example.test/doc", Content: "untrusted external body"},
	}}}
	body, err := taskProposalRequirement(record)
	if err != nil || !strings.Contains(body, "approved goal") || !strings.Contains(body, "approved direct") || strings.Contains(body, "untrusted external body") {
		t.Fatalf("unexpected task input %q: %v", body, err)
	}
	record.Request.CreationSource.WorkspaceID = "other"
	if _, err := taskProposalRequirement(record); err == nil {
		t.Fatal("foreign workspace accepted")
	}
}
