package autopilot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

var (
	ErrReleaseUnavailable = errors.New("managed agent version unavailable for automation")
	ErrReleaseChanged     = errors.New("managed agent publish preview changed")
	ErrIdempotencyKey     = errors.New("managed agent idempotency key conflict")
)

const publishedExecutionSchema = "autopilot.execution/v1"

type PublishedExecutionSpec struct {
	Schema          string                  `json:"schema"`
	ModelRef        string                  `json:"modelRef"`
	GatewayID       string                  `json:"gatewayId"`
	Model           string                  `json:"model"`
	ProviderModelID string                  `json:"providerModelId"`
	Runtime         string                  `json:"runtime"`
	Protocol        string                  `json:"protocol"`
	Instructions    string                  `json:"instructions"`
	Capabilities    []automation.Capability `json:"capabilities,omitempty"`
	MCPBindings     []PublishedMCPBinding   `json:"mcpBindings,omitempty"`
	EnvironmentID   string                  `json:"environmentId,omitempty"`
	ImageTemplateID string                  `json:"imageTemplateId,omitempty"`
	ImageDigest     string                  `json:"imageDigest,omitempty"`
	WorkspaceID     string                  `json:"-"`
	AgentID         string                  `json:"-"`
	Version         int                     `json:"-"`
	ExecutionDigest string                  `json:"-"`
}

type PublishPreview struct {
	DraftRevision        uint64   `json:"draftRevision"`
	PreviewDigest        string   `json:"previewDigest"`
	Model                string   `json:"model,omitempty"`
	Runtime              string   `json:"runtime,omitempty"`
	EnvironmentID        string   `json:"environmentId,omitempty"`
	ImageDigest          string   `json:"imageDigest,omitempty"`
	AutomationAvailable  bool     `json:"automationAvailable"`
	InteractionAvailable bool     `json:"interactionAvailable"`
	Blockers             []string `json:"blockers"`
}

type PublishInput struct {
	ExpectedDraftRevision uint64
	PreviewDigest         string
	IdempotencyKey        string
}

type publicationCommand struct {
	WorkspaceID   string
	AgentID       string
	ActorID       string
	Key           string
	RequestDigest string
}

