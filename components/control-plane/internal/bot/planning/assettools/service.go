// Package planningasset exposes the read-only asset discovery seam used by
// intelligent workflow planning. It projects the existing Flow/WorkNode and
// Capability registries into one vocabulary without becoming a second asset
// authority. WorkNode is intentionally named WorkNode at this seam.
package planningasset

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/versioned"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	flowcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/catalog"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

var (
	ErrInvalidConfig  = errors.New("invalid planning asset discovery configuration")
	ErrInvalidRequest = errors.New("invalid planning asset discovery request")
	ErrForbidden      = errors.New("planning asset discovery forbidden")
	ErrNotFound       = errors.New("planning asset release not found")
	ErrDigestChanged  = errors.New("planning asset release digest changed")
)

type Kind string

const (
	KindFlow     Kind = "flow"
	KindWorkNode Kind = "worknode"
	KindSkill    Kind = "skill"
	KindMCP      Kind = "mcp"
)

type Scope string

const (
	ScopeWorkspace Scope = "workspace"
	ScopePublic    Scope = "public"
)

// Reference is the immutable selection returned by Search and accepted by
// Get. Floating tags never cross this interface.
type Reference struct {
	Kind    Kind   `json:"kind"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

type Summary struct {
	Reference   Reference `json:"reference"`
	Scope       Scope     `json:"scope"`
	WorkspaceID string    `json:"workspaceId,omitempty"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	Deprecated  bool      `json:"deprecated,omitempty"`
	Score       float64   `json:"score,omitempty"`
	Reasons     []string  `json:"reasons,omitempty"`
}

type Detail struct {
	Summary
	// KindLabel makes the product vocabulary explicit in generic JSON
	// projections: the underlying WorkNode registry is never exposed to callers.
	KindLabel string          `json:"kindLabel"`
	Content   json.RawMessage `json:"content"`
}

type SearchRequest struct {
	WorkspaceID string `json:"workspaceId"`
	Kind        Kind   `json:"kind"`
	Query       string `json:"query,omitempty"`
	Limit       int    `json:"limit,omitempty"`
}

type GetRequest struct {
	WorkspaceID string    `json:"workspaceId"`
	Reference   Reference `json:"reference"`
}

// FlowRegistry is the smallest read port needed to resolve each Flow's
// current latest tag. Mutating registry methods stay behind this module.
type FlowRegistry interface {
	ListPublished(context.Context, string) ([]flowregistry.Definition, error)
}

// WorkflowCatalog performs exact reads and resolves the execution projection
// of Flow and WorkNode releases using the existing workflow authority.
type WorkflowCatalog interface {
	GetFlowRelease(context.Context, string, flowplanner.ReleaseReference) (flowplanner.FlowRelease, error)
	ListWorkNodeReleases(context.Context, string) ([]flowplanner.WorkNodeCandidate, error)
	GetWorkNodeRelease(context.Context, string, flowplanner.ReleaseReference) (flowplanner.WorkNodeCandidate, error)
}

// CapabilityRegistry retains Principal-aware visibility and exact-resolution
// semantics for Skill and MCP assets.
type CapabilityRegistry interface {
	List(context.Context, identity.Principal, capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error)
	Resolve(context.Context, identity.Principal, capabilityregistry.ResolveRequest) (capabilityregistry.ResolveResult, error)
}

type Config struct {
	Flows        FlowRegistry
	Workflow     WorkflowCatalog
	Capabilities CapabilityRegistry
}

// Discovery is the complete caller-facing interface. The eventual eight model
// tools are typed adapters over these two methods, not independent query paths.
type Discovery interface {
	Search(context.Context, identity.Principal, SearchRequest) ([]Summary, error)
	Get(context.Context, identity.Principal, GetRequest) (Detail, error)
}

type Service struct {
	flows        FlowRegistry
	workflow     WorkflowCatalog
	capabilities CapabilityRegistry
}

func New(config Config) (*Service, error) {
	if config.Flows == nil || config.Workflow == nil || config.Capabilities == nil {
		return nil, ErrInvalidConfig
	}
	return &Service{flows: config.Flows, workflow: config.Workflow, capabilities: config.Capabilities}, nil
}

