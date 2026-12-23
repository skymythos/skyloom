package workflow

import (
	"context"
	"errors"
	"testing"

	flowdesign "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
)

type boundaryStages struct {
	stageregistry.Service
	rows    []stageregistry.Definition
	failure error
}

func (s boundaryStages) List(context.Context, string) ([]stageregistry.Definition, error) {
	return s.rows, s.failure
}

type boundaryFlows struct {
	flowregistry.Service
	value   flowregistry.Definition
	failure error
}

func (s boundaryFlows) Get(context.Context, string, string) (flowregistry.Definition, error) {
	return s.value, s.failure
}

func employeeBoundaryFixture(t *testing.T) (*Handler, flowregistry.Service, stageregistry.Service) {
	t.Helper()
	flows, stages := flowregistry.NewMemory(), stageregistry.NewMemory()
	stage := stageregistry.Spec{Title: "Employee", Employee: &flowspec.EmployeeReference{ID: "own"}, UnitGate: "test"}
	if _, err := stages.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "employee-node", Spec: stage}); err != nil {
		t.Fatal(err)
	}
	node := flowspec.WorkNode{ID: "step", Kind: flowspec.WorkNodeGenerated, Title: "Employee", Employee: stage.Employee, Outputs: []string{"result"}}
	if _, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "employee-flow", Spec: flowregistry.Spec{Title: "Employee flow", WorkNodes: []flowspec.WorkNode{node}}}); err != nil {
		t.Fatal(err)
	}
	return New(Services{Flows: flows, WorkNodes: stages, Employees: authorizedEmployee, Dependencies: NewDependencyValidator(nil, stages, nil), Design: flowdesign.New(flows, stages)}), flows, stages
}

func TestEmployeePublicationUsesCurrentAuthorizationAndCreatesExactRelease(t *testing.T) {
	for _, kind := range []string{"flow", "worknode"} {
		t.Run(kind, func(t *testing.T) {
			handler, flows, stages := employeeBoundaryFixture(t)
			name := "employee-flow"
			if kind == "worknode" {
				name = "employee-node"
			}
			command := map[string]any{"workspaceId": "workspace-a", "name": name, "expectedRevision": 1, "expectedTagRevision": 0, "version": "1.0.0", "notes": "Employee release", "updateLatest": true}
			handler.services.Employees = nil
			assertCode(t, currentCommand(t, handler, "/api/v1/"+kind+"/publish", command, true), 400, "request.invalid")
			handler.services.Employees = authorizedEmployee
			assertCode(t, currentCommand(t, handler, "/api/v1/"+kind+"/publish", command, true), 200, "ok")
			if kind == "flow" {
				value, err := flows.Get(t.Context(), "workspace-a", name)
				if err != nil || value.Releases[0].Spec.WorkNodes[0].Employee.ID != "own" {
					t.Fatal(value, err)
				}
			} else {
				values, err := stages.List(t.Context(), "workspace-a")
				if err != nil || values[0].Releases[0].Spec.Employee.ID != "own" {
					t.Fatal(values, err)
				}
			}
		})
	}
}

func TestEmployeePublicationAndDesignFailClosedWhenRegistryCannotRead(t *testing.T) {
	for _, failure := range []error{errors.New("registry offline"), flowregistry.ErrNotFound} {
		handler, flows, stages := employeeBoundaryFixture(t)
		handler.services.Flows = boundaryFlows{Service: flows, failure: failure}
		assertCode(t, currentCommand(t, handler, "/api/v1/flow/publish", map[string]any{"workspaceId": "workspace-a", "name": "employee-flow", "expectedRevision": 1, "expectedTagRevision": 0, "version": "1.0.0"}, true), 400, "request.invalid")
		handler.services.WorkNodes = boundaryStages{Service: stages, failure: failure}
		assertCode(t, currentCommand(t, handler, "/api/v1/worknode/publish", map[string]any{"workspaceId": "workspace-a", "name": "employee-node", "expectedRevision": 1, "expectedTagRevision": 0, "version": "1.0.0"}, true), 400, "request.invalid")
		assertCode(t, designCommand(t, handler, "worknode/design-apply-changes", map[string]any{"workspaceId": "workspace-a", "name": "employee-node", "baseRevision": 1, "operations": []flowdesign.WorkNodeOperation{{Op: "worknode.setRuntime"}}}), 400, "request.invalid")
	}
}