func publicationDigest(value any) string {
	sum := sha256.Sum256(mustJSON(value))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (s *Service) PreviewAgentRelease(ctx context.Context, p iam.Principal, workspaceID, agentID string) (PublishPreview, error) {
	if err := s.requireAgentAccess(p, workspaceID, true); err != nil {
		return PublishPreview{}, err
	}
	draft, err := s.Store.GetAgent(ctx, workspaceID, agentID)
	if err != nil {
		return PublishPreview{}, err
	}
	preview, _, err := s.buildReleasePreview(ctx, p, draft)
	return preview, err
}

func (s *Service) PublishAgentRelease(ctx context.Context, p iam.Principal, workspaceID, agentID string, input PublishInput) (ManagedAgentVersion, error) {
	if err := s.requireAgentAccess(p, workspaceID, true); err != nil {
		return ManagedAgentVersion{}, err
	}
	cmd, err := makePublicationCommand(p.SubjectID, workspaceID, agentID, input)
	if err != nil {
		return ManagedAgentVersion{}, err
	}
	ver, err := s.Store.findPublication(ctx, cmd)
	if !errors.Is(err, ErrNotFound) {
		return ver, err
	}
	draft, err := s.Store.GetAgent(ctx, workspaceID, agentID)
	if err != nil {
		return ManagedAgentVersion{}, err
	}
	if draft.Revision != input.ExpectedDraftRevision {
		if replay, replayErr := s.Store.findPublication(ctx, cmd); !errors.Is(replayErr, ErrNotFound) {
			return replay, replayErr
		}
		return ManagedAgentVersion{}, ErrReleaseChanged
	}
	return s.commitPublication(ctx, p, cmd, draft, input.PreviewDigest)
}

func makePublicationCommand(actorID, workspaceID, agentID string, input PublishInput) (publicationCommand, error) {
	key := strings.TrimSpace(input.IdempotencyKey)
	if key == "" || len(key) > 200 || input.ExpectedDraftRevision == 0 || !validPublicationDigest(input.PreviewDigest) {
		return publicationCommand{}, ErrInvalid
	}
	return publicationCommand{WorkspaceID: workspaceID, AgentID: agentID, ActorID: actorID, Key: key, RequestDigest: publicationDigest(struct {
		AgentID       string
		Revision      uint64
		PreviewDigest string
	}{agentID, input.ExpectedDraftRevision, input.PreviewDigest})}, nil
}

func (s *Service) commitPublication(ctx context.Context, p iam.Principal, cmd publicationCommand, draft ManagedAgent, previewDigest string) (ManagedAgentVersion, error) {
	preview, spec, err := s.buildReleasePreview(ctx, p, draft)
	if err != nil {
		return ManagedAgentVersion{}, err
	}
	if preview.PreviewDigest != previewDigest {
		return ManagedAgentVersion{}, ErrReleaseChanged
	}
	if !preview.InteractionAvailable {
		return ManagedAgentVersion{}, fmt.Errorf("%w: %s", ErrInvalid, strings.Join(preview.Blockers, ", "))
	}
	candidate := ManagedAgentVersion{
		WorkspaceID: draft.WorkspaceID, AgentID: draft.ID, Snapshot: draft, PublishedBy: p.SubjectID, PublishedAt: s.now(),
		Digest: computeAgentDigest(draft), AutomationAvailable: preview.AutomationAvailable,
	}
	if preview.AutomationAvailable || len(spec.MCPBindings) > 0 {
		candidate.ExecutionSpec = &spec
		candidate.ExecutionDigest = publicationDigest(spec)
	}
	ver, err := s.Store.publishRelease(ctx, cmd, candidate)
	if err == nil && len(draft.Channels.IMBindings) > 0 {
		s.notifyIMChange()
	}
	return ver, err
}

func validPublicationDigest(digest string) bool {
	raw, ok := strings.CutPrefix(digest, "sha256:")
	if !ok || len(raw) != 64 {
		return false
	}
	_, err := hex.DecodeString(raw)
	return err == nil
}

func (s *Service) buildReleasePreview(ctx context.Context, p iam.Principal, draft ManagedAgent) (PublishPreview, PublishedExecutionSpec, error) {
	preview := PublishPreview{DraftRevision: draft.Revision, EnvironmentID: draft.EnvironmentID, Blockers: []string{}}
	spec := PublishedExecutionSpec{
		Schema: publishedExecutionSchema, ModelRef: strings.TrimSpace(draft.Model),
		Instructions: strings.TrimSpace(draft.Instructions), EnvironmentID: strings.TrimSpace(draft.EnvironmentID),
	}
	if err := s.previewLegacyInstructions(ctx, draft, &preview); err != nil {
		return PublishPreview{}, PublishedExecutionSpec{}, err
	}
	if err := s.previewReleaseCapabilities(ctx, p, draft, &preview, &spec); err != nil {
		return PublishPreview{}, PublishedExecutionSpec{}, err
	}
	if err := s.previewReleaseModel(ctx, draft.WorkspaceID, &preview, &spec); err != nil {
		return PublishPreview{}, PublishedExecutionSpec{}, err
	}
	if err := s.previewReleaseEnvironment(ctx, draft.WorkspaceID, &preview, &spec); err != nil {
		return PublishPreview{}, PublishedExecutionSpec{}, err
	}
	preview.Model, preview.Runtime, preview.ImageDigest = spec.ModelRef, spec.Runtime, spec.ImageDigest
	preview.AutomationAvailable = len(preview.Blockers) == 0
	preview.InteractionAvailable = true
	for _, blocker := range preview.Blockers {
		if blocker != "mcp_automation_unavailable" {
			preview.InteractionAvailable = false
			break
		}
	}
	preview.PreviewDigest = publicationDigest(struct {
		Revision uint64
		Spec     PublishedExecutionSpec
		Blockers []string
	}{draft.Revision, spec, preview.Blockers})
	return preview, spec, nil
}

func (s *Service) previewLegacyInstructions(ctx context.Context, draft ManagedAgent, preview *PublishPreview) error {
	if draft.PublishedVersion == nil || !usesLegacyResponsibility(draft) {
		return nil
	}
	previous, err := s.Store.GetVersion(ctx, draft.WorkspaceID, draft.ID, *draft.PublishedVersion)
	if err != nil {
		return err
	}
	if previous.ExecutionSpec == nil && usesLegacyResponsibility(previous.Snapshot) {
		preview.Blockers = append(preview.Blockers, "legacy_responsibility_requires_instruction_decision")
	}
	return nil
}

func usesLegacyResponsibility(draft ManagedAgent) bool {
	return strings.TrimSpace(draft.Instructions) == "" && strings.TrimSpace(draft.Responsibility) != ""
}

func hasOBOMCPBinding(bindings []MCPBinding) bool {
	for _, b := range bindings {
		if effectiveMCPCredentialMode(b.CredentialMode) == CredentialModeOBO {
			return true
		}
	}
	return false
}

func (s *Service) previewReleaseCapabilities(ctx context.Context, p iam.Principal, draft ManagedAgent, preview *PublishPreview, spec *PublishedExecutionSpec) error {
	if draft.SourceMode == SourceModeEmployee && draft.EmployeeSource == nil {
		preview.Blockers = append(preview.Blockers, "employee_source_import_required")
	}
	if len(draft.Knowledge) > 0 {
		preview.Blockers = append(preview.Blockers, "knowledge_execution_unavailable")
	}
	if err := s.previewReleaseSkills(ctx, p, draft, preview, spec); err != nil {
		return err
	}
	if len(draft.MCPBindings) == 0 {
		return nil
	}
	if hasOBOMCPBinding(draft.MCPBindings) {
		preview.Blockers = append(preview.Blockers, "mcp_automation_unavailable")
	}
	ctx = withSessionBotContext(ctx, sessionBotContext{agentID: draft.ID})
	if strings.TrimSpace(draft.EmployeeRefID) != "" {
		ctx = artifactruntime.WithEmployeeID(ctx, draft.EmployeeRefID)
	}
	bindings, err := s.lockPublishedMCP(ctx, p, draft.WorkspaceID, spec.EnvironmentID, draft.MCPBindings)
	if releaseResourceRejected(err) {
		blocker := "workspace_mcp_configuration_unavailable"
		var mcpErr mcpBlockerError
		if errors.As(err, &mcpErr) && mcpErr.code != "" {
			blocker = mcpErr.code
		}
		preview.Blockers = append(preview.Blockers, blocker)
		return nil
	}
	spec.MCPBindings = bindings
	return err
}

func (s *Service) previewReleaseSkills(ctx context.Context, p iam.Principal, draft ManagedAgent, preview *PublishPreview, spec *PublishedExecutionSpec) error {
	if len(draft.Skills) == 0 {
		return nil
	}
	skills, err := s.resolveDraftSkills(ctx, p, draft.WorkspaceID, draft.Skills)
	if releaseResourceRejected(err) {
		blocker := "workspace_skill_unavailable"
		var skillErr skillBlockerError
		if errors.As(err, &skillErr) && skillErr.code != "" {
			blocker = skillErr.code
		}
		preview.Blockers = append(preview.Blockers, blocker)
	} else if err != nil {
		return err
	}
	spec.Capabilities = skills
	if s.SignSkillDownloads == nil {
		preview.Blockers = append(preview.Blockers, "skill_downloads_unavailable")
	}
	return nil
}

func releaseResourceRejected(err error) bool {
	return errors.Is(err, ErrInvalid) || errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound)
}