func (service *Service) Search(ctx context.Context, principal identity.Principal, request SearchRequest) ([]Summary, error) {
	if err := validateAccess(principal, request.WorkspaceID); err != nil {
		return nil, err
	}
	if !validKind(request.Kind) || request.Limit < 0 || request.Limit > 100 {
		return nil, ErrInvalidRequest
	}
	var (
		results []Summary
		err     error
	)
	switch request.Kind {
	case KindFlow:
		results, err = service.searchFlows(ctx, request.WorkspaceID)
	case KindWorkNode:
		results, err = service.searchWorkNodes(ctx, request.WorkspaceID)
	case KindSkill, KindMCP:
		results, err = service.searchCapabilities(ctx, principal, request.WorkspaceID, request.Kind)
	}
	if err != nil {
		return nil, err
	}
	results = rank(results, request.Query)
	limit := request.Limit
	if limit == 0 {
		limit = 20
	}
	if len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}

func (service *Service) Get(ctx context.Context, principal identity.Principal, request GetRequest) (Detail, error) {
	if err := validateAccess(principal, request.WorkspaceID); err != nil {
		return Detail{}, err
	}
	if !validReference(request.Reference) {
		return Detail{}, ErrInvalidRequest
	}
	switch request.Reference.Kind {
	case KindFlow:
		return service.getFlow(ctx, principal, request.WorkspaceID, request.Reference)
	case KindWorkNode:
		return service.getWorkNode(ctx, request.WorkspaceID, request.Reference)
	case KindSkill, KindMCP:
		return service.getCapability(ctx, principal, request.WorkspaceID, request.Reference)
	default:
		return Detail{}, ErrInvalidRequest
	}
}

func (service *Service) searchFlows(ctx context.Context, workspaceID string) ([]Summary, error) {
	definitions, err := service.flows.ListPublished(ctx, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list Flow releases: %w", err)
	}
	results := make([]Summary, 0, len(definitions))
	for _, definition := range definitions {
		version := definition.Tags["latest"]
		release, found := flowRelease(definition, version)
		if !found || !validDigest(release.Digest) {
			continue
		}
		reference := Reference{Kind: KindFlow, Name: definition.Name, Version: release.Version, Digest: release.Digest}
		resolved, resolveErr := service.workflow.GetFlowRelease(ctx, workspaceID, plannerReference(reference))
		if resolveErr != nil {
			// A Flow whose current dependencies cannot be resolved cannot be
			// referenced by a new proposal, so discovery fails it closed.
			if errors.Is(resolveErr, flowcatalog.ErrReleaseNotFound) || errors.Is(resolveErr, flowcatalog.ErrReleaseDigestChanged) {
				continue
			}
			return nil, fmt.Errorf("resolve latest Flow %s: %w", definition.Name, resolveErr)
		}
		results = append(results, workflowSummary(reference, resolved.Title, resolved.Description, workspaceID, resolved.Reference.WorkspaceID))
	}
	return results, nil
}

func (service *Service) searchWorkNodes(ctx context.Context, workspaceID string) ([]Summary, error) {
	candidates, err := service.workflow.ListWorkNodeReleases(ctx, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list WorkNode releases: %w", err)
	}
	results := make([]Summary, 0, len(candidates))
	for _, candidate := range candidates {
		reference := Reference{Kind: KindWorkNode, Name: candidate.Reference.Name, Version: candidate.Reference.Version, Digest: candidate.Reference.Digest}
		if !validReference(reference) {
			continue
		}
		results = append(results, workflowSummary(reference, candidate.Title, candidate.Prompt, workspaceID, candidate.Reference.WorkspaceID))
	}
	return results, nil
}

