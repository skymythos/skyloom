package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"

	flowdesign "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
)

// EmployeeValidator 复用正式 Employee 执行准入，禁止通过 YAML 绕过本人权限。
type EmployeeValidator func(context.Context, iam.Principal, string, string) error

var errEmployeeRequired = errors.New("persisted Agent assignments require an authorized Employee")

func (h *Handler) validateEmployee(ctx context.Context, workspace string, ref *flowspec.EmployeeReference) error {
	if ref == nil || ref.ID == "" {
		return errEmployeeRequired
	}
	p, err := authz.Principal(ctx)
	if err != nil {
		return err
	}
	if h.services.Employees == nil {
		return errEmployeeRequired
	}
	return h.services.Employees(ctx, p, workspace, ref.ID)
}

func (h *Handler) stageSpec(ctx context.Context, workspace, name string) (*stageregistry.Spec, error) {
	if h.services.WorkNodes == nil {
		return nil, errEmployeeRequired
	}
	rows, err := h.services.WorkNodes.List(ctx, workspace)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.WorkspaceID != workspace || row.Name != name {
			continue
		}
		if row.Draft != nil {
			return &row.Draft.Spec, nil
		}
		for _, release := range row.Releases {
			if release.Version == row.Tags["latest"] {
				return &release.Spec, nil
			}
		}
	}
	return nil, nil
}

func (h *Handler) validateStageAssignment(ctx context.Context, workspace, _ string, spec stageregistry.Spec) error {
	return h.validateStageSource(ctx, workspace, spec)
}

func (h *Handler) validateStageSource(ctx context.Context, workspace string, spec stageregistry.Spec) error {
	if spec.Employee == nil {
		return nil
	}
	node := flowspec.WorkNode{
		Employee: spec.Employee, Prompt: spec.Prompt, Model: spec.Model, AgentRuntime: spec.AgentRuntime,
		Skills: spec.Skills, MCP: spec.MCP, Hooks: spec.Hooks, AttemptBudget: spec.AttemptBudget,
		Interaction: spec.Interaction, Environment: spec.Environment, Caches: spec.Caches,
	}
	if spec.AllowSubagents || len(spec.Subagents) > 0 || !flowspec.ValidEmployeeSource(node) {
		return errEmployeeRequired
	}
	return h.validateEmployee(ctx, workspace, spec.Employee)
}

func (h *Handler) validateFlowAssignments(ctx context.Context, workspace, name string, spec flowregistry.Spec) error {
	old, err := h.previousFlowNodes(ctx, workspace, name)
	if err != nil {
		return err
	}
	for _, node := range spec.WorkNodes {
		if err = h.validateFlowNode(ctx, workspace, node, old); err != nil {
			return err
		}
	}
	return nil
}

func (h *Handler) previousFlowNodes(ctx context.Context, workspace, name string) (map[string]flowspec.WorkNode, error) {
	old := map[string]flowspec.WorkNode{}
	if h.services.Flows == nil {
		return old, nil
	}
	before, err := h.services.Flows.Get(ctx, workspace, name)
	if errors.Is(err, flowregistry.ErrNotFound) {
		return old, nil
	}
	if err != nil {
		return nil, err
	}
	if before.WorkspaceID != workspace {
		return old, nil
	}
	nodes := previousFlowSpec(before).WorkNodes
	for _, node := range nodes {
		old[node.ID] = node
	}
	return old, nil
}

func previousFlowSpec(def flowregistry.Definition) flowregistry.Spec {
	if def.Draft != nil {
		return def.Draft.Spec
	}
	for _, release := range def.Releases {
		if release.Version == def.Tags["latest"] {
			return release.Spec
		}
	}
	return flowregistry.Spec{}
}

