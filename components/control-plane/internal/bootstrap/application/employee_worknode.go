package application

import (
	"context"
	"errors"
	"fmt"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	employeehttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/employee"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

type resolvedEmployeeWorkNode struct {
	employeehttp.WorkNodeDefinition
	model           workspaceagent.ModelLock
	mcpToolPolicies map[string]map[string]string
}

type employeeWorkNodeResolver struct {
	learning interface {
		Recall(context.Context, identity.Principal, employee.ExperienceQuery, string) ([]employee.Experience, error)
	}
	directory interface {
		Get(context.Context, identity.Principal, string, employee.ExecutionScope) (employee.View, error)
		PrepareExecution(context.Context, identity.Principal, string, employee.ExecutionScope) (employee.View, error)
	}
	roles interface {
		PublishedManagedRelease(context.Context, identity.Principal, string, string, string) (collaboration.AgentLock, error)
	}
	profiles interface {
		ResolveRoleProfile(context.Context, collaborationrun.ProfileQuery) (collaborationrun.ProfileResolution, error)
	}
	models interface {
		LockModel(context.Context, workspaceagent.ModelRef, string) (workspaceagent.ModelLock, error)
		LockModelExecution(context.Context, *workspaceagent.ModelRef) (workspaceagent.ModelExecution, error)
		LockPersonal(context.Context, string) (workspaceagent.ModelLock, error)
	}
}

func (a *employeeWorkNodeResolver) definition(ctx context.Context, p identity.Principal, ws, id string) (employeehttp.WorkNodeDefinition, error) {
	resolved, err := a.resolve(ctx, p, employee.ExecutionScope{WorkspaceID: ws}, id, false, "")
	return resolved.WorkNodeDefinition, err
}

func (a *employeeWorkNodeResolver) available() bool {
	return a != nil && a.directory != nil && a.roles != nil && a.profiles != nil && a.models != nil
}

func (a *employeeWorkNodeResolver) admit(ctx context.Context, p identity.Principal, scope employee.ExecutionScope, id string, prepare bool) (employee.View, error) {
	if !a.available() {
		return employee.View{}, employee.ErrUnavailable
	}
	if p.SubjectID == "" || p.IsService() || !p.CanAccessWorkspace(scope.WorkspaceID) {
		return employee.View{}, employee.ErrForbidden
	}
	read := a.directory.Get
	if prepare {
		read = a.directory.PrepareExecution
	}
	v, err := read(ctx, p, id, scope)
	if err != nil {
		return employee.View{}, err
	}
	if !usableWorkNodeEmployee(v, p.SubjectID) {
		return employee.View{}, employee.ErrNotReady
	}
	return v, nil
}

func usableWorkNodeEmployee(v employee.View, owner string) bool {
	return v.OwnerUserID == owner && v.Kind == employee.Professional && v.Lifecycle == employee.Active && v.Readiness.State == employee.Ready && v.Configuration != nil
}

func (a *employeeWorkNodeResolver) resolve(ctx context.Context, p identity.Principal, scope employee.ExecutionScope, id string, prepare bool, objective string) (resolvedEmployeeWorkNode, error) {
	v, err := a.admit(ctx, p, scope, id, prepare)
	if err != nil {
		return resolvedEmployeeWorkNode{}, err
	}
	lock, err := a.roles.PublishedManagedRelease(ctx, p, scope.WorkspaceID, v.ExecutionReference().AssetID, v.ExecutionReference().ReleaseID)
	if err != nil {
		return resolvedEmployeeWorkNode{}, employeeRoleError(err)
	}
	if !workNodeRoleMatches(lock, v.ExecutionReference()) {
		return resolvedEmployeeWorkNode{}, employee.ErrRevisionConflict
	}
	profile, err := a.profile(ctx, p, scope, v)
	if err != nil {
		return resolvedEmployeeWorkNode{}, err
	}
	model, runtime, err := a.model(llmgateway.WithWorkspaceModelScope(identity.WithPrincipal(ctx, p), scope.WorkspaceID), lock.ManagedRole)
	if err != nil {
		return resolvedEmployeeWorkNode{}, err
	}
	spec, err := employeeEmbeddedSpec(v.DisplayName, lock.ManagedRole, profile, model, runtime)
	if err != nil {
		return resolvedEmployeeWorkNode{}, err
	}
	if err := a.appendExperience(ctx, p, scope, v.EmployeeID, prepare, objective, &spec); err != nil {
		return resolvedEmployeeWorkNode{}, err
	}
	current, err := a.directory.Get(ctx, p, id, scope)
	if err != nil {
		return resolvedEmployeeWorkNode{}, err
	}
	if !unchangedWorkNodeEmployee(v, current) {
		return resolvedEmployeeWorkNode{}, employee.ErrRevisionConflict
	}
	return resolvedEmployeeWorkNode{WorkNodeDefinition: employeehttp.WorkNodeDefinition{EmployeeID: v.EmployeeID, DisplayName: v.DisplayName, Spec: spec}, model: model, mcpToolPolicies: mcpassetpolicy.CloneBindings(v.Configuration.MCPToolPolicies)}, nil
}

func (a *employeeWorkNodeResolver) appendExperience(ctx context.Context, p identity.Principal, scope employee.ExecutionScope, id string, prepare bool, objective string, spec *stageregistry.Spec) error {
	if !prepare || a.learning == nil {
		return nil
	}
	entries, err := a.learning.Recall(ctx, p, employee.ExperienceQuery{EmployeeID: id, ExecutionScope: scope, State: "active"}, objective)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		spec.Prompt += fmt.Sprintf("\n\n员工经验（%s，版本 %d）：%s\n%s", entry.ID, entry.Revision, entry.Title, entry.Content)
	}
	return nil
}