func (service *Service) searchCapabilities(ctx context.Context, principal identity.Principal, workspaceID string, kind Kind) ([]Summary, error) {
	registryKind := capabilityKind(kind)
	capabilities, err := service.capabilities.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: workspaceID, Kind: registryKind, IncludeDeprecated: true})
	if err != nil {
		return nil, mapCapabilityError(err)
	}
	results := make([]Summary, 0, len(capabilities))
	for _, capability := range capabilities {
		version := capability.Tags["latest"]
		release, found := capabilityRelease(capability, version)
		if !found || release.YankedAt != nil || !validDigest(release.SHA256) {
			continue
		}
		resolved, resolveErr := service.capabilities.Resolve(ctx, principal, capabilityregistry.ResolveRequest{WorkspaceID: workspaceID, References: []capabilityregistry.CapabilityReference{{Kind: registryKind, Name: capability.Name, Version: release.Version}}})
		if resolveErr != nil {
			if errors.Is(resolveErr, capabilityregistry.ErrNotFound) || errors.Is(resolveErr, capabilityregistry.ErrYanked) {
				continue
			}
			return nil, mapCapabilityError(resolveErr)
		}
		if len(resolved.Locks) != 1 {
			return nil, fmt.Errorf("resolve %s/%s: %w", kind, capability.Name, ErrNotFound)
		}
		if resolved.Locks[0].SHA256 != release.SHA256 {
			return nil, fmt.Errorf("resolve %s/%s: %w", kind, capability.Name, ErrDigestChanged)
		}
		lock := resolved.Locks[0]
		results = append(results, Summary{
			Reference:   Reference{Kind: kind, Name: capability.Name, Version: lock.Version, Digest: lock.SHA256},
			Scope:       projectScope(lock.Scope),
			WorkspaceID: lock.WorkspaceID,
			Title:       capability.DisplayName,
			Description: release.Manifest.Owner,
			Deprecated:  release.DeprecatedAt != nil,
		})
	}
	return results, nil
}

func (service *Service) getFlow(ctx context.Context, principal identity.Principal, workspaceID string, reference Reference) (Detail, error) {
	release, err := service.workflow.GetFlowRelease(ctx, workspaceID, plannerReference(reference))
	if err != nil {
		return Detail{}, mapWorkflowError(err)
	}
	assets, err := service.flowDependencies(ctx, principal, workspaceID, release.WorkNodes)
	if err != nil {
		return Detail{}, err
	}
	content, err := json.Marshal(flowContent{WorkspaceID: release.Reference.WorkspaceID, Title: release.Title, Description: release.Description, WorkNodes: release.WorkNodes, Policy: release.Policy, Assets: assets})
	if err != nil {
		return Detail{}, fmt.Errorf("project Flow release: %w", err)
	}
	return Detail{Summary: workflowSummary(reference, release.Title, release.Description, workspaceID, release.Reference.WorkspaceID), KindLabel: string(KindFlow), Content: content}, nil
}

// flowDependencies projects the exact assets needed to reuse a released Flow.
// Catalog has already hydrated template references, while Resolve reauthorizes
// every declared capability for the current principal before exposing its lock.
func (service *Service) flowDependencies(ctx context.Context, principal identity.Principal, workspaceID string, worknodes []flowspec.WorkNode) ([]flowplanner.PlanningAssetReference, error) {
	assets := make(map[string]flowplanner.PlanningAssetReference)
	references := make([]capabilityregistry.CapabilityReference, 0)
	for _, worknode := range worknodes {
		if worknode.Template != nil {
			reference := flowplanner.PlanningAssetReference{Kind: flowplanner.PlanningAssetWorkNode, Name: worknode.Template.Name, Version: worknode.Template.Version, Digest: worknode.Template.Digest}
			if !validFlowDependency(reference) {
				return nil, ErrNotFound
			}
			assets[flowDependencyKey(reference)] = reference
		}
		for _, capability := range []struct {
			kind   capabilityregistry.Kind
			values []string
		}{{capabilityregistry.KindSkill, worknode.Skills}, {capabilityregistry.KindMCP, worknode.MCP}} {
			for _, value := range capability.values {
				reference, parseErr := capabilityDependencyReference(capability.kind, value)
				if parseErr != nil {
					return nil, parseErr
				}
				references = append(references, reference)
			}
		}
	}
	if len(references) > 0 {
		resolved, resolveErr := service.capabilities.Resolve(ctx, principal, capabilityregistry.ResolveRequest{WorkspaceID: workspaceID, References: references})
		if resolveErr != nil {
			return nil, mapCapabilityError(resolveErr)
		}
		if len(resolved.Locks) != len(references) {
			return nil, ErrNotFound
		}
		for index, lock := range resolved.Locks {
			requested := references[index]
			if lock.Kind != requested.Kind || lock.Name != requested.Name || (requested.Version != "latest" && lock.Version != requested.Version) {
				return nil, ErrNotFound
			}
			reference := flowplanner.PlanningAssetReference{Kind: planningCapabilityKind(lock.Kind), Name: lock.Name, Version: lock.Version, Digest: lock.SHA256}
			if !validFlowDependency(reference) {
				return nil, ErrNotFound
			}
			assets[flowDependencyKey(reference)] = reference
		}
	}
	result := make([]flowplanner.PlanningAssetReference, 0, len(assets))
	for _, reference := range assets {
		result = append(result, reference)
	}
	sort.Slice(result, func(i, j int) bool { return flowDependencyKey(result[i]) < flowDependencyKey(result[j]) })
	return result, nil
}

