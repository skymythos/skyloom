package autopilot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

var ErrEmployeeSourceChanged = errors.New("employee_source_changed")

type EmployeeSource struct {
	EmployeeID          string `json:"employeeId"`
	Revision            uint64 `json:"revision"`
	ConfigurationDigest string `json:"configurationDigest"`
}

type EmployeeImportFields map[string]json.RawMessage

func (fields EmployeeImportFields) clone() *EmployeeImportFields {
	out := make(EmployeeImportFields, len(fields))
	for key, value := range fields {
		out[key] = bytes.Clone(value)
	}
	return &out
}

type EmployeeImportRequest struct {
	WorkspaceID           string `json:"workspaceId"`
	EmployeeID            string `json:"employeeId"`
	AgentID               string `json:"agentId,omitempty"`
	ExpectedDraftRevision uint64 `json:"expectedDraftRevision,omitempty"`
}

type ApplyEmployeeImportRequest struct {
	EmployeeImportRequest
	Revision            uint64   `json:"revision"`
	ConfigurationDigest string   `json:"configurationDigest"`
	Slug                string   `json:"slug,omitempty"`
	Fields              []string `json:"fields"`
}

type EmployeeFieldChange struct {
	Field    string          `json:"field"`
	Status   string          `json:"status"`
	Baseline json.RawMessage `json:"baseline,omitempty"`
	Current  json.RawMessage `json:"current,omitempty"`
	Incoming json.RawMessage `json:"incoming"`
}

type EmployeeUnavailableField struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

type EmployeeImportPreview struct {
	EmployeeSource
	Fields      []EmployeeFieldChange      `json:"fields"`
	Unavailable []EmployeeUnavailableField `json:"unavailable"`
}

func (s *Service) PreviewEmployeeImport(ctx context.Context, p iam.Principal, input EmployeeImportRequest) (EmployeeImportPreview, error) {
	preview, _, err := s.buildEmployeeImport(ctx, p, input)
	return preview, err
}

func (s *Service) ApplyEmployeeImport(ctx context.Context, p iam.Principal, input ApplyEmployeeImportRequest) (ManagedAgent, error) {
	if err := validateEmployeeImportApply(input); err != nil {
		return ManagedAgent{}, err
	}
	preview, existing, err := s.buildEmployeeImport(ctx, p, input.EmployeeImportRequest)
	if err != nil {
		return ManagedAgent{}, err
	}
	if input.Revision != preview.Revision || input.ConfigurationDigest != preview.ConfigurationDigest {
		return ManagedAgent{}, ErrEmployeeSourceChanged
	}
	agent := cloneManagedAgent(existing)
	agent.WorkspaceID = input.WorkspaceID
	if input.AgentID == "" {
		agent.Slug = strings.TrimSpace(input.Slug)

	}
	agent.EmployeeSource = &preview.EmployeeSource
	agent.EmployeeRefID = preview.EmployeeID
	agent.SourceMode = SourceModeEmployee
	if agent.ImportBaseline == nil {
		baseline := make(EmployeeImportFields)
		agent.ImportBaseline = &baseline
	}
	if err := applyEmployeeFields(&agent, preview.Fields, input.Fields); err != nil {
		return ManagedAgent{}, err
	}
	return s.saveAgent(ctx, p, agent, existing, input.ExpectedDraftRevision)
}

func validateEmployeeImportApply(input ApplyEmployeeImportRequest) error {
	if input.Revision == 0 || input.ConfigurationDigest == "" || len(input.Fields) == 0 {
		return ErrInvalid
	}
	if input.AgentID == "" && !slices.Contains(input.Fields, "name") {
		return fmt.Errorf("%w: select name for a new draft", ErrInvalid)
	}
	return nil
}