func workNodeRoleMatches(lock collaboration.AgentLock, ref employee.ExecutionReference) bool {
	return lock.ManagedRole != nil && lock.AssetID == ref.AssetID && lock.ReleaseID == ref.ReleaseID && lock.ReleaseVersion == ref.Version && lock.ReleaseDigest == ref.Digest
}

func unchangedWorkNodeEmployee(before, after employee.View) bool {
	if !usableWorkNodeEmployee(after, before.OwnerUserID) {
		return false
	}
	return before.Revision == after.Revision && before.ExecutionReference() == after.ExecutionReference() && before.Readiness.ProfileRevision == after.Readiness.ProfileRevision && before.Readiness.CapabilityRevision == after.Readiness.CapabilityRevision
}

func (a *employeeWorkNodeResolver) profile(ctx context.Context, p identity.Principal, scope employee.ExecutionScope, v employee.View) (collaborationrun.RoleUseProfile, error) {
	resolved, err := a.profiles.ResolveRoleProfile(ctx, collaborationrun.ProfileQuery{EmployeeID: v.EmployeeID, OwnerUserID: p.SubjectID, WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, AgentID: v.ExecutionReference().AssetID})
	if err != nil {
		return collaborationrun.RoleUseProfile{}, err
	}
	profile := resolved.Profile
	if profile.OwnerUserID != "" && (profile.OwnerUserID != v.OwnerUserID || profile.EmployeeID != v.EmployeeID) {
		return collaborationrun.RoleUseProfile{}, employee.ErrNotReady
	}
	if profile.ConnectionRef != "" {
		return collaborationrun.RoleUseProfile{}, employee.ErrNotReady
	}
	profile.CapabilityRefs = []collaborationrun.CapabilityRef{}
	for _, ref := range v.Configuration.Capabilities {
		profile.CapabilityRefs = append(profile.CapabilityRefs, collaborationrun.CapabilityRef{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID})
	}
	return profile, nil
}

func (a *employeeWorkNodeResolver) model(ctx context.Context, role *assetlibrary.ManagedRoleSpec) (workspaceagent.ModelLock, string, error) {
	var lock workspaceagent.ModelLock
	var runtime string
	var err error
	switch {
	case role.DefaultModel != nil:
		var execution workspaceagent.ModelExecution
		execution, err = a.models.LockModelExecution(ctx, &workspaceagent.ModelRef{GatewayID: role.DefaultModel.GatewayID, Model: role.DefaultModel.Model})
		lock, runtime = execution.Model, execution.RuntimeID
	default:
		lock, err = a.models.LockPersonal(ctx, "")
	}
	if err != nil {
		if errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
			return lock, "", employee.ErrPersonalCredentialRequired
		}
		return lock, "", fmt.Errorf("%w: employee model unavailable", employee.ErrNotReady)
	}
	if runtime == "" {
		descriptor, ok := agentruntime.Default(string(lock.Protocol))
		if !ok {
			return lock, "", employee.ErrNotReady
		}
		runtime = descriptor.RuntimeID
	}
	return lock, runtime, nil
}

func employeeEmbeddedSpec(name string, role *assetlibrary.ManagedRoleSpec, profile collaborationrun.RoleUseProfile, model workspaceagent.ModelLock, runtime string) (stageregistry.Spec, error) {
	spec := stageregistry.Spec{Title: name, Description: role.Description, Prompt: role.Instructions, Model: model.GatewayID + "/" + model.LogicalModel, UnitGate: "flow-defined", Skills: []string{}, MCP: []string{}, Subagents: []stageregistry.SubagentSpec{}}
	spec.AgentRuntime.Name = runtime
	for _, ref := range profile.CapabilityRefs {
		value := ref.Name + "@" + ref.Version
		switch ref.Kind {
		case "skill":
			spec.Skills = append(spec.Skills, value)
		case "mcp":
			if ref.AssetID != "" {
				value = ref.AssetID + "@" + ref.Version
			}
			spec.MCP = append(spec.MCP, value)
		default:
			return stageregistry.Spec{}, employee.ErrNotReady
		}
	}
	if err := stageregistry.ValidateSpec(spec); err != nil {
		return stageregistry.Spec{}, employee.ErrNotReady
	}
	return spec, nil
}

