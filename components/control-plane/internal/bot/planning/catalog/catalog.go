// Package flowcatalog provides policy-aware, read-only retrieval over published
// Flow and WorkNode releases. It owns ranking and exact-read verification; it does
// not expose Registry mutation operations.
package flowcatalog

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

var (
	ErrInvalidConfig        = errors.New("invalid Flow catalog configuration")
	ErrInvalidRequest       = errors.New("invalid Flow catalog request")
	ErrReleaseNotFound      = errors.New("catalog release not found")
	ErrReleaseDigestChanged = errors.New("catalog release digest changed")
)

type Config struct {
	Flows     flowregistry.PublishedReader
	WorkNodes stageregistry.Service
}

type Catalog struct {
	flows     flowregistry.PublishedReader
	worknodes stageregistry.Service
}

func New(config Config) (*Catalog, error) {
	if config.Flows == nil || config.WorkNodes == nil {
		return nil, ErrInvalidConfig
	}
	return &Catalog{flows: config.Flows, worknodes: config.WorkNodes}, nil
}

type searchDocument struct {
	key     string
	text    string
	lexical float64
	reasons []string
}

func (catalog *Catalog) SearchFlowReleases(ctx context.Context, request flowplanner.CatalogSearchRequest) ([]flowplanner.FlowCandidate, error) {
	if catalog == nil || catalog.flows == nil || strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.Query) == "" {
		return nil, ErrInvalidRequest
	}
	definitions, err := catalog.flows.ListPublished(ctx, request.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list Flow definitions: %w", err)
	}
	workNodeDefinitions, err := catalog.workNodeDefinitions(ctx, request.WorkspaceID)
	if err != nil {
		return nil, err
	}
	candidates := make([]flowplanner.FlowCandidate, 0)
	documents := make([]searchDocument, 0)
	for _, definition := range definitions {
		for _, release := range definition.Releases {
			resolvedStages, resolveErr := resolveFlowWorkNodes(flowregistry.NormalizeSpec(release.Spec).WorkNodes, workNodeDefinitions, request.WorkspaceID)
			if resolveErr != nil || !flowAllowed(resolvedStages, request.Policy) {
				continue
			}
			resolvedRelease := release
			resolvedRelease.Spec.WorkNodes = resolvedStages
			reference := flowplanner.ReleaseReference{Name: definition.Name, Version: release.Version, Digest: release.Digest}
			if definition.WorkspaceID != request.WorkspaceID {
				reference.WorkspaceID = definition.WorkspaceID
			}
			if !validReference(reference) {
				continue
			}
			candidate := flowplanner.FlowCandidate{Reference: reference, Title: release.Spec.Title, Description: release.Spec.Description}
			candidates = append(candidates, candidate)
			documents = append(documents, searchDocument{key: referenceKey(reference), text: flowSearchText(definition.Name, resolvedRelease)})
		}
	}
	if err := catalog.rank(ctx, request.Query, documents); err != nil {
		return nil, err
	}
	byKey := make(map[string]searchDocument, len(documents))
	for _, document := range documents {
		byKey[document.key] = document
	}
	for index := range candidates {
		ranked := byKey[referenceKey(candidates[index].Reference)]
		candidates[index].Score = ranked.lexical
		candidates[index].Reasons = append([]string(nil), ranked.reasons...)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		if candidates[i].Reference.Name != candidates[j].Reference.Name {
			return candidates[i].Reference.Name < candidates[j].Reference.Name
		}
		return false
	})
	return limitFlows(candidates, request.Limit), nil
}

func (catalog *Catalog) GetFlowRelease(ctx context.Context, workspaceID string, reference flowplanner.ReleaseReference) (flowplanner.FlowRelease, error) {
	if catalog == nil || catalog.flows == nil || strings.TrimSpace(workspaceID) == "" || !validReference(reference) {
		return flowplanner.FlowRelease{}, ErrInvalidRequest
	}
	definition, err := catalog.visibleFlow(ctx, workspaceID, reference)
	if err != nil {
		return flowplanner.FlowRelease{}, fmt.Errorf("%w: %w", ErrReleaseNotFound, err)
	}
	if definition.WorkspaceID != workspaceID {
		reference.WorkspaceID = definition.WorkspaceID
	}
	for _, release := range definition.Releases {
		if release.Version != reference.Version {
			continue
		}
		if release.Digest != reference.Digest {
			return flowplanner.FlowRelease{}, ErrReleaseDigestChanged
		}
		worknodes, resolveErr := catalog.resolveFlowWorkNodes(ctx, workspaceID, flowregistry.NormalizeSpec(release.Spec).WorkNodes)
		if resolveErr != nil {
			return flowplanner.FlowRelease{}, resolveErr
		}
		return flowplanner.FlowRelease{FlowCandidate: flowplanner.FlowCandidate{Reference: reference, Title: release.Spec.Title, Description: release.Spec.Description}, WorkNodes: worknodes, Policy: release.Spec.Policy}, nil
	}
	return flowplanner.FlowRelease{}, ErrReleaseNotFound
}