func applyEmployeeFields(agent *ManagedAgent, changes []EmployeeFieldChange, selected []string) error {
	available := make(EmployeeImportFields, len(changes))
	for _, field := range changes {
		available[field.Field] = field.Incoming
	}
	for _, name := range selected {
		incoming, ok := available[name]
		if !ok {
			return fmt.Errorf("%w: employee field %q unavailable or repeated", ErrInvalid, name)
		}
		delete(available, name)
		if err := json.Unmarshal(incoming, employeeFieldTarget(agent, name)); err != nil {
			return fmt.Errorf("%w: malformed employee field %q", ErrInvalid, name)
		}
		(*agent.ImportBaseline)[name] = bytes.Clone(incoming)
	}
	return nil
}

func employeeFieldTarget(agent *ManagedAgent, field string) any {
	switch field {
	case "name":
		return &agent.Name
	case "responsibility":
		return &agent.Responsibility
	case "instructions":
		return &agent.Instructions
	case "model":
		return &agent.Model
	case "skills":
		return &agent.Skills
	case "mcpBindings":
		return &agent.MCPBindings
	default:
		return nil
	}
}

func (s *Service) buildEmployeeImport(ctx context.Context, p iam.Principal, input EmployeeImportRequest) (EmployeeImportPreview, ManagedAgent, error) {
	existing, err := s.employeeImportDraft(ctx, p, input)
	if err != nil {
		return EmployeeImportPreview{}, ManagedAgent{}, err
	}
	value, err := s.LoadEmployeeSource(ctx, p, input.WorkspaceID, input.EmployeeID)
	if err != nil {
		return EmployeeImportPreview{}, ManagedAgent{}, mapEmployeeSourceError(err)
	}
	if value.Configuration == nil || value.EmployeeID != input.EmployeeID || value.Revision == 0 {
		return EmployeeImportPreview{}, ManagedAgent{}, ErrUnavailable
	}
	preview, err := s.transformEmployee(ctx, p, input.WorkspaceID, value, existing)
	return preview, existing, err
}

func (s *Service) validateEmployeeImport(p iam.Principal, input EmployeeImportRequest) error {
	if strings.TrimSpace(input.WorkspaceID) == "" || strings.TrimSpace(input.EmployeeID) == "" || (input.AgentID == "") != (input.ExpectedDraftRevision == 0) {
		return ErrInvalid
	}
	if err := s.requireAgentAccess(p, input.WorkspaceID, true); err != nil {
		return err
	}
	if s.LoadEmployeeSource == nil {
		return ErrUnavailable
	}
	return nil
}

func (s *Service) employeeImportDraft(ctx context.Context, p iam.Principal, input EmployeeImportRequest) (ManagedAgent, error) {
	if err := s.validateEmployeeImport(p, input); err != nil {
		return ManagedAgent{}, err
	}
	if input.AgentID == "" {
		return ManagedAgent{}, nil
	}
	draft, err := s.Store.GetAgent(ctx, input.WorkspaceID, input.AgentID)
	if err != nil {
		return ManagedAgent{}, err
	}
	if draft.Revision != input.ExpectedDraftRevision {
		return ManagedAgent{}, ErrConflict
	}
	if draft.EmployeeSource != nil && draft.EmployeeSource.EmployeeID != input.EmployeeID {
		return ManagedAgent{}, ErrConflict
	}
	return draft, nil
}

func mapEmployeeSourceError(err error) error {
	switch {
	case errors.Is(err, employee.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, employee.ErrForbidden), errors.Is(err, employee.ErrNotReady):
		return ErrForbidden
	default:
		return ErrUnavailable
	}
}

