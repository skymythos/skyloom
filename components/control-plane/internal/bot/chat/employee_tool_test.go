package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type employeeReaderFunc func(context.Context, identity.Principal, string) (assetlibrary.Asset, error)

func (fn employeeReaderFunc) Get(ctx context.Context, principal identity.Principal, id string) (assetlibrary.Asset, error) {
	return fn(ctx, principal, id)
}

func employeeProposalFixture(t *testing.T) (*workspaceagent.ProposalService, workspaceagent.ActionProposal, identity.Principal) {
	t.Helper()
	service, err := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	if err != nil {
		t.Fatal(err)
	}
	tool, err := workspaceagent.NewAuthorizedProposalTool(service, "conversation-1", "turn-1", "workspace-a", "user-a")
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := tool.ProposeEmployee(t.Context(), workspaceagent.ProposalEmployeeInput{Summary: "创建调研专员", Name: "调研专员", Description: "做带来源的调研", Instructions: "先拆问题，再逐项收集证据。"})
	if err != nil {
		t.Fatal(err)
	}
	return service, proposal, identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
}

func TestEmployeeProposalOnlyPreparesFormAndPinsAssetName(t *testing.T) {
	service, proposal, principal := employeeProposalFixture(t)
	var payload map[string]string
	if err := json.Unmarshal(proposal.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if proposal.Kind != workspaceagent.ActionEmployeeCreate || proposal.Status != workspaceagent.ProposalPending || !strings.HasPrefix(payload["assetName"], "agent-") || payload["displayName"] != "调研专员" || payload["workspaceId"] != "workspace-a" {
		t.Fatalf("proposal = %#v payload = %#v", proposal, payload)
	}
	if _, err := service.Decide(t.Context(), principal, workspaceagent.DecideProposalRequest{WorkspaceID: "workspace-a", ProposalID: proposal.ID, Decision: workspaceagent.ProposalApprove, ExpectedRevision: 1, IdempotencyKey: "k"}); err == nil {
		t.Fatal("employee proposal must not be approvable without the user submitting the form")
	}
}

func TestEmployeeProposalRejectsInvalidInput(t *testing.T) {
	service, _, _ := employeeProposalFixture(t)
	tool, err := workspaceagent.NewAuthorizedProposalTool(service, "conversation-1", "turn-1", "workspace-a", "user-a")
	if err != nil {
		t.Fatal(err)
	}
	for name, input := range map[string]workspaceagent.ProposalEmployeeInput{
		"blank name":       {Summary: "s", Name: " "},
		"blank summary":    {Summary: " ", Name: "n"},
		"long name":        {Summary: "s", Name: strings.Repeat("名", workspaceagent.EmployeeNameMaxRunes+1)},
		"long description": {Summary: "s", Name: "n", Description: strings.Repeat("a", workspaceagent.EmployeeDescriptionMaxRunes+1)},
	} {
		if _, err := tool.ProposeEmployee(t.Context(), input); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("%s error = %v, want ErrInvalid", name, err)
		}
	}
}

func TestEmployeeActionFormRecordsOnlyReceiptForTheProposedDraft(t *testing.T) {
	service, proposal, principal := employeeProposalFixture(t)
	var payload struct {
		AssetName string `json:"assetName"`
	}
	if err := json.Unmarshal(proposal.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	verifier, err := workspaceagent.NewEmployeeReceiptVerifier(employeeReaderFunc(func(_ context.Context, _ identity.Principal, id string) (assetlibrary.Asset, error) {
		switch id {
		case "asset-ok":
			return assetlibrary.Asset{ID: id, Kind: assetlibrary.KindAgent, Name: payload.AssetName, AuthorUserID: "user-a"}, nil
		case "asset-other-name":
			return assetlibrary.Asset{ID: id, Kind: assetlibrary.KindAgent, Name: "agent-someone-else", AuthorUserID: "user-a"}, nil
		case "asset-other-kind":
			return assetlibrary.Asset{ID: id, Kind: assetlibrary.KindSkill, Name: payload.AssetName, AuthorUserID: "user-a"}, nil
		}
		return assetlibrary.Asset{}, assetlibrary.ErrNotFound
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err = service.SetActionReceiptVerifier(workspaceagent.ActionReceiptVerifiersByKind{workspaceagent.ActionEmployeeCreate: verifier}); err != nil {
		t.Fatal(err)
	}
	complete := func(resourceKind, resourceID string) (workspaceagent.ActionProposal, error) {
		return service.CompleteActionForm(t.Context(), principal, workspaceagent.CompleteActionFormRequest{WorkspaceID: "workspace-a", ProposalID: proposal.ID, ExpectedRevision: 1, IdempotencyKey: "receipt", Result: workspaceagent.ActionResult{ResourceKind: resourceKind, ResourceID: resourceID, Link: "https://attacker.example"}})
	}
	for name, args := range map[string][2]string{
		"development environment receipt": {"development_environment", "asset-ok"},
		"missing asset":                   {workspaceagent.EmployeeResourceKind, "missing"},
		"draft of another proposal":       {workspaceagent.EmployeeResourceKind, "asset-other-name"},
		"not an agent":                    {workspaceagent.EmployeeResourceKind, "asset-other-kind"},
	} {
		if _, err := complete(args[0], args[1]); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
	done, err := complete(workspaceagent.EmployeeResourceKind, "asset-ok")
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != workspaceagent.ProposalApplied || done.Result == nil || done.Result.Link != "/w/workspace-a/my-ai/agents/asset-ok" {
		t.Fatalf("applied proposal = %#v", done)
	}
}