func (h *Handler) validateFlowNode(ctx context.Context, workspace string, node flowspec.WorkNode, old map[string]flowspec.WorkNode) error {
	if node.Employee != nil {
		if !flowspec.ValidEmployeeSource(node) || node.Template != nil || node.EmployeeID != "" {
			return errEmployeeRequired
		}
		return h.validateEmployee(ctx, workspace, node.Employee)
	}
	if node.Template != nil {
		return h.validateFlowTemplateNode(ctx, workspace, node, old)
	}
	if strings.TrimSpace(node.EmployeeID) != "" || strings.TrimSpace(node.Prompt) == "" || strings.TrimSpace(node.Model) == "" {
		return errEmployeeRequired
	}
	if h.services.Dependencies != nil && strings.TrimSpace(node.AgentRuntime.Name) != "" {
		return h.services.Dependencies.ValidateWorkNodeModelCompatibility(ctx, stageregistry.Spec{
			Model: node.Model, AgentRuntime: node.AgentRuntime, Skills: node.Skills, MCP: node.MCP,
		})
	}
	return nil
}

func (h *Handler) validateFlowTemplateNode(ctx context.Context, workspace string, node flowspec.WorkNode, old map[string]flowspec.WorkNode) error {
	before, exists := old[node.ID]
	if exists && before.Template != nil && before.Employee == nil && sameAgentConfig(before, node, "title", "dependsOn", "inputs", "outputs", "outputContracts", "completionApproval", "promoteChanges") {
		return nil
	}
	if !templateExecutionEmpty(node) {
		return errEmployeeRequired
	}
	return h.validateTemplateEmployee(ctx, workspace, *node.Template)
}

func (h *Handler) validateTemplateEmployee(ctx context.Context, workspace string, ref flowspec.WorkNodeReference) error {
	if h.services.WorkNodes == nil {
		return errEmployeeRequired
	}
	rows, err := h.services.WorkNodes.List(ctx, workspace)
	if err != nil {
		return err
	}
	selected, err := stageregistry.SelectDefinition(rows, workspace, ref.Name, ref.WorkspaceID)
	if err != nil {
		return err
	}
	spec, found := templateSpec(selected, ref)
	if !found {
		return errEmployeeRequired
	}
	if spec.Employee != nil {
		return h.validateEmployee(ctx, workspace, spec.Employee)
	}
	if strings.TrimSpace(spec.Prompt) == "" || strings.TrimSpace(spec.Model) == "" {
		return errEmployeeRequired
	}
	return nil
}

func templateSpec(row stageregistry.Definition, ref flowspec.WorkNodeReference) (*stageregistry.Spec, bool) {
	version := ref.Version
	if resolved, ok := row.Tags[version]; ok {
		version = resolved
	}
	if version == "" {
		version = row.Tags["latest"]
	}
	for i := range row.Releases {
		release := &row.Releases[i]
		if release.Version != version || ref.Digest != "" && ref.Digest != release.Digest {
			continue
		}
		return &release.Spec, true
	}
	return nil, false
}

// 仅比较 Agent 执行定义；标题、依赖与节点策略可以继续维护。
func sameAgentConfig(before, after any, metadata ...string) bool {
	canonical := func(value any) any {
		raw, _ := json.Marshal(value)
		var object map[string]any
		_ = json.Unmarshal(raw, &object)
		for _, name := range metadata {
			delete(object, name)
		}
		return normalizeAgentConfig(object)
	}
	return reflect.DeepEqual(canonical(before), canonical(after))
}

func normalizeAgentConfig(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		for name, item := range typed {
			item = normalizeAgentConfig(item)
			if item == nil {
				delete(typed, name)
			} else {
				typed[name] = item
			}
		}
		if len(typed) == 0 {
			return nil
		}
	case []any:
		if len(typed) == 0 {
			return nil
		}
		for i, item := range typed {
			typed[i] = normalizeAgentConfig(item)
		}
	}
	return value
}

func (h *Handler) assignmentFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, authz.ErrUnauthenticated) || errors.Is(err, authz.ErrForbidden) {
		h.authFailure(w, r, err)
		return
	}
	if errors.Is(err, planningstore.ErrApprovalRequired) || errors.Is(err, planningstore.ErrRevisionConflict) || errors.Is(err, planningstore.ErrNotFound) {
		h.flowFailure(w, r, err)
		return
	}
	h.invalid(w, r)
}