func TestEmployeeDesignRejectsEveryExecutionOverrideBeforePersisting(t *testing.T) {
	handler, _, stages := employeeBoundaryFixture(t)
	value := "override"
	skills := []string{"review@1.0.0"}
	mcp := []string{"tickets@1.0.0"}
	for _, operation := range []flowdesign.WorkNodeOperation{
		{Op: "worknode.setInstructions", Prompt: &value}, {Op: "worknode.setRuntime", Model: &value},
		{Op: "worknode.setRuntime", Skills: &skills}, {Op: "worknode.setRuntime", MCP: &mcp}, {Op: "worknode.setRuntime", AgentRuntime: &value},
	} {
		assertCode(t, designCommand(t, handler, "worknode/design-apply-changes", map[string]any{"workspaceId": "workspace-a", "name": "employee-node", "baseRevision": 1, "confirmHighRisk": true, "operations": []flowdesign.WorkNodeOperation{operation}}), 400, "request.invalid")
	}
	assertCode(t, designCommand(t, handler, "worknode/design-apply-changes", map[string]any{"workspaceId": "workspace-a", "name": "missing", "baseRevision": 1, "operations": []flowdesign.WorkNodeOperation{{Op: "worknode.setInstructions", Prompt: &value}}}), 400, "request.invalid")
	rows, err := stages.List(t.Context(), "workspace-a")
	if err != nil || rows[0].Draft.Revision != 1 || rows[0].Draft.Spec.Employee.ID != "own" {
		t.Fatal(rows, err)
	}
}

func TestEmployeeTemplateReferencesRefuseMissingSourceVersionAndCatalogFailures(t *testing.T) {
	handler, flows, stages := employeeBoundaryFixture(t)
	published, err := stages.Publish(t.Context(), stageregistry.PublishRequest{WorkspaceID: "workspace-a", Name: "employee-node", ExpectedRevision: 1, ExpectedTagRev: 0, Version: "1.0.0", Notes: "Employee release", UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, reference := range []flowspec.WorkNodeReference{{Name: "missing"}, {Name: "employee-node", Version: "2.0.0"}, {Name: "employee-node", Version: "1.0.0", Digest: "wrong"}} {
		node := flowspec.WorkNode{ID: "step", Kind: flowspec.WorkNodeTemplate, Title: "Step", Template: &reference, Outputs: []string{"result"}}
		assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "new-flow", Spec: flowregistry.Spec{Title: "Flow", WorkNodes: []flowspec.WorkNode{node}}}, true), 400, "request.invalid")
	}
	// An immutable release without a mutable draft can still be used as a valid source.
	published.Draft = nil
	handler.services.WorkNodes = boundaryStages{Service: stages, rows: []stageregistry.Definition{published}}
	reference := flowspec.WorkNodeReference{Name: "employee-node", Version: "latest"}
	node := flowspec.WorkNode{ID: "step", Kind: flowspec.WorkNodeTemplate, Title: "Step", Template: &reference, Outputs: []string{"result"}}
	request := flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "new-flow", Spec: flowregistry.Spec{Title: "Flow", WorkNodes: []flowspec.WorkNode{node}}}
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", request, true), 200, "ok")
	handler.services.WorkNodes = boundaryStages{Service: stages, failure: errors.New("catalog offline")}
	request.Name = "other-flow"
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", request, true), 400, "request.invalid")
	handler.services.WorkNodes = nil
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", request, true), 400, "request.invalid")
	if value, err := flows.Get(t.Context(), "workspace-a", "new-flow"); err != nil || len(value.Draft.Spec.WorkNodes) != 1 {
		t.Fatal(value, err)
	}
}

func TestEmployeeExtractionPersistsOnlyReferenceAndRejectsUnavailableDraft(t *testing.T) {
	handler, flows, stages := employeeBoundaryFixture(t)
	command := map[string]any{"workspaceId": "workspace-a", "flowName": "employee-flow", "baseRevision": 1, "nodeId": "step", "worknodeName": "extracted-node"}
	assertCode(t, designCommand(t, handler, "flow/worknode-extract", command), 201, "ok")
	rows, err := stages.List(t.Context(), "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range rows {
		if row.Name != "extracted-node" {
			continue
		}
		found = true
		if row.Draft.Spec.Employee.ID != "own" || row.Draft.Spec.Prompt != "" || row.Draft.Spec.Model != "" {
			t.Fatal(row)
		}
	}
	if !found {
		t.Fatal("extracted Employee node missing")
	}
	for _, scenario := range []string{"missing flow", "no draft", "missing node", "unavailable service"} {
		t.Run(scenario, func(t *testing.T) {
			local := New(handler.services)
			value, err := flows.Get(t.Context(), "workspace-a", "employee-flow")
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "missing flow":
				local.services.Flows = boundaryFlows{Service: flows, failure: flowregistry.ErrNotFound}
			case "no draft":
				value.Draft = nil
				local.services.Flows = boundaryFlows{Service: flows, value: value}
			case "missing node":
				value.Draft.Spec.WorkNodes = nil
				local.services.Flows = boundaryFlows{Service: flows, value: value}
			case "unavailable service":
				local.services.Flows = nil
			}
			assertCode(t, designCommand(t, local, "flow/worknode-extract", command), 400, "request.invalid")
		})
	}
}