func (s *Service) transformEmployee(ctx context.Context, p iam.Principal, workspaceID string, value employee.Instance, draft ManagedAgent) (EmployeeImportPreview, error) {
	config := value.Configuration
	preview := EmployeeImportPreview{
		EmployeeSource: EmployeeSource{EmployeeID: value.EmployeeID, Revision: value.Revision, ConfigurationDigest: value.ExecutionReference().Digest},
		Fields:         []EmployeeFieldChange{},
		Unavailable:    []EmployeeUnavailableField{},
	}
	preview.addField(draft, "name", draft.Name, value.DisplayName)
	preview.addField(draft, "responsibility", draft.Responsibility, config.Responsibility)
	preview.addField(draft, "instructions", draft.Instructions, config.Instructions)
	if config.DefaultModel != nil && config.DefaultModel.GatewayID != "" && config.DefaultModel.Model != "" {
		ref := automation.ModelKey(config.DefaultModel.GatewayID, config.DefaultModel.Model)
		if _, _, err := s.resolveExactPublishedModel(ctx, workspaceID, ref); err == nil {
			preview.addField(draft, "model", draft.Model, ref)
		} else {
			preview.Unavailable = append(preview.Unavailable, EmployeeUnavailableField{Field: "model", Reason: "workspace_model_unavailable"})
		}
	} else {
		preview.Unavailable = append(preview.Unavailable, EmployeeUnavailableField{Field: "model", Reason: "workspace_model_selection_required"})
	}
	if err := s.importEmployeeCapabilitiesWithPolicies(ctx, p, workspaceID, config.Capabilities, config.MCPToolPolicies, draft, &preview); err != nil {
		return EmployeeImportPreview{}, err
	}
	return preview, nil
}

type collectedEmployeeImports struct {
	skillRefs         []string
	mcpBindings       []MCPBinding
	skillsUnavailable bool
	mcpsUnavailable   bool
}

func (s *Service) importEmployeeCapabilitiesWithPolicies(ctx context.Context, p iam.Principal, workspaceID string, refs []employee.CapabilityRef, toolPolicies map[string]map[string]string, draft ManagedAgent, preview *EmployeeImportPreview) error {
	collected, err := s.collectEmployeeImportCapabilities(ctx, p, workspaceID, refs, toolPolicies, preview)
	if err != nil {
		return err
	}
	applyImportedSkillsPreview(draft, preview, collected.skillRefs, collected.skillsUnavailable)
	applyImportedMCPsPreview(draft, preview, collected.mcpBindings, collected.mcpsUnavailable)
	return nil
}

func (s *Service) collectEmployeeImportCapabilities(ctx context.Context, p iam.Principal, workspaceID string, refs []employee.CapabilityRef, toolPolicies map[string]map[string]string, preview *EmployeeImportPreview) (collectedEmployeeImports, error) {
	out := collectedEmployeeImports{skillRefs: []string{}, mcpBindings: []MCPBinding{}}
	seenMCPs := map[string]bool{}
	for _, ref := range refs {
		if err := s.collectSingleEmployeeCapability(ctx, p, workspaceID, ref, toolPolicies, seenMCPs, preview, &out); err != nil {
			return collectedEmployeeImports{}, err
		}
	}
	return out, nil
}

func (s *Service) collectSingleEmployeeCapability(ctx context.Context, p iam.Principal, workspaceID string, ref employee.CapabilityRef, toolPolicies map[string]map[string]string, seenMCPs map[string]bool, preview *EmployeeImportPreview, out *collectedEmployeeImports) error {
	switch ref.Kind {
	case automation.CapabilitySkill:
		return s.collectEmployeeSkillCapability(ctx, p, workspaceID, ref, out)
	case automation.CapabilityMCP:
		return s.collectEmployeeMCPCapability(ctx, p, workspaceID, ref, toolPolicies, seenMCPs, out)
	default:
		preview.Unavailable = append(preview.Unavailable, EmployeeUnavailableField{Field: ref.Kind, Reason: "capability_import_unavailable"})
		return nil
	}
}

func (s *Service) collectEmployeeSkillCapability(ctx context.Context, p iam.Principal, workspaceID string, ref employee.CapabilityRef, out *collectedEmployeeImports) error {
	skill, err := s.resolveEmployeeImportSkill(ctx, p, workspaceID, ref)
	switch {
	case err == nil:
		out.skillRefs = append(out.skillRefs, skill)
		return nil
	case errors.Is(err, ErrUnavailable):
		return err
	default:
		out.skillsUnavailable = true
		return nil
	}
}

