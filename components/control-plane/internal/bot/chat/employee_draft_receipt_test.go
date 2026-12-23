package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestEmployeeDraftActionFormRecordsApplicationWithoutClaimingAnAsset(t *testing.T) {
	service, proposal, principal := employeeProposalFixture(t)
	verifier, err := workspaceagent.NewEmployeeReceiptVerifier(employeeReaderFunc(func(context.Context, identity.Principal, string) (assetlibrary.Asset, error) {
		t.Fatal("applying a draft must not read or create a persisted asset")
		return assetlibrary.Asset{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err = service.SetActionReceiptVerifier(workspaceagent.ActionReceiptVerifiersByKind{workspaceagent.ActionEmployeeCreate: verifier}); err != nil {
		t.Fatal(err)
	}
	request := workspaceagent.CompleteActionFormRequest{WorkspaceID: proposal.WorkspaceID, ProposalID: proposal.ID, ExpectedRevision: proposal.Revision, IdempotencyKey: "draft-receipt", Result: workspaceagent.ActionResult{ResourceKind: workspaceagent.EmployeeDraftResourceKind, ResourceID: proposal.ID, Link: "https://attacker.example"}}
	wrong := request
	wrong.Result.ResourceID = "another-proposal"
	if _, err = service.CompleteActionForm(t.Context(), principal, wrong); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("unrelated draft receipt error = %v", err)
	}
	for _, actor := range []identity.Principal{{SubjectID: "another-user", WorkspaceIDs: principal.WorkspaceIDs}, {SubjectID: principal.SubjectID}} {
		if _, err = service.CompleteActionForm(t.Context(), actor, request); err == nil {
			t.Fatal("another user or workspace cannot apply this draft")
		}
	}
	applied, err := service.CompleteActionForm(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	if applied.Status != workspaceagent.ProposalApplied || applied.Result == nil || applied.Result.ResourceKind != workspaceagent.EmployeeDraftResourceKind || applied.Result.ResourceID != proposal.ID || applied.Result.Link != "" {
		t.Fatalf("draft application = %#v", applied)
	}
	repeated, err := service.CompleteActionForm(t.Context(), principal, request)
	if err != nil || repeated.Revision != applied.Revision {
		t.Fatalf("repeated application = %#v, error = %v", repeated, err)
	}
	request.Result.ResourceKind = workspaceagent.EmployeeResourceKind
	if _, err = service.CompleteActionForm(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("draft application cannot become a created asset, error = %v", err)
	}
}

func TestEmployeeDraftVerifierRejectsForeignProposalOwner(t *testing.T) {
	_, proposal, principal := employeeProposalFixture(t)
	verifier, err := workspaceagent.NewEmployeeReceiptVerifier(employeeReaderFunc(func(context.Context, identity.Principal, string) (assetlibrary.Asset, error) {
		t.Fatal("draft verification must not access assets")
		return assetlibrary.Asset{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	principal.SubjectID = "another-user"
	if _, err = verifier.VerifyActionReceipt(t.Context(), principal, proposal, workspaceagent.ActionResult{ResourceKind: workspaceagent.EmployeeDraftResourceKind, ResourceID: proposal.ID}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("foreign application error = %v", err)
	}
}
