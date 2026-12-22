package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func (s *Service) saveDefinition(ctx context.Context, p iam.Principal, def automation.Definition, expected uint64, sourceDigest string, validate func(automation.Definition) error) (automation.Definition, error) {
	if !allowed(p, def.WorkspaceID, true) {
		return automation.Definition{}, ErrForbidden
	}
	if err := s.validateAuthoringVersion(def); err != nil {
		return automation.Definition{}, err
	}
	def, err := s.conversionDefinition(ctx, def, expected, sourceDigest, true)
	if err != nil {
		return automation.Definition{}, err
	}
	if err := validate(def); err != nil {
		return automation.Definition{}, err
	}
	if s.Store == nil {
		return automation.Definition{}, ErrUnavailable
	}
	def.RunAs = p.SubjectID
	if err := s.checkAuthoringAssignments(ctx, p, def); err != nil {
		return automation.Definition{}, err
	}
	def.RunAs, def.UpdatedBy, def.Revision, def.UpdatedAt = p.SubjectID, p.SubjectID, expected+1, time.Now().UTC()
	createdBy, err := s.resolveCreatedBy(ctx, def, expected, p.SubjectID)
	if err != nil {
		return automation.Definition{}, err
	}
	def.CreatedBy = createdBy
	def = clearAgentExecution(def)
	def.Notifications = cloneNotificationRules(def.Notifications)
	return s.Store.SaveDefinition(ctx, def, expected)
}

func (s *Service) resolveCreatedBy(ctx context.Context, def automation.Definition, expected uint64, actor string) (string, error) {
	if expected == 0 {
		return actor, nil
	}
	existing, err := s.Store.GetDefinition(ctx, def.WorkspaceID, def.ID)
	if errors.Is(err, ErrNotFound) {
		return actor, nil
	}
	if err != nil {
		return "", err
	}
	return existing.CreatedBy, nil
}

// 编辑中间态只校验持久化边界，未完成的引用和配置由最终保存的运行准入检查。
func validateEditingDefinition(def automation.Definition) error {
	if strings.TrimSpace(def.ID) == "" || len(def.ID) > 100 || len(def.Name) > 200 || len(def.Graph.WorkNodes) > 64 {
		return ErrInvalid
	}
	if !validEditingNodeIDs(def.Graph.WorkNodes) {
		return ErrInvalid
	}
	if raw, err := json.Marshal(def); err != nil || len(raw) > 2<<20 {
		return ErrInvalid
	}
	return nil
}

func validEditingNodeIDs(nodes []automation.Node) bool {
	seen := make(map[string]bool, len(nodes))
	for _, node := range nodes {
		if strings.TrimSpace(node.ID) == "" || len(node.ID) > 100 || seen[node.ID] {
			return false
		}
		seen[node.ID] = true
	}
	return true
}