func capabilityDependencyReference(kind capabilityregistry.Kind, value string) (capabilityregistry.CapabilityReference, error) {
	name, version, exact := strings.Cut(strings.TrimSpace(value), "@")
	if !exact {
		version = "latest"
	}
	if name == "" || version == "" {
		return capabilityregistry.CapabilityReference{}, ErrInvalidRequest
	}
	return capabilityregistry.CapabilityReference{Kind: kind, Name: name, Version: version, Required: true}, nil
}

func planningCapabilityKind(kind capabilityregistry.Kind) flowplanner.PlanningAssetKind {
	if kind == capabilityregistry.KindSkill {
		return flowplanner.PlanningAssetSkill
	}
	return flowplanner.PlanningAssetMCP
}

func validFlowDependency(reference flowplanner.PlanningAssetReference) bool {
	return (reference.Kind == flowplanner.PlanningAssetWorkNode || reference.Kind == flowplanner.PlanningAssetSkill || reference.Kind == flowplanner.PlanningAssetMCP) && reference.Name != "" && strings.TrimSpace(reference.Name) == reference.Name && versioned.ValidSemVer(reference.Version) && validDigest(reference.Digest)
}

func flowDependencyKey(reference flowplanner.PlanningAssetReference) string {
	return string(reference.Kind) + "\x00" + reference.Name + "\x00" + reference.Version + "\x00" + reference.Digest
}

func (service *Service) getWorkNode(ctx context.Context, workspaceID string, reference Reference) (Detail, error) {
	release, err := service.workflow.GetWorkNodeRelease(ctx, workspaceID, plannerReference(reference))
	if err != nil {
		return Detail{}, mapWorkflowError(err)
	}
	content, err := json.Marshal(workNodeContent{
		Title: release.Title, Prompt: release.Prompt, Model: release.Model, Skills: release.Skills, MCP: release.MCP, MCPAllowedTools: release.MCPAllowedTools, AgentRuntime: release.AgentRuntime, Hooks: release.Hooks, Subagents: release.Subagents, AttemptBudget: release.AttemptBudget, Interaction: release.Interaction, Environment: release.Environment, Caches: release.Caches,
	})
	if err != nil {
		return Detail{}, fmt.Errorf("project WorkNode release: %w", err)
	}
	return Detail{Summary: workflowSummary(reference, release.Title, release.Prompt, workspaceID, release.Reference.WorkspaceID), KindLabel: string(KindWorkNode), Content: content}, nil
}

func workflowSummary(reference Reference, title, description, workspaceID, sourceWorkspaceID string) Summary {
	summary := Summary{Reference: reference, Scope: ScopeWorkspace, WorkspaceID: workspaceID, Title: title, Description: description}
	if sourceWorkspaceID != "" && sourceWorkspaceID != workspaceID {
		summary.Scope, summary.WorkspaceID = ScopePublic, sourceWorkspaceID
	}
	return summary
}