// resolveFlowWorkNodes turns every WorkNode invocation into an exact, task-freezable
// reference and hydrates its execution profile from the immutable WorkNode
// Release. Flow-authored execution fields are never an execution authority.
func (catalog *Catalog) resolveFlowWorkNodes(ctx context.Context, workspaceID string, worknodes []flowspec.WorkNode) ([]flowspec.WorkNode, error) {
	definitions, err := catalog.workNodeDefinitions(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	return resolveFlowWorkNodes(worknodes, definitions, workspaceID)
}

func (catalog *Catalog) workNodeDefinitions(ctx context.Context, workspaceID string) ([]stageregistry.Definition, error) {
	definitions, err := catalog.worknodes.List(ctx, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list WorkNode definitions: %w", err)
	}
	return definitions, nil
}

func resolveFlowWorkNodes(worknodes []flowspec.WorkNode, definitions []stageregistry.Definition, workspaceID string) ([]flowspec.WorkNode, error) {
	resolved := cloneStages(worknodes)
	for index := range resolved {
		reference := resolved[index].Template
		if reference == nil {
			continue
		}
		definition, err := stageregistry.SelectDefinition(definitions, workspaceID, reference.Name, reference.WorkspaceID)
		if err != nil {
			return nil, fmt.Errorf("%w: WorkNode %s: %w", ErrReleaseNotFound, reference.Name, err)
		}
		selected, err := referencedWorkNodeRelease(definition, *reference)
		if err != nil {
			return nil, err
		}
		resolved[index] = hydrateWorkNode(resolved[index], definition.Name, selected)
		if definition.WorkspaceID != workspaceID {
			resolved[index].Template.WorkspaceID = definition.WorkspaceID
		}
	}
	return resolved, nil
}

func hydrateWorkNode(invocation flowspec.WorkNode, name string, release stageregistry.Release) flowspec.WorkNode {
	invocation.Kind = flowspec.WorkNodeTemplate
	invocation.Template = &flowspec.WorkNodeReference{Name: name, Version: release.Version, Digest: release.Digest}
	invocation.Employee = flowspec.CloneEmployee(release.Spec.Employee)
	invocation.Prompt = release.Spec.Prompt
	invocation.Model = release.Spec.Model
	invocation.Skills = append([]string(nil), release.Spec.Skills...)
	invocation.MCP = append([]string(nil), release.Spec.MCP...)
	invocation.MCPAllowedTools = flowspec.CloneMCPAllowedTools(release.Spec.MCPAllowedTools)
	invocation.AgentRuntime = release.Spec.AgentRuntime
	invocation.Hooks = append([]executionmanifest.RuntimeHook(nil), release.Spec.Hooks...)
	invocation.AttemptBudget = release.Spec.AttemptBudget
	invocation.Interaction = release.Spec.Interaction
	invocation.Environment = append([]executionmanifest.EnvironmentVariable(nil), release.Spec.Environment...)
	invocation.Caches = append([]executionmanifest.VersionReference(nil), release.Spec.Caches...)
	invocation.Subagents = make([]executionmanifest.Subagent, 0, len(release.Spec.Subagents))
	for _, subagent := range release.Spec.Subagents {
		invocation.Subagents = append(invocation.Subagents, executionmanifest.Subagent{Name: subagent.Name, Model: executionmanifest.Inheritance{InheritFrom: "stage"}, Runtime: executionmanifest.Inheritance{InheritFrom: "stage"}, Prompt: subagent.Prompt})
	}
	return invocation
}

func (catalog *Catalog) ListWorkNodeReleases(ctx context.Context, workspaceID string) ([]flowplanner.WorkNodeCandidate, error) {
	if catalog == nil || catalog.worknodes == nil || strings.TrimSpace(workspaceID) == "" {
		return nil, ErrInvalidRequest
	}
	definitions, err := catalog.worknodes.List(ctx, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list WorkNode definitions: %w", err)
	}
	result := make([]flowplanner.WorkNodeCandidate, 0, len(definitions))
	for _, definition := range definitions {
		version := definition.Tags["latest"]
		for _, release := range definition.Releases {
			if release.Version == version {
				result = append(result, visibleWorkNodeCandidate(definition, release, workspaceID))
				break
			}
		}
	}
	return result, nil
}

func (catalog *Catalog) SearchWorkNodeReleases(ctx context.Context, request flowplanner.CatalogSearchRequest) ([]flowplanner.WorkNodeCandidate, error) {
	if catalog == nil || catalog.worknodes == nil || strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.Query) == "" {
		return nil, ErrInvalidRequest
	}
	definitions, err := catalog.worknodes.List(ctx, request.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list WorkNode definitions: %w", err)
	}
	candidates := make([]flowplanner.WorkNodeCandidate, 0)
	documents := make([]searchDocument, 0)
	for _, definition := range definitions {
		for _, release := range definition.Releases {
			if !stageAllowed(release.Spec.Skills, release.Spec.MCP, request.Policy) {
				continue
			}
			candidate := visibleWorkNodeCandidate(definition, release, request.WorkspaceID)
			if !validReference(candidate.Reference) {
				continue
			}
			candidates = append(candidates, candidate)
			documents = append(documents, searchDocument{key: referenceKey(candidate.Reference), text: workNodeSearchText(definition.Name, release)})
		}
	}
	if err := catalog.rank(ctx, request.Query, documents); err != nil {
		return nil, err
	}
	byKey := make(map[string]searchDocument, len(documents))
	for _, document := range documents {
		byKey[document.key] = document
	}
	for index := range candidates {
		ranked := byKey[referenceKey(candidates[index].Reference)]
		candidates[index].Score = ranked.lexical
		candidates[index].Reasons = append([]string(nil), ranked.reasons...)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		if candidates[i].Reference.Name != candidates[j].Reference.Name {
			return candidates[i].Reference.Name < candidates[j].Reference.Name
		}
		return false
	})
	return limitWorkNodes(candidates, request.Limit), nil
}

