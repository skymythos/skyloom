package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	employee "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type resourceEmployeeFixture struct{}

func (resourceEmployeeFixture) Get(_ context.Context, _ identity.Principal, id string, _ employee.ExecutionScope) (employee.View, error) {
	return employee.View{Instance: employee.Instance{EmployeeID: id, Kind: employee.Professional, OwnerUserID: "user", AuthoringWorkspaceID: "ws"}}, nil
}

type resourceSkillFixture struct{ scope string }

func (f resourceSkillFixture) Get(_ context.Context, _ identity.Principal, request skillworkspace.GetRequest) (skillworkspace.Draft, error) {
	scope := f.scope
	if scope == "" {
		scope = "workspace_private"
	}
	return skillworkspace.Draft{ID: request.CapabilityID, OwnerUserID: "user", WorkspaceID: "ws", Scope: capabilityregistry.Scope(scope)}, nil
}

type resourceFlowFixture struct{ scope string }

func (f resourceFlowFixture) Get(_ context.Context, ws, name string) (flowregistry.Definition, error) {
	scope := f.scope
	if scope == "" {
		scope = "workspace_private"
	}
	return flowregistry.Definition{WorkspaceID: ws, Name: name, CreatedBy: "user", Scope: flowregistry.Scope(scope)}, nil
}

type resourceNodeFixture struct{ scope string }

func (f resourceNodeFixture) List(_ context.Context, ws string) ([]stageregistry.Definition, error) {
	scope := f.scope
	if scope == "" {
		scope = "workspace_private"
	}
	return []stageregistry.Definition{{WorkspaceID: ws, Name: "node", CreatedBy: "user", Scope: stageregistry.Scope(scope)}}, nil
}

type resourceManagedAgentFixture struct {
	owner     string
	workspace string
}

func (f resourceManagedAgentFixture) GetManagedAgentOwner(_ context.Context, _ identity.Principal, ws, id string) (string, string, string, error) {
	owner := f.owner
	if owner == "" {
		owner = "user"
	}
	targetWs := f.workspace
	if targetWs == "" {
		targetWs = ws
	}
	return id, targetWs, owner, nil
}

func TestResourceReceiptChecksRealReadersAndCanonicalizes(t *testing.T) {
	p := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"ws"}}
	v := &workspaceagent.ResourceReceiptVerifier{Employees: resourceEmployeeFixture{}, ManagedAgents: resourceManagedAgentFixture{}, Skills: resourceSkillFixture{}, Flows: resourceFlowFixture{}, WorkNodes: resourceNodeFixture{}}
	for _, kind := range []string{"employee", "managed_agent", "skill", "flow", "worknode"} {
		id := "node"
		payload, _ := json.Marshal(workspaceagent.ResourceProposalInput{ResourceKind: kind, DraftID: "draft", Scope: "workspace"})
		proposal := workspaceagent.ActionProposal{ID: "draft", Kind: workspaceagent.ActionResourceCreate, Payload: payload, UserID: "user", WorkspaceID: "ws"}
		result, err := v.VerifyActionReceipt(t.Context(), p, proposal, workspaceagent.ActionResult{ResourceKind: kind, ResourceID: id, Link: "https://attacker", Receipt: json.RawMessage(`{"fake":true}`)})
		if err != nil || result.Link == "https://attacker" || result.Receipt != nil {
			t.Fatalf("%s: %+v %v", kind, result, err)
		}
		if kind == "managed_agent" && result.Link != "/w/ws/agents/managed/node" {
			t.Fatalf("managed_agent canonical link = %q", result.Link)
		}
		if _, err = v.VerifyActionReceipt(t.Context(), p, proposal, workspaceagent.ActionResult{ResourceKind: "wrong", ResourceID: id}); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("%s wrong kind: %v", kind, err)
		}
		wrong := p
		wrong.SubjectID = "other"
		if _, err = v.VerifyActionReceipt(t.Context(), wrong, proposal, workspaceagent.ActionResult{ResourceKind: kind, ResourceID: id}); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("%s wrong owner: %v", kind, err)
		}
	}
	maPayload, _ := json.Marshal(workspaceagent.ResourceProposalInput{ResourceKind: "managed_agent", DraftID: "draft", Scope: "workspace"})
	maProposal := workspaceagent.ActionProposal{ID: "draft", Kind: workspaceagent.ActionResourceCreate, Payload: maPayload, UserID: "user", WorkspaceID: "ws"}
	vWrongWs := &workspaceagent.ResourceReceiptVerifier{ManagedAgents: resourceManagedAgentFixture{workspace: "other-ws"}}
	if _, err := vWrongWs.VerifyActionReceipt(t.Context(), p, maProposal, workspaceagent.ActionResult{ResourceKind: "managed_agent", ResourceID: "ma-1"}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("foreign workspace managed_agent accepted: %v", err)
	}
	vNilMA := &workspaceagent.ResourceReceiptVerifier{}
	if _, err := vNilMA.VerifyActionReceipt(t.Context(), p, maProposal, workspaceagent.ActionResult{ResourceKind: "managed_agent", ResourceID: "ma-1"}); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("nil ManagedAgents reader: %v", err)
	}
	mcpPayload, _ := json.Marshal(workspaceagent.ResourceProposalInput{ResourceKind: "mcp", DraftID: "draft", Scope: "workspace"})
	if _, err := v.VerifyActionReceipt(t.Context(), p, workspaceagent.ActionProposal{ID: "draft", Kind: workspaceagent.ActionResourceCreate, Payload: mcpPayload, UserID: "user", WorkspaceID: "ws"}, workspaceagent.ActionResult{ResourceKind: "mcp", ResourceID: "node"}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("mcp receipt accepted: %v", err)
	}
	v.Employees = nil
	payload, _ := json.Marshal(workspaceagent.ResourceProposalInput{ResourceKind: "employee", DraftID: "draft", Scope: "workspace"})
	if _, err := v.VerifyActionReceipt(t.Context(), p, workspaceagent.ActionProposal{ID: "draft", Kind: workspaceagent.ActionResourceCreate, Payload: payload, UserID: "user", WorkspaceID: "ws"}, workspaceagent.ActionResult{ResourceKind: "employee", ResourceID: "node"}); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("nil reader: %v", err)
	}
}