func (s *Service) previewReleaseModel(ctx context.Context, workspaceID string, preview *PublishPreview, spec *PublishedExecutionSpec) error {
	gw, model, parseErr := automation.ParseModelKey(spec.ModelRef)
	if parseErr != nil {
		preview.Blockers = append(preview.Blockers, "exact_workspace_model_required")
	} else {
		spec.GatewayID, spec.Model = gw, model
		runtime, resolved, err := s.resolveExactPublishedModel(ctx, workspaceID, spec.ModelRef)
		if releaseResourceRejected(err) {
			preview.Blockers = append(preview.Blockers, "workspace_model_unavailable")
		} else if err != nil {
			return err
		} else {
			spec.Runtime, spec.Protocol, spec.ProviderModelID = runtime, resolved.Protocol, resolved.ModelID
		}
	}
	return nil
}

func (s *Service) previewReleaseEnvironment(ctx context.Context, workspaceID string, preview *PublishPreview, spec *PublishedExecutionSpec) error {
	if spec.EnvironmentID != "" {
		if s.ResolveEnvironmentImage == nil {
			return ErrUnavailable
		}
		tpl, digest, err := s.ResolveEnvironmentImage(ctx, workspaceID, spec.EnvironmentID)
		if releaseResourceRejected(err) {
			preview.Blockers = append(preview.Blockers, "workspace_environment_unavailable")
		} else if err != nil {
			return err
		} else {
			spec.ImageTemplateID, spec.ImageDigest = tpl, digest
		}
	}
	return nil
}

func (s *Service) resolveExactPublishedModel(ctx context.Context, workspaceID, ref string) (string, managed.ModelSpec, error) {
	if _, _, err := automation.ParseModelKey(ref); err != nil {
		return "", managed.ModelSpec{}, ErrInvalid
	}
	if s.ResolvePublishedModel == nil && s.ResolveSessionModel == nil {
		return "", managed.ModelSpec{}, ErrUnavailable
	}
	resolve := s.ResolvePublishedModel
	if resolve == nil {
		resolve = s.ResolveSessionModel
	}
	runtime, model, err := resolve(ctx, workspaceID, ref)
	if err != nil {
		return "", managed.ModelSpec{}, err
	}
	if strings.TrimSpace(runtime) == "" || strings.TrimSpace(model.Protocol) == "" || strings.TrimSpace(model.ModelID) == "" {
		return "", managed.ModelSpec{}, ErrInvalid
	}
	return runtime, model, nil
}