func (service *Service) getCapability(ctx context.Context, principal identity.Principal, workspaceID string, reference Reference) (Detail, error) {
	registryKind := capabilityKind(reference.Kind)
	resolved, err := service.capabilities.Resolve(ctx, principal, capabilityregistry.ResolveRequest{WorkspaceID: workspaceID, References: []capabilityregistry.CapabilityReference{{Kind: registryKind, Name: reference.Name, Version: reference.Version}}})
	if err != nil {
		return Detail{}, mapCapabilityError(err)
	}
	if len(resolved.Locks) != 1 {
		return Detail{}, ErrNotFound
	}
	lock := resolved.Locks[0]
	if lock.SHA256 != reference.Digest {
		return Detail{}, ErrDigestChanged
	}
	capabilities, err := service.capabilities.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: workspaceID, Kind: registryKind, IncludeDeprecated: true, IncludeInternal: true})
	if err != nil {
		return Detail{}, mapCapabilityError(err)
	}
	for _, capability := range capabilities {
		if capability.Name != reference.Name || projectScope(capability.Scope) != projectScope(lock.Scope) || capability.WorkspaceID != lock.WorkspaceID {
			continue
		}
		release, found := capabilityRelease(capability, reference.Version)
		if !found || release.YankedAt != nil {
			return Detail{}, ErrNotFound
		}
		if release.SHA256 != reference.Digest {
			return Detail{}, ErrDigestChanged
		}
		content, marshalErr := json.Marshal(capabilityContent{DisplayName: capability.DisplayName, Owner: capability.Owner, Manifest: release.Manifest, ManifestSHA256: release.ManifestSHA, Size: release.Size})
		if marshalErr != nil {
			return Detail{}, fmt.Errorf("project Capability release: %w", marshalErr)
		}
		return Detail{
			Summary:   Summary{Reference: reference, Scope: projectScope(lock.Scope), WorkspaceID: lock.WorkspaceID, Title: capability.DisplayName, Description: release.Manifest.Owner, Deprecated: release.DeprecatedAt != nil},
			KindLabel: string(reference.Kind), Content: content,
		}, nil
	}
	return Detail{}, ErrNotFound
}

type flowContent struct {
	WorkspaceID string                               `json:"workspaceId,omitempty"`
	Title       string                               `json:"title"`
	Description string                               `json:"description,omitempty"`
	WorkNodes   []flowspec.WorkNode                  `json:"worknodes"`
	Policy      executionmanifest.FlowPolicy         `json:"policy,omitempty"`
	Assets      []flowplanner.PlanningAssetReference `json:"assets,omitempty"`
}

type workNodeContent struct {
	Title         string                                  `json:"title"`
	Prompt        string                                  `json:"prompt"`
	Model         string                                  `json:"model"`
	Skills          []string                                `json:"skills"`
	MCP             []string                                `json:"mcp"`
	MCPAllowedTools map[string][]string                     `json:"mcpAllowedTools,omitempty"`
	AgentRuntime    executionmanifest.AgentRuntime          `json:"agentRuntime,omitzero"`
	Hooks         []executionmanifest.RuntimeHook         `json:"hooks,omitempty"`
	Subagents     []executionmanifest.Subagent            `json:"subagents,omitempty"`
	AttemptBudget executionmanifest.AttemptBudget         `json:"attemptBudget,omitempty"`
	Interaction   executionmanifest.Interaction           `json:"interaction,omitempty"`
	Environment   []executionmanifest.EnvironmentVariable `json:"environment,omitempty"`
	Caches        []executionmanifest.VersionReference    `json:"caches,omitempty"`
}

type capabilityContent struct {
	DisplayName    string                      `json:"displayName"`
	Owner          string                      `json:"owner"`
	Manifest       capabilityregistry.Manifest `json:"manifest"`
	ManifestSHA256 string                      `json:"manifestSha256"`
	Size           int64                       `json:"size"`
}

func validateAccess(principal identity.Principal, workspaceID string) error {
	if principal.SubjectID == "" || workspaceID == "" || strings.TrimSpace(workspaceID) != workspaceID {
		return ErrInvalidRequest
	}
	if !principal.CanAccessWorkspace(workspaceID) {
		return ErrForbidden
	}
	return nil
}