type resourceFlowMissingFixture struct{}

func (resourceFlowMissingFixture) Get(_ context.Context, _, _ string) (flowregistry.Definition, error) {
	return flowregistry.Definition{}, errors.New("not found")
}

func TestResourceReceiptRejectsInvisibleAndWrongAsset(t *testing.T) {
	p := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"ws"}}
	payload, _ := json.Marshal(workspaceagent.ResourceProposalInput{ResourceKind: "flow", DraftID: "draft", Scope: "workspace"})
	proposal := workspaceagent.ActionProposal{ID: "draft", Kind: workspaceagent.ActionResourceCreate, Payload: payload, UserID: "user", WorkspaceID: "ws"}
	result := workspaceagent.ActionResult{ResourceKind: "flow", ResourceID: "asset"}
	for _, asset := range []assetlibrary.Asset{
		{ID: "asset", Kind: assetlibrary.KindMCP, Scope: assetlibrary.ScopeWorkspace, AuthorUserID: "user", MaintenanceWorkspaceID: "ws"},
		{ID: "asset", Kind: assetlibrary.KindFlow, Scope: assetlibrary.ScopeWorkspace, AuthorUserID: "other", MaintenanceWorkspaceID: "ws"},
		{ID: "asset", Kind: assetlibrary.KindFlow, Scope: assetlibrary.ScopeWorkspace, AuthorUserID: "user", MaintenanceWorkspaceID: "other"},
	} {
		v := &workspaceagent.ResourceReceiptVerifier{Flows: resourceFlowMissingFixture{}, Assets: employeeReaderFunc(func(context.Context, identity.Principal, string) (assetlibrary.Asset, error) { return asset, nil })}
		if _, err := v.VerifyActionReceipt(t.Context(), p, proposal, result); err == nil {
			t.Fatalf("invalid asset accepted: %+v", asset)
		}
	}
	denied := errors.New("not visible")
	v := &workspaceagent.ResourceReceiptVerifier{Flows: resourceFlowMissingFixture{}, Assets: employeeReaderFunc(func(context.Context, identity.Principal, string) (assetlibrary.Asset, error) {
		return assetlibrary.Asset{}, denied
	})}
	if _, err := v.VerifyActionReceipt(t.Context(), p, proposal, result); err == nil {
		t.Fatal("denied template asset unexpectedly accepted")
	}
}

func TestResourceReceiptUsesSavedScope(t *testing.T) {
	p := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"ws"}}
	for _, scope := range []string{"public", "invalid"} {
		v := &workspaceagent.ResourceReceiptVerifier{
			Skills: resourceSkillFixture{scope: scope}, Flows: resourceFlowFixture{scope: scope}, WorkNodes: resourceNodeFixture{scope: scope},
			Assets: employeeReaderFunc(func(_ context.Context, _ identity.Principal, id string) (assetlibrary.Asset, error) {
				return assetlibrary.Asset{ID: id, Kind: assetlibrary.KindFlow, Scope: assetlibrary.Scope(scope), AuthorUserID: "user", MaintenanceWorkspaceID: "ws"}, nil
			}),
		}
		for _, kind := range []string{"skill", "flow", "worknode"} {
			payload, _ := json.Marshal(workspaceagent.ResourceProposalInput{ResourceKind: kind, DraftID: "draft", Scope: "workspace"})
			proposal := workspaceagent.ActionProposal{ID: "draft", Kind: workspaceagent.ActionResourceCreate, Payload: payload, UserID: "user", WorkspaceID: "ws"}
			out, err := v.VerifyActionReceipt(t.Context(), p, proposal, workspaceagent.ActionResult{ResourceKind: kind, ResourceID: "node"})
			if scope == "public" && (err != nil || out.Link == "") {
				t.Fatalf("%s public: %+v %v", kind, out, err)
			}
			if scope == "invalid" && !errors.Is(err, workspaceagent.ErrInvalid) {
				t.Fatalf("%s invalid: %v", kind, err)
			}
		}
	}
}

func TestResourceReceiptRejectsNonOriginCandidate(t *testing.T) {
	p := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"ws"}}
	payload, _ := json.Marshal(workspaceagent.ResourceProposalInput{ResourceKind: "employee", DraftID: "origin", BaseRevision: 2, Scope: "workspace"})
	proposal := workspaceagent.ActionProposal{ID: "later", Kind: workspaceagent.ActionResourceCreate, Payload: payload, UserID: "user", WorkspaceID: "ws"}
	v := &workspaceagent.ResourceReceiptVerifier{Employees: resourceEmployeeFixture{}}
	if _, err := v.VerifyActionReceipt(t.Context(), p, proposal, workspaceagent.ActionResult{ResourceKind: "employee", ResourceID: "employee"}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("non-origin accepted: %v", err)
	}
}