func (s *Service) collectEmployeeMCPCapability(ctx context.Context, p iam.Principal, workspaceID string, ref employee.CapabilityRef, toolPolicies map[string]map[string]string, seenMCPs map[string]bool, out *collectedEmployeeImports) error {
	binding, err := s.resolveEmployeeImportMCP(ctx, p, workspaceID, ref)
	switch {
	case err == nil:
		if len(toolPolicies) > 0 {
			if rawRules := toolPolicies[mcpassetpolicy.BindingKey(ref.AssetID, ref.Name, ref.Version)]; len(rawRules) > 0 {
				mapped := make(map[string]managed.ToolPolicy, len(rawRules))
				for toolName, decision := range rawRules {
					mapped[toolName] = managed.ToolPolicy(decision)
				}
				binding.ToolPolicies = mapped
			}
		}
		if !seenMCPs[binding.MCPID] {
			seenMCPs[binding.MCPID] = true
			out.mcpBindings = append(out.mcpBindings, binding)
		}
		return nil
	case errors.Is(err, ErrUnavailable):
		return err
	default:
		out.mcpsUnavailable = true
		return nil
	}
}

func hasImportBaselineField(draft ManagedAgent, field string) bool {
	return draft.ImportBaseline != nil && (*draft.ImportBaseline)[field] != nil
}

func applyImportedSkillsPreview(draft ManagedAgent, preview *EmployeeImportPreview, skillRefs []string, unavailable bool) {
	hasExisting := len(draft.Skills) > 0 || hasImportBaselineField(draft, "skills")
	if unavailable {
		preview.Unavailable = append(preview.Unavailable, EmployeeUnavailableField{Field: "skills", Reason: "workspace_skill_unavailable"})
	}
	if (!unavailable || !hasExisting) && (len(skillRefs) > 0 || hasExisting) {
		slices.Sort(skillRefs)
		preview.addField(draft, "skills", draft.Skills, slices.Compact(skillRefs))
	}
}

func applyImportedMCPsPreview(draft ManagedAgent, preview *EmployeeImportPreview, mcpBindings []MCPBinding, unavailable bool) {
	hasExisting := len(draft.MCPBindings) > 0 || hasImportBaselineField(draft, "mcpBindings")
	if unavailable {
		preview.Unavailable = append(preview.Unavailable, EmployeeUnavailableField{Field: "mcpBindings", Reason: "workspace_mcp_unavailable"})
	}
	if (!unavailable || !hasExisting) && (len(mcpBindings) > 0 || hasExisting) {
		slices.SortFunc(mcpBindings, func(a, b MCPBinding) int { return strings.Compare(a.MCPID, b.MCPID) })
		preview.addField(draft, "mcpBindings", draft.MCPBindings, mcpBindings)
	}
}

func (p *EmployeeImportPreview) addField(draft ManagedAgent, field string, current, incoming any) {
	change := EmployeeFieldChange{Field: field, Status: "available", Incoming: mustJSON(incoming)}
	if draft.ID != "" {
		change.Current = mustJSON(current)
	}
	if draft.ImportBaseline != nil {
		change.Baseline = (*draft.ImportBaseline)[field]
	}
	if bytes.Equal(change.Current, change.Incoming) {
		change.Status = "unchanged"
	} else if len(change.Baseline) != 0 {
		switch {
		case bytes.Equal(change.Current, change.Baseline):
			change.Status = "sourceChanged"
		case bytes.Equal(change.Incoming, change.Baseline):
			change.Status = "draftChanged"
		default:
			change.Status = "conflict"
		}
	}
	p.Fields = append(p.Fields, change)
}

func employeeImportSkillAssetIDs(workspaceID string, ref employee.CapabilityRef) []string {
	if id := strings.TrimSpace(ref.AssetID); id != "" {
		if strings.Contains(id, ":") {
			return []string{automation.RegistrySkillAssetID(id)}
		}
		return []string{id}
	}
	name := strings.TrimSpace(ref.Name)
	if name == "" {
		return nil
	}
	ids := make([]string, 0, 2)
	if ws := strings.TrimSpace(workspaceID); ws != "" {
		ids = append(ids, automation.RegistrySkillAssetID("workspace_private:"+ws+":skill:"+name))
	}
	return append(ids, automation.RegistrySkillAssetID("public:skill:"+name))
}