func (h *Handler) validateFlowOperations(ctx context.Context, workspace, name string, operations []flowdesign.Operation) error {
	spec := flowregistry.Spec{}
	for _, operation := range operations {
		if operation.WorkNode != nil {
			spec.WorkNodes = append(spec.WorkNodes, *operation.WorkNode)
		}
	}
	return h.validateFlowAssignments(ctx, workspace, name, spec)
}

func (h *Handler) validateWorkNodeOperations(ctx context.Context, workspace, name string, operations []flowdesign.WorkNodeOperation) error {
	before, err := h.stageSpec(ctx, workspace, name)
	if err != nil {
		return err
	}
	if before == nil {
		return errEmployeeRequired
	}
	spec := *before
	for _, operation := range operations {
		if operation.Prompt != nil {
			spec.Prompt = *operation.Prompt
		}
		if operation.Model != nil {
			spec.Model = *operation.Model
		}
		if operation.Skills != nil {
			spec.Skills = *operation.Skills
		}
		if operation.MCP != nil {
			spec.MCP = *operation.MCP
		}
		if operation.AgentRuntime != nil {
			spec.AgentRuntime.Name = *operation.AgentRuntime
		}
	}
	return h.validateStageAssignment(ctx, workspace, name, spec)
}

func (h *Handler) validateExtraction(ctx context.Context, workspace, flowName, nodeID string) error {
	if h.services.Flows == nil {
		return errEmployeeRequired
	}
	flow, err := h.services.Flows.Get(ctx, workspace, flowName)
	if err != nil {
		return err
	}
	if flow.Draft == nil {
		return errEmployeeRequired
	}
	for _, node := range flow.Draft.Spec.WorkNodes {
		if node.ID != nodeID {
			continue
		}
		if node.Employee != nil {
			if !flowspec.ValidEmployeeSource(node) || node.EmployeeID != "" {
				return errEmployeeRequired
			}
			return h.validateEmployee(ctx, workspace, node.Employee)
		}
		if node.Template != nil || strings.TrimSpace(node.EmployeeID) != "" || strings.TrimSpace(node.Prompt) == "" || strings.TrimSpace(node.Model) == "" {
			return errEmployeeRequired
		}
		return nil
	}
	return errEmployeeRequired
}

func (h *Handler) validatePromotion(ctx context.Context, request flowdesign.PromoteRequest) error {
	source, ok := h.services.Generated.(flowdesign.GeneratedSource)
	if !ok {
		return errEmployeeRequired
	}
	nodes, err := source.ApprovedWorkNodes(ctx, request.WorkspaceID, request.TaskID, request.Revision, request.ExpectedSHA256)
	if err != nil {
		return err
	}
	return h.validateFlowAssignments(ctx, request.WorkspaceID, request.Name, flowregistry.Spec{WorkNodes: nodes})
}

func (h *Handler) validateFlowPublication(ctx context.Context, workspace, name string) error {
	flow, err := h.services.Flows.Get(ctx, workspace, name)
	if err != nil {
		return err
	}
	if flow.Draft == nil {
		return errEmployeeRequired
	}
	return h.validateFlowAssignments(ctx, workspace, name, flow.Draft.Spec)
}

func (h *Handler) validateStagePublication(ctx context.Context, workspace, name string) error {
	spec, err := h.stageSpec(ctx, workspace, name)
	if err != nil {
		return err
	}
	if spec == nil {
		return errEmployeeRequired
	}
	return h.validateStageAssignment(ctx, workspace, name, *spec)
}

// 新模板引用只提供调用元数据；Agent 执行配置由其授权 Employee 唯一决定。
func templateExecutionEmpty(node flowspec.WorkNode) bool {
	node.Employee = &flowspec.EmployeeReference{ID: "template-source"}
	return node.EmployeeID == "" && flowspec.ValidEmployeeSource(node)
}