func (catalog *Catalog) GetWorkNodeRelease(ctx context.Context, workspaceID string, reference flowplanner.ReleaseReference) (flowplanner.WorkNodeCandidate, error) {
	if catalog == nil || catalog.worknodes == nil || strings.TrimSpace(workspaceID) == "" || !validReference(reference) {
		return flowplanner.WorkNodeCandidate{}, ErrInvalidRequest
	}
	definitions, err := catalog.worknodes.List(ctx, workspaceID)
	if err != nil {
		return flowplanner.WorkNodeCandidate{}, fmt.Errorf("list WorkNode definitions: %w", err)
	}
	definition, err := stageregistry.SelectDefinition(definitions, workspaceID, reference.Name, reference.WorkspaceID)
	if err != nil {
		return flowplanner.WorkNodeCandidate{}, fmt.Errorf("%w: %w", ErrReleaseNotFound, err)
	}
	for _, release := range definition.Releases {
		if release.Version != reference.Version {
			continue
		}
		if release.Digest != reference.Digest {
			return flowplanner.WorkNodeCandidate{}, ErrReleaseDigestChanged
		}
		return visibleWorkNodeCandidate(definition, release, workspaceID), nil
	}
	return flowplanner.WorkNodeCandidate{}, ErrReleaseNotFound
}

func (catalog *Catalog) rank(ctx context.Context, query string, documents []searchDocument) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for index := range documents {
		documents[index].lexical, documents[index].reasons = lexicalScore(query, documents[index].text)
	}
	return nil
}

func lexicalScore(query, document string) (float64, []string) {
	query = strings.ToLower(strings.TrimSpace(query))
	document = strings.ToLower(document)
	queryTokens, documentTokens := tokens(query), tokens(document)
	if len(queryTokens) == 0 || len(documentTokens) == 0 {
		return 0, nil
	}
	documentSet := make(map[string]bool, len(documentTokens))
	for _, token := range documentTokens {
		documentSet[token] = true
	}
	matched := make([]string, 0)
	for _, token := range queryTokens {
		if documentSet[token] || strings.Contains(document, token) {
			matched = append(matched, token)
		}
	}
	queryCoverage := float64(len(matched)) / float64(len(queryTokens))
	documentCoverage := float64(len(matched)) / float64(len(documentTokens))
	phrase := 0.0
	if len([]rune(query)) >= 3 && strings.Contains(document, query) {
		phrase = 1
	}
	score := clamp(queryCoverage*0.68 + math.Min(documentCoverage, 1)*0.22 + phrase*0.1)
	reasons := make([]string, 0, 2)
	if len(matched) > 0 {
		if len(matched) > 5 {
			matched = matched[:5]
		}
		reasons = append(reasons, "matched terms: "+strings.Join(matched, ", "))
	}
	if phrase > 0 {
		reasons = append(reasons, "matched exact phrase")
	}
	return score, reasons
}