func (a *employeeWorkNodeResolver) freeze(ctx context.Context, p identity.Principal, request remotetask.CreateRequest, nodes []flowspec.WorkNode) ([]flowspec.WorkNode, error) {
	result := append([]flowspec.WorkNode(nil), nodes...)
	for i, node := range result {
		if node.EmployeeID != "" || len(node.EmployeeMCPToolPolicies) != 0 {
			return nil, employee.ErrInvalid
		}
		if node.Employee == nil {
			continue
		}
		if !flowspec.ValidEmployeeSource(node) {
			return nil, fmt.Errorf("%w: employee node %s has local execution overrides", employee.ErrInvalid, node.ID)
		}
		resolved, err := a.resolve(ctx, p, employee.ExecutionScope{WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID}, node.Employee.ID, true, request.Title+"\n"+node.Title)
		if err != nil {
			return nil, fmt.Errorf("resolve worknode %s employee: %w", node.ID, err)
		}
		if err := a.sameTaskModel(llmgateway.WithWorkspaceModelScope(identity.WithPrincipal(ctx, p), request.WorkspaceID), request, resolved.model); err != nil {
			return nil, fmt.Errorf("worknode %s: %w", node.ID, err)
		}
		spec := resolved.Spec
		node.EmployeeID = node.Employee.ID
		node.Employee = nil
		node.Prompt, node.Model, node.AgentRuntime = spec.Prompt, resolved.model.LogicalModel, spec.AgentRuntime
		node.Skills, node.MCP, node.MCPAllowedTools = spec.Skills, spec.MCP, spec.MCPAllowedTools
		node.EmployeeMCPToolPolicies = resolved.mcpToolPolicies
		result[i] = node
	}
	return result, nil
}

func (a *employeeWorkNodeResolver) sameTaskModel(ctx context.Context, request remotetask.CreateRequest, selected workspaceagent.ModelLock) error {
	var task workspaceagent.ModelLock
	var err error
	if request.ModelRef.GatewayID == "" && request.ModelRef.Model == "" {
		task, err = a.models.LockPersonal(ctx, "")
	} else {
		task, err = a.models.LockModel(ctx, workspaceagent.ModelRef{GatewayID: request.ModelRef.GatewayID, Model: request.ModelRef.Model}, "")
	}
	if err != nil {
		return err
	}
	if !sameWorkNodeModel(task, selected) {
		return fmt.Errorf("%w: employee model differs from Task model; per-node gateways are not supported", employee.ErrNotReady)
	}
	return validateEmployeeTaskSnapshot(request, selected)
}

func normalizeTaskModelReferences(nodes []flowspec.WorkNode, request remotetask.CreateRequest, modelProfile string) {
	if request.ModelRef.GatewayID == "" || request.ModelRef.Model == "" {
		return
	}
	reference := request.ModelRef.GatewayID + "/" + request.ModelRef.Model
	for i := range nodes {
		if nodes[i].Model == reference {
			nodes[i].Model = modelProfile
		}
	}
}

func validateEmployeeTaskSnapshot(request remotetask.CreateRequest, lock workspaceagent.ModelLock) error {
	if request.ExecutionCapabilities == nil {
		return nil
	}
	model := llmgateway.ResolvedModel{GatewayID: lock.GatewayID, GatewayRevision: lock.GatewayRevision, CredentialRevision: lock.CredentialRevision, Model: lock.LogicalModel, ProviderID: lock.ProviderID, ModelID: lock.ModelID, Protocol: runnerv1.ModelProtocol(lock.Protocol), SupportedProtocols: request.PlanningModelProtocols}
	if request.ExecutionCapabilities.Profile.Revision != remotetask.CloudExecutionProfileRevision(model, request.Runtime) {
		return fmt.Errorf("%w: employee model changed since Task capability freeze", employee.ErrRevisionConflict)
	}
	return nil
}

func sameWorkNodeModel(task, selected workspaceagent.ModelLock) bool {
	return task.GatewayID == selected.GatewayID && task.LogicalModel == selected.LogicalModel && task.ModelID == selected.ModelID && task.Protocol == selected.Protocol && task.GatewayRevision == selected.GatewayRevision && task.CredentialRevision == selected.CredentialRevision && task.CredentialUserID == selected.CredentialUserID && task.CredentialWorkspaceID == selected.CredentialWorkspaceID
}
