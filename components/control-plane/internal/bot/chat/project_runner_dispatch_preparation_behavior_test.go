package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type preparationBehaviorRepository struct {
	registrationProjectRepository
	preparation api.ProjectDispatchPreparation
	completed   *api.ProjectDispatchPrepared
	rawClaim    json.RawMessage
}

func (r *preparationBehaviorRepository) CallProject(ctx context.Context, owner string, request api.Request) (json.RawMessage, error) {
	switch request.Operation {
	case api.DispatchClaim:
		if r.rawClaim != nil {
			return r.rawClaim, nil
		}
		return json.Marshal(r.preparation)
	case api.DispatchPrepared:
		var command api.ProjectDispatchCommand
		if err := json.Unmarshal(request.Value, &command); err != nil {
			return nil, err
		}
		r.completed = command.Prepared
		return json.RawMessage(`{}`), nil
	default:
		return r.registrationProjectRepository.CallProject(ctx, owner, request)
	}
}

func TestRunnerDispatchPreparationRejectsUntrustedClaims(t *testing.T) {
	f, ledger, q := newDispatchFixture(t)
	repository := &preparationBehaviorRepository{registrationProjectRepository: registrationProjectRepository{f.repo}}
	(*f.app.TurnsForTest().RepositoryPtrForTest()) = repository
	scope := workspaceagent.RunnerScope(f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
	authority, err := ledger.ClaimRunnerDispatchAuthority(t.Context(), scope)
	if err != nil || authority == nil {
		t.Fatalf("authority: %v", err)
	}
	input, _ := json.Marshal(q)
	record, err := f.app.PrepareRunnerDispatchRegistration(t.Context(), f.principal, *authority, f.turn.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	record.Fence = 5
	valid := api.ProjectDispatchPreparation{Record: record, Claim: api.ProjectDispatchClaim{AuthorityEpoch: authority.Epoch, OperationID: record.Operation.ID, Fence: record.Fence}, Kind: "thread"}
	assertUntrustedPreparationEnvelope(t, f, repository, valid)
	assertInvalidPreparationCases(t, f, repository, valid)
	assertPreparationPolicyChanges(t, f, repository, valid)
}

func assertUntrustedPreparationEnvelope(t *testing.T, f *threadToolFixture, repository *preparationBehaviorRepository, value api.ProjectDispatchPreparation) {
	t.Helper()
	repository.rawClaim = json.RawMessage(`{`)
	if err := f.app.ReconcileRunnerDispatchPreparation(t.Context(), value.Record.Authority); !errors.Is(err, workspaceagent.ErrForbidden) || repository.completed != nil {
		t.Fatalf("malformed claim accepted: %v", err)
	}
	repository.rawClaim = nil
	foreign := value
	foreign.Record.Authority.Epoch++
	repository.preparation = foreign
	if err := f.app.ReconcileRunnerDispatchPreparation(t.Context(), value.Record.Authority); !errors.Is(err, workspaceagent.ErrForbidden) || repository.completed != nil {
		t.Fatalf("foreign authority accepted: %v", err)
	}
}

func assertPreparationPolicyChanges(t *testing.T, f *threadToolFixture, repository *preparationBehaviorRepository, value api.ProjectDispatchPreparation) {
	t.Helper()
	repository.preparation = value
	f.repo.project.Archived = true
	err := f.app.ReconcileRunnerDispatchPreparation(t.Context(), value.Record.Authority)
	if !errors.Is(err, workspaceagent.ErrConflict) || repository.completed == nil || repository.completed.Disposition != "blocked" {
		t.Fatalf("archived project admitted: %v %+v", err, repository.completed)
	}
	f.repo.project.Archived = false
	_, err = f.repo.UpdateConversationActionMode(t.Context(), f.principal.SubjectID, f.turn.WorkspaceID, f.turn.ConversationID, workspaceagent.ActionModeConfirmEach, 1)
	if err != nil {
		t.Fatal(err)
	}
	repository.completed = nil
	err = f.app.ReconcileRunnerDispatchPreparation(t.Context(), value.Record.Authority)
	if err != nil || repository.completed == nil || repository.completed.Disposition != "awaiting_approval" {
		t.Fatalf("tightened action mode admitted: %v %+v", err, repository.completed)
	}
	revoked := f.principal
	revoked.WorkspaceIDs = nil
	(*f.app.DispatchPrincipalsPtrForTest()) = dispatchPrincipals{revoked}
	repository.completed = nil
	err = f.app.ReconcileRunnerDispatchPreparation(t.Context(), value.Record.Authority)
	if !errors.Is(err, workspaceagent.ErrForbidden) || repository.completed != nil {
		t.Fatalf("revoked principal admitted: %v %+v", err, repository.completed)
	}
}

func assertInvalidPreparationCases(t *testing.T, f *threadToolFixture, repository *preparationBehaviorRepository, valid api.ProjectDispatchPreparation) {
	t.Helper()
	cases := map[string]func(*api.ProjectDispatchPreparation){
		"epoch":          func(v *api.ProjectDispatchPreparation) { v.Claim.AuthorityEpoch++ },
		"fence":          func(v *api.ProjectDispatchPreparation) { v.Claim.Fence++ },
		"operation":      func(v *api.ProjectDispatchPreparation) { v.Claim.OperationID = "foreign" },
		"source":         func(v *api.ProjectDispatchPreparation) { v.Record.SourceTurn = "foreign" },
		"source message": func(v *api.ProjectDispatchPreparation) { v.Record.SourceMessageID = "foreign" },
		"target":         func(v *api.ProjectDispatchPreparation) { v.Record.Target = json.RawMessage(`{"OwnerID":"foreign"}`) },
		"input":          func(v *api.ProjectDispatchPreparation) { v.Record.Input.Objective = "changed" },
		"submit key":     func(v *api.ProjectDispatchPreparation) { v.Record.SubmitKey = "foreign" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			raw, _ := json.Marshal(valid)
			var value api.ProjectDispatchPreparation
			if err := json.Unmarshal(raw, &value); err != nil {
				t.Fatal(err)
			}
			mutate(&value)
			repository.preparation, repository.completed = value, nil
			err := f.app.ReconcileRunnerDispatchPreparation(t.Context(), valid.Record.Authority)
			if !errors.Is(err, workspaceagent.ErrForbidden) {
				t.Fatalf("tampered preparation: %v", err)
			}
			if repository.completed == nil || repository.completed.Disposition != "blocked" || repository.completed.Claim != value.Claim {
				t.Fatalf("claim not fenced: %+v", repository.completed)
			}
		})
	}
}

func TestRunnerDispatchPreparationAllowsExistingActiveThreadReuse(t *testing.T) {
	f, ledger, q := newDispatchFixture(t)
	repository := &preparationBehaviorRepository{registrationProjectRepository: registrationProjectRepository{f.repo}}
	(*f.app.TurnsForTest().RepositoryPtrForTest()) = repository
	scope := workspaceagent.RunnerScope(f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
	authority, err := ledger.ClaimRunnerDispatchAuthority(t.Context(), scope)
	if err != nil || authority == nil {
		t.Fatalf("authority: %v", err)
	}
	q.OperationRevision = 2
	q.Objective = "补充全面只读审查"
	input, _ := json.Marshal(q)
	record, err := f.app.PrepareRunnerDispatchRegistration(t.Context(), f.principal, *authority, f.turn.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	record.Fence = 5
	claim := api.ProjectDispatchClaim{AuthorityEpoch: authority.Epoch, OperationID: record.Operation.ID, Fence: record.Fence}
	f.repo.requests = nil
	disposition, err := f.app.PrepareRunnerDispatchClaim(t.Context(), f.principal, api.ProjectDispatchPreparation{Record: record, Claim: claim, Kind: "thread"})
	if err != nil || disposition != "allow" {
		t.Fatalf("existing active thread reuse failed: disposition=%q err=%v", disposition, err)
	}
	for _, req := range f.repo.requests {
		if req.Operation == "project.thread.create" {
			t.Fatalf("existing active thread unexpectedly called project.thread.create: %+v", req)
		}
	}
	f.repo.thread.Archived = true
	if _, err = f.app.PrepareRunnerDispatchClaim(t.Context(), f.principal, api.ProjectDispatchPreparation{Record: record, Claim: claim, Kind: "thread"}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("archived existing thread allowed: %v", err)
	}
	f.repo.thread.Archived, f.repo.thread.ParentConversationID = false, "other"
	if _, err = f.app.PrepareRunnerDispatchClaim(t.Context(), f.principal, api.ProjectDispatchPreparation{Record: record, Claim: claim, Kind: "thread"}); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("foreign parent existing thread allowed: %v", err)
	}
}