func validKind(kind Kind) bool {
	return kind == KindFlow || kind == KindWorkNode || kind == KindSkill || kind == KindMCP
}

func validReference(reference Reference) bool {
	return validKind(reference.Kind) && reference.Name != "" && strings.TrimSpace(reference.Name) == reference.Name && reference.Version != "latest" && strings.TrimSpace(reference.Version) == reference.Version && versioned.ValidSemVer(reference.Version) && validDigest(reference.Digest)
}

func validDigest(digest string) bool {
	if len(digest) != 64 {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}

func plannerReference(reference Reference) flowplanner.ReleaseReference {
	return flowplanner.ReleaseReference{Name: reference.Name, Version: reference.Version, Digest: reference.Digest}
}

func capabilityKind(kind Kind) capabilityregistry.Kind {
	if kind == KindSkill {
		return capabilityregistry.KindSkill
	}
	return capabilityregistry.KindMCP
}

func projectScope(scope capabilityregistry.Scope) Scope {
	if scope == capabilityregistry.ScopePublic {
		return ScopePublic
	}
	return ScopeWorkspace
}

func flowRelease(definition flowregistry.Definition, version string) (flowregistry.Release, bool) {
	if !versioned.ValidSemVer(version) {
		return flowregistry.Release{}, false
	}
	for _, release := range definition.Releases {
		if release.Version == version {
			return release, true
		}
	}
	return flowregistry.Release{}, false
}

func capabilityRelease(capability capabilityregistry.Capability, version string) (capabilityregistry.Release, bool) {
	if !versioned.ValidSemVer(version) {
		return capabilityregistry.Release{}, false
	}
	for _, release := range capability.Releases {
		if release.Version == version {
			return release, true
		}
	}
	return capabilityregistry.Release{}, false
}

func mapWorkflowError(err error) error {
	switch {
	case errors.Is(err, flowcatalog.ErrReleaseDigestChanged):
		return fmt.Errorf("%w: %v", ErrDigestChanged, err)
	case errors.Is(err, flowcatalog.ErrReleaseNotFound):
		return fmt.Errorf("%w: %v", ErrNotFound, err)
	case errors.Is(err, flowcatalog.ErrInvalidRequest):
		return fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	default:
		return err
	}
}

func mapCapabilityError(err error) error {
	switch {
	case errors.Is(err, capabilityregistry.ErrForbidden):
		return fmt.Errorf("%w: %v", ErrForbidden, err)
	case errors.Is(err, capabilityregistry.ErrNotFound), errors.Is(err, capabilityregistry.ErrYanked):
		return fmt.Errorf("%w: %v", ErrNotFound, err)
	case errors.Is(err, capabilityregistry.ErrInvalid), errors.Is(err, capabilityregistry.ErrResolution):
		return fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	default:
		return err
	}
}

func rank(values []Summary, query string) []Summary {
	queryTokens := tokens(query)
	results := make([]Summary, 0, len(values))
	for _, value := range values {
		if len(queryTokens) == 0 {
			results = append(results, value)
			continue
		}
		document := strings.ToLower(strings.Join([]string{value.Reference.Name, value.Title, value.Description}, " "))
		matched := make([]string, 0, len(queryTokens))
		for _, token := range queryTokens {
			if strings.Contains(document, token) {
				matched = append(matched, token)
			}
		}
		if len(matched) == 0 {
			continue
		}
		value.Score = float64(len(matched)) / float64(len(queryTokens))
		value.Reasons = []string{"matched terms: " + strings.Join(matched, ", ")}
		results = append(results, value)
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return results[i].Reference.Name < results[j].Reference.Name
	})
	return results
}

func tokens(value string) []string {
	parts := strings.FieldsFunc(strings.ToLower(value), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	seen := make(map[string]struct{}, len(parts))
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if _, exists := seen[part]; part == "" || exists {
			continue
		}
		seen[part] = struct{}{}
		result = append(result, part)
	}
	return result
}

var _ Discovery = (*Service)(nil)
