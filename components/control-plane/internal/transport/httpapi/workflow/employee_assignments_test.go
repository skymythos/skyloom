package workflow

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	flowdesign "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func authorizedEmployee(_ context.Context, p iam.Principal, workspace, id string) error {
	if p.SubjectID == "" || workspace != "workspace-a" || id != "own" {
		return authz.ErrForbidden
	}
	return nil
}

func TestRegistryHTTPNewAgentSourcesAllowDirectOrAuthorizedEmployee(t *testing.T) {
	for _, kind := range []string{"worknode", "flow"} {
		for _, source := range []string{"direct", "mixed", "foreign", "own"} {
			t.Run(kind+"/"+source, func(t *testing.T) {
				flows, stages := flowregistry.NewMemory(), stageregistry.NewMemory()
				handler := New(Services{Flows: flows, WorkNodes: stages, Employees: authorizedEmployee, Dependencies: NewDependencyValidator(nil, stages, nil)})
				stage := stageregistry.Spec{Title: "Task Node", UnitGate: "test", Model: "task-default", Prompt: "Inline", AgentRuntime: executionmanifest.AgentRuntime{Name: "codex"}}
				node := flowspec.WorkNode{ID: "step", Kind: flowspec.WorkNodeGenerated, Title: "Step", Model: "task-default", Prompt: "Inline", AgentRuntime: executionmanifest.AgentRuntime{Name: "codex"}, Outputs: []string{"result"}}
				switch source {
				case "mixed":
					stage.Employee = &flowspec.EmployeeReference{ID: "own"}
					node.Employee = stage.Employee
				case "foreign", "own":
					stage.Model, stage.Prompt, stage.AgentRuntime = "", "", executionmanifest.AgentRuntime{}
					stage.Employee = &flowspec.EmployeeReference{ID: source}
					node.Model, node.Prompt, node.AgentRuntime = "", "", executionmanifest.AgentRuntime{}
					node.Employee = stage.Employee
				}
				var spec any = stage
				if kind == "flow" {
					spec = flowregistry.Spec{Title: "Flow", WorkNodes: []flowspec.WorkNode{node}}
				}
				response := currentCommand(t, handler, "/api/v1/"+kind+"/save-draft", map[string]any{"workspaceId": "workspace-a", "name": "new-task", "expectedRevision": 0, "spec": spec}, true)
				status, code := http.StatusOK, "ok"
				switch source {
				case "mixed":
					status, code = http.StatusBadRequest, "request.invalid"
				case "foreign":
					status, code = http.StatusForbidden, "auth.forbidden"
				}
				assertCode(t, response, status, code)
			})
		}
	}
}

func TestRegistryHTTPDirectImportAndEmployeeBoundary(t *testing.T) {
	stages, flows := stageregistry.NewMemory(), flowregistry.NewMemory()
	handler := New(Services{WorkNodes: stages, Flows: flows, Employees: authorizedEmployee, Dependencies: NewDependencyValidator(nil, stages, nil)})
	for _, kind := range []string{"WorkNode", "Flow"} {
		spec := "  title: Direct\n  model: task-default\n  agentRuntime: codex\n  prompt: Direct prompt\n  unitGate: test\n"
		path := "worknode"
		if kind == "Flow" {
			path = "flow"
			spec = "  title: Direct\n  worknodes:\n    - id: step\n      kind: generated\n      title: Direct\n      model: task-default\n      agentRuntime: codex\n      prompt: Direct prompt\n      outputs: [result]\n"
		}
		yaml := "apiVersion: fusion.io/v1alpha1\nkind: " + kind + "\nmetadata:\n  name: copied\n  version: 1.0.0\nspec:\n" + spec
		assertCode(t, currentCommand(t, handler, "/api/v1/"+path+"/import-draft", map[string]any{"workspaceId": "workspace-a", "yaml": yaml, "expectedRevision": 0}, true), http.StatusOK, "ok")
	}
	mixedFlow := "apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata:\n  name: mixed\n  version: 1.0.0\nspec:\n  title: Mixed\n  worknodes:\n    - id: step\n      kind: generated\n      title: Mixed\n      employee:\n        id: own\n      model: task-default\n      prompt: Injected\n      outputs: [result]\n"
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/import-draft", map[string]any{"workspaceId": "workspace-a", "yaml": mixedFlow, "expectedRevision": 0}, true), http.StatusBadRequest, "request.invalid")
}