func tokens(value string) []string {
	values := strings.FieldsFunc(strings.ToLower(value), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if len([]rune(value)) < 2 || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result
}

func flowSearchText(name string, release flowregistry.Release) string {
	parts := []string{name, name, release.Spec.Title, release.Spec.Title, release.Spec.Description, release.Notes}
	for _, worknode := range release.Spec.WorkNodes {
		parts = append(parts, worknode.ID, worknode.Title, worknode.Prompt, strings.Join(worknode.Skills, " "), strings.Join(worknode.MCP, " "))
	}
	return strings.Join(parts, " ")
}

func workNodeSearchText(name string, release stageregistry.Release) string {
	return strings.Join([]string{name, name, release.Spec.Title, release.Spec.Title, release.Spec.Prompt, release.Spec.UnitGate, release.Notes, strings.Join(release.Spec.Skills, " "), strings.Join(release.Spec.MCP, " ")}, " ")
}

func workNodeCandidate(name string, release stageregistry.Release) flowplanner.WorkNodeCandidate {
	subagents := make([]executionmanifest.Subagent, 0, len(release.Spec.Subagents))
	for _, subagent := range release.Spec.Subagents {
		subagents = append(subagents, executionmanifest.Subagent{Name: subagent.Name, Model: executionmanifest.Inheritance{InheritFrom: "stage"}, Runtime: executionmanifest.Inheritance{InheritFrom: "stage"}, Prompt: subagent.Prompt})
	}
	return flowplanner.WorkNodeCandidate{Reference: flowplanner.ReleaseReference{Name: name, Version: release.Version, Digest: release.Digest}, Title: release.Spec.Title, Prompt: release.Spec.Prompt, Model: release.Spec.Model, Skills: append([]string(nil), release.Spec.Skills...), MCP: append([]string(nil), release.Spec.MCP...), MCPAllowedTools: flowspec.CloneMCPAllowedTools(release.Spec.MCPAllowedTools), AgentRuntime: release.Spec.AgentRuntime, Hooks: append([]executionmanifest.RuntimeHook(nil), release.Spec.Hooks...), Subagents: subagents, AttemptBudget: release.Spec.AttemptBudget, Interaction: release.Spec.Interaction, Environment: append([]executionmanifest.EnvironmentVariable(nil), release.Spec.Environment...), Caches: append([]executionmanifest.VersionReference(nil), release.Spec.Caches...)}
}

func stageAllowed(skills, servers []string, policy flowplanner.CapabilityPolicy) bool {
	allowedSkills, allowedMCP := set(policy.Skills), set(policy.MCP)
	for _, skill := range skills {
		if !allowedSkills[skill] {
			return false
		}
	}
	for _, server := range servers {
		if !allowedMCP[server] {
			return false
		}
	}
	return true
}

func flowAllowed(worknodes []flowspec.WorkNode, policy flowplanner.CapabilityPolicy) bool {
	for _, worknode := range worknodes {
		if !stageAllowed(worknode.Skills, worknode.MCP, policy) {
			return false
		}
	}
	return len(worknodes) > 0
}

func set(values []string) map[string]bool {
	result := make(map[string]bool, len(values))
	for _, value := range values {
		result[strings.TrimSpace(value)] = true
	}
	return result
}

func validReference(reference flowplanner.ReleaseReference) bool {
	if strings.TrimSpace(reference.Name) == "" || strings.TrimSpace(reference.Version) == "" || len(reference.Digest) != 64 {
		return false
	}
	_, err := hex.DecodeString(reference.Digest)
	return err == nil
}

func referenceKey(reference flowplanner.ReleaseReference) string {
	return reference.WorkspaceID + "\x00" + reference.Name + "@" + reference.Version + "#" + reference.Digest
}

func limitFlows(values []flowplanner.FlowCandidate, limit int) []flowplanner.FlowCandidate {
	if limit <= 0 {
		limit = 20
	}
	if len(values) > limit {
		values = values[:limit]
	}
	return values
}

func limitWorkNodes(values []flowplanner.WorkNodeCandidate, limit int) []flowplanner.WorkNodeCandidate {
	if limit <= 0 {
		limit = 20
	}
	if len(values) > limit {
		values = values[:limit]
	}
	return values
}

func clamp(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

func cloneStages(worknodes []flowspec.WorkNode) []flowspec.WorkNode {
	result := make([]flowspec.WorkNode, len(worknodes))
	for index, worknode := range worknodes {
		worknode.Employee = flowspec.CloneEmployee(worknode.Employee)
		worknode.DependsOn = append([]string(nil), worknode.DependsOn...)
		worknode.Inputs = append([]string(nil), worknode.Inputs...)
		worknode.Outputs = append([]string(nil), worknode.Outputs...)
		worknode.Skills = append([]string(nil), worknode.Skills...)
		worknode.MCP = append([]string(nil), worknode.MCP...)
		worknode.MCPAllowedTools = flowspec.CloneMCPAllowedTools(worknode.MCPAllowedTools)
		if worknode.Template != nil {
			reference := *worknode.Template
			worknode.Template = &reference
		}
		result[index] = worknode
	}
	return result
}