func (s *Service) resolveReleaseResources(ctx context.Context, workspaceID string, spec PublishedExecutionSpec) (managed.ModelSpec, error) {
	runtime, model, err := s.resolveExactPublishedModel(ctx, workspaceID, spec.ModelRef)
	if err != nil {
		return managed.ModelSpec{}, err
	}
	if runtime != spec.Runtime || model.Protocol != spec.Protocol || model.ModelID != spec.ProviderModelID {
		return managed.ModelSpec{}, ErrReleaseUnavailable
	}
	if spec.EnvironmentID != "" {
		if s.ResolveEnvironmentImage == nil {
			return managed.ModelSpec{}, ErrUnavailable
		}
		template, digest, err := s.ResolveEnvironmentImage(ctx, workspaceID, spec.EnvironmentID)
		if err != nil {
			return managed.ModelSpec{}, err
		}
		if template != spec.ImageTemplateID || digest != spec.ImageDigest {
			return managed.ModelSpec{}, ErrReleaseUnavailable
		}
	}
	return model, nil
}

func (s *Service) ResolvePublishedAgentVersion(ctx context.Context, p iam.Principal, workspaceID, agentID string, version int) (PublishedExecutionSpec, error) {
	return s.ResolvePublishedAgentVersionForUse(ctx, p, workspaceID, agentID, version, true)
}

func (s *Service) ResolvePublishedAgentVersionForUse(ctx context.Context, p iam.Principal, workspaceID, agentID string, version int, newBinding bool) (PublishedExecutionSpec, error) {
	if err := s.requireAgentAccess(p, workspaceID, false); err != nil {
		return PublishedExecutionSpec{}, err
	}
	if version < 1 || strings.TrimSpace(agentID) == "" {
		return PublishedExecutionSpec{}, ErrInvalid
	}
	ver, err := s.publishedVersionForUse(ctx, workspaceID, agentID, version, newBinding)
	if err != nil {
		return PublishedExecutionSpec{}, err
	}
	spec := *ver.ExecutionSpec
	if err := s.verifyPublishedVersionIntegrity(ctx, workspaceID, ver, spec); err != nil {
		return PublishedExecutionSpec{}, err
	}
	if err := s.verifyPublishedAgentCapabilities(ctx, p, workspaceID, ver, spec); err != nil {
		return PublishedExecutionSpec{}, err
	}
	spec.WorkspaceID, spec.AgentID, spec.Version, spec.ExecutionDigest = workspaceID, agentID, version, ver.ExecutionDigest
	return spec, nil
}

func (s *Service) verifyPublishedVersionIntegrity(ctx context.Context, workspaceID string, ver ManagedAgentVersion, spec PublishedExecutionSpec) error {
	if err := s.checkPublisherAuthority(ctx, workspaceID, ver.PublishedBy); err != nil {
		return err
	}
	if spec.Schema != publishedExecutionSchema || publicationDigest(spec) != ver.ExecutionDigest {
		return ErrReleaseUnavailable
	}
	_, err := s.resolveReleaseResources(ctx, workspaceID, spec)
	return err
}

func (s *Service) verifyPublishedAgentCapabilities(ctx context.Context, p iam.Principal, workspaceID string, ver ManagedAgentVersion, spec PublishedExecutionSpec) error {
	if err := s.verifySkillLocks(ctx, p, workspaceID, spec.Capabilities); err != nil {
		return err
	}
	if len(spec.MCPBindings) == 0 {
		return nil
	}
	for _, locked := range spec.MCPBindings {
		if effectiveMCPCredentialMode(locked.Binding.CredentialMode) == CredentialModeOBO {
			return ErrReleaseUnavailable
		}
	}
	if _, err := s.verifyMCPLocks(ctx, p, ver, spec.MCPBindings); err != nil {
		if releaseResourceRejected(err) {
			return ErrReleaseUnavailable
		}
		return err
	}
	return nil
}

func (s *Service) publishedVersionForUse(ctx context.Context, workspaceID, agentID string, version int, newBinding bool) (ManagedAgentVersion, error) {
	if _, err := s.Store.GetAgent(ctx, workspaceID, agentID); err != nil {
		return ManagedAgentVersion{}, err
	}
	ver, err := s.Store.GetVersion(ctx, workspaceID, agentID, version)
	if err != nil {
		return ManagedAgentVersion{}, err
	}
	if err := s.requireVersionAvailability(ctx, workspaceID, agentID, version, newBinding); err != nil {
		return ManagedAgentVersion{}, err
	}
	if !ver.AutomationAvailable || ver.ExecutionSpec == nil {
		return ManagedAgentVersion{}, ErrReleaseUnavailable
	}
	return ver, nil
}