func TestRegistryHTTPDirectConfigurationCanBeEditedCopiedAndExtracted(t *testing.T) {
	flows, stages := flowregistry.NewMemory(), stageregistry.NewMemory()
	stage := stageregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "direct-node", Spec: stageregistry.Spec{Title: "Direct", Model: "task-default", Prompt: "Keep", UnitGate: "test"}}
	stage.Spec.AgentRuntime.Name = "codex"
	if _, err := stages.SaveDraft(t.Context(), stage); err != nil {
		t.Fatal(err)
	}
	node := flowspec.WorkNode{ID: "direct", Kind: flowspec.WorkNodeGenerated, Title: "Direct", Model: "task-default", Prompt: "Keep", AgentRuntime: executionmanifest.AgentRuntime{Name: "codex"}, Outputs: []string{"result"}}
	flow := flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "direct-flow", Spec: flowregistry.Spec{Title: "Direct", WorkNodes: []flowspec.WorkNode{node}}}
	if _, err := flows.SaveDraft(t.Context(), flow); err != nil {
		t.Fatal(err)
	}
	handler := New(Services{Flows: flows, WorkNodes: stages, Employees: authorizedEmployee, Dependencies: NewDependencyValidator(nil, stages, nil), Design: flowdesign.New(flows, stages)})
	stage.ExpectedRevision, stage.Spec.Title = 1, "New title"
	assertCode(t, currentCommand(t, handler, "/api/v1/worknode/save-draft", stage, true), http.StatusOK, "ok")
	stage.ExpectedRevision, stage.Spec.Prompt = 2, "Updated Agent"
	assertCode(t, currentCommand(t, handler, "/api/v1/worknode/save-draft", stage, true), http.StatusOK, "ok")
	stage.Name, stage.ExpectedRevision, stage.Spec.Prompt = "copy", 0, "Copied"
	assertCode(t, currentCommand(t, handler, "/api/v1/worknode/save-draft", stage, true), http.StatusOK, "ok")
	flow.ExpectedRevision, flow.Spec.WorkNodes[0].Title = 1, "New node title"
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", flow, true), http.StatusOK, "ok")
	flow.ExpectedRevision, flow.Spec.WorkNodes[0].Prompt = 2, "Updated Agent"
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", flow, true), http.StatusOK, "ok")
	assertCode(t, designCommand(t, handler, "flow/worknode-extract", map[string]any{"workspaceId": "workspace-a", "flowName": "direct-flow", "baseRevision": 3, "nodeId": "direct", "worknodeName": "extracted-direct"}), http.StatusCreated, "ok")
}

func TestRegistryHTTPDesignCannotInjectExecutionOverridesOnEmployee(t *testing.T) {
	flows, stages := flowregistry.NewMemory(), stageregistry.NewMemory()
	node := flowspec.WorkNode{ID: "step", Kind: flowspec.WorkNodeGenerated, Title: "Employee", Employee: &flowspec.EmployeeReference{ID: "own"}, Outputs: []string{"result"}}
	if _, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "flow", Spec: flowregistry.Spec{Title: "Flow", WorkNodes: []flowspec.WorkNode{node}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := stages.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "node", Spec: stageregistry.Spec{Title: "Employee", Employee: node.Employee, UnitGate: "test"}}); err != nil {
		t.Fatal(err)
	}
	handler := New(Services{Flows: flows, WorkNodes: stages, Employees: authorizedEmployee, Design: flowdesign.New(flows, stages)})
	mixed := node
	mixed.Model, mixed.Prompt = "task-default", "Injected"
	assertCode(t, designCommand(t, handler, "flow/design-apply-changes", map[string]any{"workspaceId": "workspace-a", "name": "flow", "baseRevision": 1, "confirmHighRisk": true, "operations": []flowdesign.Operation{{Op: "worknode.replaceInline", NodeID: "step", WorkNode: &mixed}}}), http.StatusBadRequest, "request.invalid")
	prompt := "Injected"
	assertCode(t, designCommand(t, handler, "worknode/design-apply-changes", map[string]any{"workspaceId": "workspace-a", "name": "node", "baseRevision": 1, "operations": []flowdesign.WorkNodeOperation{{Op: "worknode.setInstructions", Prompt: &prompt}}}), http.StatusBadRequest, "request.invalid")
}