// checkAuthoringAssignments 保留旧绑定；新建或换绑必须由当前主体选择授权 Employee。
func (s *Service) checkAuthoringAssignments(ctx context.Context, p iam.Principal, def automation.Definition) error {
	if s.Store == nil {
		return ErrUnavailable
	}
	if def.AuthoringVersion == automation.ManagedAgentAuthoring {
		locks, err := s.publishedLocks(ctx, def)
		if err != nil {
			return err
		}
		_, err = s.resolveManagedBindings(ctx, p, def, locks)
		return err
	}
	prior, err := s.Store.GetDefinition(ctx, def.WorkspaceID, def.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	old := map[string]*automation.AgentReference{}
	for _, node := range prior.Graph.WorkNodes {
		old[node.ID] = node.AgentRef
	}
	for _, node := range def.Graph.WorkNodes {
		if err = s.checkAuthoringReference(ctx, p, def.WorkspaceID, node, old[node.ID], prior.RunAs); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) checkAuthoringReference(ctx context.Context, p iam.Principal, workspace string, node automation.Node, prior *automation.AgentReference, owner string) error {
	ref := node.AgentRef
	if ref == nil {
		return nil
	}
	if !validAgentReference(ref) {
		return ErrInvalid
	}
	unchanged := prior != nil && *prior == *ref
	if ref.EmployeeID == "" {
		if !unchanged {
			return ErrInvalid
		}
		return nil
	}
	if unchanged && owner == p.SubjectID {
		return nil
	}
	if s.Agents == nil {
		return ErrUnavailable
	}
	_, err := s.Agents.Resolve(ctx, p, workspace, *ref, node.RuntimeOverride)
	return err
}

func (s *Service) checkManagedConversion(ctx context.Context, p iam.Principal, def automation.Definition) error {
	if def.AuthoringVersion != automation.ManagedAgentAuthoring {
		return nil
	}
	if s.Store == nil {
		return ErrUnavailable
	}
	prior, err := s.Store.LatestRevision(ctx, def.WorkspaceID, def.ID)
	if errors.Is(err, ErrNotFound) || (err == nil && prior.Schema == "") {
		return nil
	}
	if err != nil {
		return err
	}
	if prior.Schema == automation.ManagedAgentVersion {
		return nil
	}
	if prior.Definition.RunAs != p.SubjectID {
		return managedRefusal("managed_agent_conversion_requires_executor", "", ErrForbidden)
	}
	return s.checkConversionRoutes(ctx, prior.Definition)
}

func manualFlowTrigger(def automation.Definition) bool {
	return (def.Trigger == nil || def.Trigger.Kind == automation.TriggerManual) && def.Activation != "event"
}

func (s *Service) checkConversionRoutes(ctx context.Context, def automation.Definition) error {
	if !manualFlowTrigger(def) {
		return managedRefusal("managed_agent_conversion_requires_route_cutover", "", ErrConflict)
	}
	if s.Events == nil {
		return nil
	}
	bound, err := hasAutomaticFlowRoutes(ctx, s.Events.Store.Pool, def.WorkspaceID, def.ID)
	if err != nil {
		return err
	}
	if bound {
		return managedRefusal("managed_agent_conversion_requires_route_cutover", "", ErrConflict)
	}
	return nil
}

type FlowConversionPreview struct {
	SourceRevision          uint64                `json:"sourceRevision"`
	SourceDigest            string                `json:"sourceDigest"`
	Candidate               automation.Definition `json:"candidate"`
	ActivationBlockedReason string                `json:"activationBlockedReason,omitempty"`
	ReviewNodes             []string              `json:"reviewNodes,omitempty"`
}

type conversionArchive interface {
	GetArchivedDraft(context.Context, string, string, uint64) (automation.Definition, error)
}

func (s *Service) GetFlowConversionPreview(ctx context.Context, p iam.Principal, workspace, id string, sourceRevision uint64) (FlowRecord, error) {
	if !allowed(p, workspace, true) {
		return FlowRecord{}, ErrForbidden
	}
	flow, err := s.GetFlow(ctx, p, workspace, id)
	if err != nil {
		return FlowRecord{}, err
	}
	source := flow.Definition
	if sourceRevision != 0 {
		archive, ok := s.Store.(conversionArchive)
		if !ok {
			return FlowRecord{}, ErrUnavailable
		}
		source, err = archive.GetArchivedDraft(ctx, workspace, id, sourceRevision)
		if err != nil {
			return FlowRecord{}, err
		}
	}
	if source.AuthoringVersion != 0 {
		return flow, nil
	}
	preview := conversionPreview(source)
	preview.ActivationBlockedReason, err = s.conversionReason(ctx, p, preview.Candidate)
	if err != nil {
		return FlowRecord{}, err
	}
	flow.ConversionPreview = &preview
	return flow, nil
}

func (s *Service) conversionReason(ctx context.Context, p iam.Principal, candidate automation.Definition) (string, error) {
	err := s.checkManagedConversion(ctx, p, candidate)
	if refusal, ok := errors.AsType[*ManagedAgentError](err); ok {
		return refusal.Code, nil
	}
	return "", err
}

func conversionPreview(source automation.Definition) FlowConversionPreview {
	candidate := source
	candidate.AuthoringVersion = automation.ManagedAgentAuthoring
	candidate.Graph.WorkNodes = slices.Clone(source.Graph.WorkNodes)
	review := []string{}
	for idx, node := range candidate.Graph.WorkNodes {
		clean, needsReview := convertedNode(node)
		candidate.Graph.WorkNodes[idx] = clean
		if needsReview {
			review = append(review, node.ID)
		}
	}
	return FlowConversionPreview{SourceRevision: source.Revision, SourceDigest: hashValue(source), Candidate: candidate, ReviewNodes: review}
}

func convertedNode(node automation.Node) (automation.Node, bool) {
	environment := make([]automation.EnvironmentVariable, 0, len(node.Environment))
	for _, variable := range node.Environment {
		if variable.ValueFromSystemEnv == "" {
			environment = append(environment, variable)
		}
	}
	review := strings.TrimSpace(node.Task) == "" || len(environment) != len(node.Environment)
	return automation.Node{
		ID: node.ID, Name: node.Name, Task: node.Task, Inputs: node.Inputs, Outputs: node.Outputs,
		Timeout: node.Timeout, Retries: node.Retries, Environment: environment, EnvironmentID: node.EnvironmentID,
		LarkConnectionID: node.LarkConnectionID,
	}, review
}

func (s *Service) conversionDefinition(ctx context.Context, requested automation.Definition, expected uint64, sourceDigest string, draft bool) (automation.Definition, error) {
	if requested.AuthoringVersion != automation.ManagedAgentAuthoring || expected == 0 {
		if sourceDigest != "" {
			return automation.Definition{}, ErrInvalid
		}
		return requested, nil
	}
	if s.Store == nil {
		return automation.Definition{}, ErrUnavailable
	}
	source, err := s.Store.GetDefinition(ctx, requested.WorkspaceID, requested.ID)
	if err != nil {
		return automation.Definition{}, err
	}
	if source.Revision != expected {
		return automation.Definition{}, ErrConflict
	}
	if source.AuthoringVersion != 0 {
		if sourceDigest != "" {
			return automation.Definition{}, ErrConflict
		}
		return requested, nil
	}
	return applyConversionPreview(source, requested, sourceDigest, draft)
}

func applyConversionPreview(source, requested automation.Definition, sourceDigest string, draft bool) (automation.Definition, error) {
	if sourceDigest == "" {
		return automation.Definition{}, managedRefusal("managed_agent_conversion_preview_required", "", ErrInvalid)
	}
	preview := conversionPreview(source)
	if preview.SourceDigest != sourceDigest {
		return automation.Definition{}, ErrConflict
	}
	if !draft && len(preview.ReviewNodes) > 0 {
		return automation.Definition{}, managedRefusal("managed_agent_conversion_review_required", preview.ReviewNodes[0], ErrConflict)
	}
	if len(requested.Graph.WorkNodes) != len(preview.Candidate.Graph.WorkNodes) || !validEditingNodeIDs(requested.Graph.WorkNodes) {
		return automation.Definition{}, ErrInvalid
	}
	bindings := map[string]*automation.ManagedAgentReference{}
	for _, node := range requested.Graph.WorkNodes {
		bindings[node.ID] = node.ManagedAgentRef
	}
	for i, node := range preview.Candidate.Graph.WorkNodes {
		ref, exists := bindings[node.ID]
		if !exists {
			return automation.Definition{}, ErrInvalid
		}
		preview.Candidate.Graph.WorkNodes[i].ManagedAgentRef = ref
	}
	return preview.Candidate, nil
}

type archivedDraftRestoreStore interface {
	conversionArchive
	restoreArchivedDraft(context.Context, flowRestoreRequest, automation.Definition) (automation.Definition, error)
}

func (s *Service) RestoreFlowDraft(ctx context.Context, p iam.Principal, workspace, id string, expected, source uint64, key string) (FlowRecord, error) {
	if !allowed(p, workspace, true) {
		return FlowRecord{}, ErrForbidden
	}
	q := flowRestoreRequest{workspace: workspace, definition: id, actor: p.SubjectID, key: key, kind: "draft", expected: expected, source: source}
	if !q.valid() {
		return FlowRecord{}, ErrInvalid
	}
	store, ok := s.Store.(archivedDraftRestoreStore)
	if !ok {
		return FlowRecord{}, ErrUnavailable
	}
	draft, err := store.GetArchivedDraft(ctx, workspace, id, source)
	if err != nil {
		return FlowRecord{}, err
	}
	if draft.RunAs != p.SubjectID && !p.CanManageWorkspace(workspace) {
		return FlowRecord{}, ErrForbidden
	}
	draft, err = store.restoreArchivedDraft(ctx, q, draft)
	if err != nil {
		return FlowRecord{}, err
	}
	flow := FlowRecord{Definition: clearAgentExecution(draft)}
	if s.Lifecycle == nil {
		return flow, nil
	}
	current, err := s.Lifecycle.GetFlow(ctx, workspace, id)
	if err != nil {
		return FlowRecord{}, err
	}
	flow.Paused, flow.PublishedRevision = current.Paused, current.PublishedRevision
	return flow, nil
}