type approvedEmployeeSource struct {
	planningstore.GeneratedStore
	nodes []flowspec.WorkNode
}

func (s approvedEmployeeSource) ApprovedWorkNodes(context.Context, string, string, uint64, string) ([]flowspec.WorkNode, error) {
	return s.nodes, nil
}
func TestApprovedEmployeePromotionCreatesReusableFlowAndRequiresSourcePort(t *testing.T) {
	handler, flows, _ := employeeBoundaryFixture(t)
	nodes := []flowspec.WorkNode{{ID: "step", Kind: flowspec.WorkNodeGenerated, Title: "Employee", Employee: &flowspec.EmployeeReference{ID: "own"}, Outputs: []string{"result"}}}
	source := approvedEmployeeSource{nodes: nodes}
	handler.services.Generated = source
	handler.services.Promotion = flowdesign.NewPromotion(flows, source)
	command := flowdesign.PromoteRequest{WorkspaceID: "workspace-a", TaskID: "task", Revision: 1, ExpectedSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Name: "promoted-employee", Title: "Promoted"}
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/generated-promote", command, true), 201, "ok")
	value, err := flows.Get(t.Context(), "workspace-a", command.Name)
	if err != nil || value.Draft.Spec.WorkNodes[0].Employee.ID != "own" {
		t.Fatal(value, err)
	}
	handler.services.Generated = nil
	command.Name = "no-authoritative-source"
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/generated-promote", command, true), 400, "request.invalid")
}

func TestPublishedEmployeeDefinitionsCanResumeEditingWithoutMutableDraft(t *testing.T) {
	handler, flows, stages := employeeBoundaryFixture(t)
	flow, err := flows.Publish(t.Context(), flowregistry.PublishRequest{WorkspaceID: "workspace-a", Name: "employee-flow", Version: "1.0.0", Notes: "Immutable employee", ExpectedRevision: 1, ExpectedTagRevision: 0, UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	stage, err := stages.Publish(t.Context(), stageregistry.PublishRequest{WorkspaceID: "workspace-a", Name: "employee-node", Version: "1.0.0", Notes: "Immutable employee", ExpectedRevision: 1, ExpectedTagRev: 0, UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/publish", map[string]any{"workspaceId": "workspace-a", "name": "employee-flow", "expectedRevision": 0, "expectedTagRevision": 1, "version": "2.0.0", "notes": "No mutable draft"}, true), 400, "request.invalid")
	assertCode(t, currentCommand(t, handler, "/api/v1/worknode/publish", map[string]any{"workspaceId": "workspace-a", "name": "missing", "expectedRevision": 0, "expectedTagRevision": 0, "version": "1.0.0", "notes": "Missing source"}, true), 400, "request.invalid")
	flowSpec := flow.Releases[0].Spec
	flowSpec.Title = "Resume immutable flow"
	stageSpec := stage.Releases[0].Spec
	stageSpec.Title = "Resume immutable node"
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "employee-flow", ExpectedRevision: 0, BaseVersion: "1.0.0", Spec: flowSpec}, true), 200, "ok")
	assertCode(t, currentCommand(t, handler, "/api/v1/worknode/save-draft", stageregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "employee-node", ExpectedRevision: 0, BaseVersion: "1.0.0", Spec: stageSpec}, true), 200, "ok")
}

func TestNewWorkspaceCopyAllowsDirectOrAuthorizedEmployeeAndRejectsMixedOrForeignEmployee(t *testing.T) {
	handler, flows, _ := employeeBoundaryFixture(t)
	foreign := flowregistry.SaveDraftRequest{WorkspaceID: "origin", Name: "shared-flow", Scope: flowregistry.ScopePublic, SaveCurrent: true, Spec: flowregistry.Spec{Title: "Direct public", WorkNodes: []flowspec.WorkNode{{ID: "direct", Title: "Direct", Kind: flowspec.WorkNodeGenerated, Model: "task-default", Prompt: "Direct instructions", Outputs: []string{"result"}}}}}
	if _, err := flows.SaveDraft(t.Context(), foreign); err != nil {
		t.Fatal(err)
	}
	foreign.WorkspaceID, foreign.Scope = "workspace-a", flowregistry.ScopeWorkspace
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", foreign, true), 200, "ok")
	foreign.Name = "mixed-copy"
	foreign.Spec.WorkNodes[0].Employee = &flowspec.EmployeeReference{ID: "own"}
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", foreign, true), 400, "request.invalid")
	foreign.Name = "employee-copy"
	foreign.Spec.WorkNodes[0].Model, foreign.Spec.WorkNodes[0].Prompt = "", ""
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", foreign, true), 200, "ok")
}