func designCommand(t *testing.T, handler *Handler, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	request := authorizedRequest(t, http.MethodPost, "/api/v1/"+path, raw, "workspace-a", true)
	request.Header.Set("Idempotency-Key", "assignment-test")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestRegistryTemplateSourceUsesActualWorkspaceResolution(t *testing.T) {
	flows, stages := flowregistry.NewMemory(), stageregistry.NewMemory()
	local := stageregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "shared", SaveCurrent: true, Spec: stageregistry.Spec{Title: "Foreign", Employee: &flowspec.EmployeeReference{ID: "foreign"}, UnitGate: "test"}}
	if _, err := stages.SaveDraft(t.Context(), local); err != nil {
		t.Fatal(err)
	}
	public := local
	public.WorkspaceID, public.Scope = "other-workspace", stageregistry.ScopePublic
	public.Spec.Employee = &flowspec.EmployeeReference{ID: "own"}
	if _, err := stages.SaveDraft(t.Context(), public); err != nil {
		t.Fatal(err)
	}
	handler := New(Services{Flows: flows, WorkNodes: stages, Employees: authorizedEmployee})
	node := flowspec.WorkNode{ID: "step", Kind: flowspec.WorkNodeTemplate, Title: "Step", Template: &flowspec.WorkNodeReference{Name: "shared"}, Outputs: []string{"result"}}
	request := flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "template-flow", Spec: flowregistry.Spec{Title: "Flow", WorkNodes: []flowspec.WorkNode{node}}}
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", request, true), http.StatusForbidden, "auth.forbidden")
	node.Template.WorkspaceID = "other-workspace"
	request.Spec.WorkNodes[0] = node
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", request, true), http.StatusOK, "ok")
}

func TestNewEmployeeTemplateReferenceRejectsInlineExecutionOverrides(t *testing.T) {
	flows, stages := flowregistry.NewMemory(), stageregistry.NewMemory()
	if _, err := stages.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "employee-node", SaveCurrent: true, Spec: stageregistry.Spec{Title: "Employee", Employee: &flowspec.EmployeeReference{ID: "own"}, UnitGate: "test"}}); err != nil {
		t.Fatal(err)
	}
	handler := New(Services{Flows: flows, WorkNodes: stages, Employees: authorizedEmployee})
	base := flowspec.WorkNode{ID: "step", Kind: flowspec.WorkNodeTemplate, Title: "Step", Template: &flowspec.WorkNodeReference{Name: "employee-node"}, Outputs: []string{"result"}}
	for _, change := range []func(*flowspec.WorkNode){
		func(node *flowspec.WorkNode) { node.Model = "task-default" },
		func(node *flowspec.WorkNode) { node.Prompt = "Override Employee" },
		func(node *flowspec.WorkNode) { node.Skills = []string{"new-skill@latest"} },
		func(node *flowspec.WorkNode) { node.EmployeeID = "foreign" },
	} {
		node := base
		change(&node)
		request := flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "injected-template", Spec: flowregistry.Spec{Title: "Flow", WorkNodes: []flowspec.WorkNode{node}}}
		assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", request, true), 400, "request.invalid")
	}
	// 存量模板的原配置可以延续，改执行配置仍会被拒绝。
	legacy := base
	legacy.Model = "old-model"
	request := flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "legacy-template", Spec: flowregistry.Spec{Title: "Legacy", WorkNodes: []flowspec.WorkNode{legacy}}}
	saved, err := flows.SaveDraft(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	request.Spec = saved.Draft.Spec
	request.ExpectedRevision, request.Spec.Title = 1, "Updated metadata"
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", request, true), 200, "ok")
	request.ExpectedRevision, request.Spec.WorkNodes[0].Model = 2, "other-model"
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", request, true), 400, "request.invalid")
}
