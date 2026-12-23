package stageregistry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/versioned"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

var (
	ErrNotFound         = errors.New("worknode definition not found")
	ErrVersionExists    = errors.New("worknode version already exists")
	ErrRevisionConflict = errors.New("worknode draft revision conflict")
	ErrInvalid          = errors.New("invalid worknode definition")
)

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

type Spec struct {
	Employee         *flowspec.EmployeeReference             `json:"employee,omitempty"`
	Title            string                                  `json:"title"`
	Description      string                                  `json:"description,omitempty"`
	Model            string                                  `json:"model"`
	Skills           []string                                `json:"skills"`
	MCP              []string                                `json:"mcp"`
	MCPAllowedTools  map[string][]string                     `json:"mcpAllowedTools,omitempty"`
	AllowSubagents   bool                                    `json:"allowSubagents"`
	Subagents        []SubagentSpec                          `json:"subagents"`
	UnitGate         string                                  `json:"unitGate"`
	Timeout          string                                  `json:"timeout"`
	Prompt           string                                  `json:"prompt"`
	AgentRuntime     executionmanifest.AgentRuntime          `json:"agentRuntime,omitempty"`
	Hooks            []executionmanifest.RuntimeHook         `json:"hooks,omitempty"`
	AttemptBudget    executionmanifest.AttemptBudget         `json:"attemptBudget,omitempty"`
	Interaction      executionmanifest.Interaction           `json:"interaction,omitempty"`
	Environment      []executionmanifest.EnvironmentVariable `json:"environment,omitempty"`
	Caches           []executionmanifest.VersionReference    `json:"caches,omitempty"`
	ExtractionSource *ExtractionSource                       `json:"extractionSource,omitempty"`
}

// ExtractionSource records where an independently managed WorkNode Draft was
// derived from. The source Flow remains unchanged and is not linked by mutable
// reference.
type ExtractionSource struct {
	FlowName     string `json:"flowName"`
	FlowRevision uint64 `json:"flowRevision"`
	NodeID       string `json:"nodeId"`
	Digest       string `json:"digest"`
}

// The Console contract intentionally keeps agentRuntime as a stable runtime
// ID string. Internally the registry carries the structured Manifest value so
// exact adapter/version resolution can be frozen when a Task is created.
func (s Spec) MarshalJSON() ([]byte, error) {
	type wire struct {
		Employee         *flowspec.EmployeeReference             `json:"employee,omitempty"`
		Title            string                                  `json:"title"`
		Description      string                                  `json:"description,omitempty"`
		Model            string                                  `json:"model"`
		Skills           []string                                `json:"skills"`
		MCP              []string                                `json:"mcp"`
		MCPAllowedTools  map[string][]string                     `json:"mcpAllowedTools,omitempty"`
		AllowSubagents   bool                                    `json:"allowSubagents"`
		Subagents        []SubagentSpec                          `json:"subagents"`
		UnitGate         string                                  `json:"unitGate"`
		Timeout          string                                  `json:"timeout"`
		Prompt           string                                  `json:"prompt"`
		AgentRuntime     string                                  `json:"agentRuntime,omitempty"`
		Hooks            []executionmanifest.RuntimeHook         `json:"hooks,omitempty"`
		AttemptBudget    executionmanifest.AttemptBudget         `json:"attemptBudget,omitempty"`
		Interaction      executionmanifest.Interaction           `json:"interaction,omitempty"`
		Environment      []executionmanifest.EnvironmentVariable `json:"environment,omitempty"`
		Caches           []executionmanifest.VersionReference    `json:"caches,omitempty"`
		ExtractionSource *ExtractionSource                       `json:"extractionSource,omitempty"`
	}
	return json.Marshal(wire{Employee: s.Employee, Title: s.Title, Description: s.Description, Model: s.Model, Skills: s.Skills, MCP: s.MCP, MCPAllowedTools: s.MCPAllowedTools, AllowSubagents: s.AllowSubagents, Subagents: s.Subagents, UnitGate: s.UnitGate, Timeout: s.Timeout, Prompt: s.Prompt, AgentRuntime: s.AgentRuntime.Name, Hooks: s.Hooks, AttemptBudget: s.AttemptBudget, Interaction: s.Interaction, Environment: s.Environment, Caches: s.Caches, ExtractionSource: s.ExtractionSource})
}

func (s *Spec) UnmarshalJSON(content []byte) error {
	type wire struct {
		Employee         *flowspec.EmployeeReference             `json:"employee,omitempty"`
		Title            string                                  `json:"title"`
		Description      string                                  `json:"description,omitempty"`
		Model            string                                  `json:"model"`
		Skills           []string                                `json:"skills"`
		MCP              []string                                `json:"mcp"`
		MCPAllowedTools  map[string][]string                     `json:"mcpAllowedTools,omitempty"`
		AllowSubagents   bool                                    `json:"allowSubagents"`
		Subagents        []SubagentSpec                          `json:"subagents"`
		UnitGate         string                                  `json:"unitGate"`
		Timeout          string                                  `json:"timeout"`
		Prompt           string                                  `json:"prompt"`
		AgentRuntime     json.RawMessage                         `json:"agentRuntime,omitempty"`
		Hooks            []executionmanifest.RuntimeHook         `json:"hooks,omitempty"`
		AttemptBudget    executionmanifest.AttemptBudget         `json:"attemptBudget,omitempty"`
		Interaction      executionmanifest.Interaction           `json:"interaction,omitempty"`
		Environment      []executionmanifest.EnvironmentVariable `json:"environment,omitempty"`
		Caches           []executionmanifest.VersionReference    `json:"caches,omitempty"`
		ExtractionSource *ExtractionSource                       `json:"extractionSource,omitempty"`
	}
	var value wire
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	runtime := executionmanifest.AgentRuntime{}
	if len(value.AgentRuntime) != 0 && string(value.AgentRuntime) != "null" {
		if value.AgentRuntime[0] == '"' {
			if err := json.Unmarshal(value.AgentRuntime, &runtime.Name); err != nil {
				return err
			}
		} else if err := json.Unmarshal(value.AgentRuntime, &runtime); err != nil {
			return err
		}
	}
	*s = Spec{Employee: value.Employee, Title: value.Title, Description: value.Description, Model: value.Model, Skills: value.Skills, MCP: value.MCP, MCPAllowedTools: flowspec.CloneMCPAllowedTools(value.MCPAllowedTools), AllowSubagents: value.AllowSubagents, Subagents: value.Subagents, UnitGate: value.UnitGate, Timeout: value.Timeout, Prompt: value.Prompt, AgentRuntime: runtime, Hooks: value.Hooks, AttemptBudget: value.AttemptBudget, Interaction: value.Interaction, Environment: value.Environment, Caches: value.Caches, ExtractionSource: value.ExtractionSource}
	return nil
}

type SubagentSpec struct {
	Name   string `json:"name"`
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
}

type Draft = versioned.Draft[Spec]
type Release = versioned.Release[Spec]

type Scope string

const (
	ScopeWorkspace Scope = "workspace_private"
	ScopePublic    Scope = "public"
)

type Definition struct {
	CreatedBy   string            `json:"createdBy"`
	UpdatedBy   string            `json:"updatedBy"`
	CreatedAt   string            `json:"createdAt"`
	UpdatedAt   string            `json:"updatedAt"`
	Scope       Scope             `json:"scope"`
	WorkspaceID string            `json:"workspaceId"`
	Name        string            `json:"name"`
	Draft       *Draft            `json:"draft,omitempty"`
	Releases    []Release         `json:"releases"`
	Tags        map[string]string `json:"tags"`
	TagRev      uint64            `json:"tagRevision"`
}

type SaveDraftRequest struct {
	Scope            Scope  `json:"scope,omitempty"`
	SaveCurrent      bool   `json:"-"`
	WorkspaceID      string `json:"workspaceId"`
	Name             string `json:"name"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	BaseVersion      string `json:"baseVersion,omitempty"`
	SuggestedVersion string `json:"suggestedVersion,omitempty"`
	Spec             Spec   `json:"spec"`
}

type PublishRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	Name             string `json:"name"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	ExpectedTagRev   uint64 `json:"expectedTagRevision"`
	Version          string `json:"version"`
	Notes            string `json:"notes"`
	UpdateLatest     bool   `json:"updateLatest"`
}

type MoveTagRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	Name             string `json:"name"`
	Tag              string `json:"tag"`
	Version          string `json:"version"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type DeleteRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	Name             string `json:"name"`
	ExpectedDraftRev uint64 `json:"expectedDraftRevision"`
	ExpectedTagRev   uint64 `json:"expectedTagRevision"`
}

type Service interface {
	List(context.Context, string) ([]Definition, error)
	SaveDraft(context.Context, SaveDraftRequest) (Definition, error)
	DiscardDraft(context.Context, string, string, uint64) error
	Delete(context.Context, DeleteRequest) error
	Publish(context.Context, PublishRequest) (Definition, error)
	MoveTag(context.Context, MoveTagRequest) (Definition, error)
}

func (m *Memory) Delete(ctx context.Context, request DeleteRequest) error {
	if request.WorkspaceID == "" || request.Name == "" {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureWorkspace(request.WorkspaceID)
	definition := m.workspaces[request.WorkspaceID][request.Name]
	if definition == nil {
		return ErrNotFound
	}
	if err := authorizeDelete(ctx, request.WorkspaceID, definition.CreatedBy); err != nil {
		return err
	}
	draftRevision := uint64(0)
	if definition.Draft != nil {
		draftRevision = definition.Draft.Revision
	}
	if draftRevision != request.ExpectedDraftRev || definition.TagRev != request.ExpectedTagRev {
		return ErrRevisionConflict
	}
	delete(m.workspaces[request.WorkspaceID], request.Name)
	return nil
}

func (m *Memory) DiscardDraft(ctx context.Context, workspaceID, name string, expectedRevision uint64) error {
	if workspaceID == "" || name == "" {
		return ErrInvalid
	}
	if err := authorizeWrite(ctx, workspaceID); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureWorkspace(workspaceID)
	definition := m.workspaces[workspaceID][name]
	if definition == nil {
		return ErrNotFound
	}
	state, deleteDefinition, violation := versionEngine(m.now).DiscardDraft(versionState(definition), expectedRevision)
	if violation != versioned.ViolationNone {
		return versionError(violation)
	}
	if deleteDefinition {
		if err := authorizeDelete(ctx, workspaceID, definition.CreatedBy); err != nil {
			return err
		}
		delete(m.workspaces[workspaceID], name)
		return nil
	}
	touchAudit(ctx, definition, false, m.now())
	applyVersionState(definition, state)
	return nil
}

type Memory struct {
	mu         sync.RWMutex
	workspaces map[string]map[string]*Definition
	now        func() time.Time
}

func NewMemory() *Memory {
	return &Memory{workspaces: make(map[string]map[string]*Definition), now: time.Now}
}

func (m *Memory) List(_ context.Context, workspaceID string) ([]Definition, error) {
	if workspaceID == "" {
		return nil, ErrInvalid
	}
	m.mu.Lock()
	m.ensureWorkspace(workspaceID)
	definitions := []Definition{}
	for source, entries := range m.workspaces {
		for _, definition := range entries {
			if source != workspaceID && definition.Scope != ScopePublic {
				continue
			}
			cloned := cloneDefinition(definition)
			cloned.WorkspaceID = source
			if cloned.Scope == "" {
				cloned.Scope = ScopeWorkspace
			}
			visible, _ := visibleDefinition(cloned, workspaceID)
			definitions = append(definitions, visible)
		}
	}
	m.mu.Unlock()
	sort.Slice(definitions, func(i, j int) bool {
		if definitions[i].Name != definitions[j].Name {
			return definitions[i].Name < definitions[j].Name
		}
		return definitions[i].WorkspaceID < definitions[j].WorkspaceID
	})
	return definitions, nil
}

func (m *Memory) SaveDraft(ctx context.Context, request SaveDraftRequest) (Definition, error) {
	if !validSaveDraftRequest(request) {
		return Definition{}, ErrInvalid
	}
	if err := authorizeWrite(ctx, request.WorkspaceID); err != nil {
		return Definition{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureWorkspace(request.WorkspaceID)
	definition := m.workspaces[request.WorkspaceID][request.Name]
	isNew := definition == nil
	if definition == nil {
		definition = &Definition{Name: request.Name, Releases: []Release{}, Tags: map[string]string{}}
	}
	state, violation := versionEngine(m.now).SaveDraft(versionState(definition), versioned.SaveDraftRequest[Spec]{ExpectedRevision: request.ExpectedRevision, BaseVersion: request.BaseVersion, SuggestedVersion: request.SuggestedVersion, Spec: request.Spec})
	if violation != versioned.ViolationNone {
		return Definition{}, versionError(violation)
	}
	if request.SaveCurrent {
		var err error
		state, err = currentState(state, m.now())
		if err != nil {
			return Definition{}, err
		}
	}
	definition.WorkspaceID = request.WorkspaceID
	if definition.Scope == "" {
		definition.Scope = ScopeWorkspace
	}
	if request.Scope != "" {
		definition.Scope = request.Scope
	}
	touchAudit(ctx, definition, isNew, m.now())
	applyVersionState(definition, state)
	if isNew {
		m.workspaces[request.WorkspaceID][request.Name] = definition
	}
	return cloneDefinition(definition), nil
}

func (m *Memory) Publish(ctx context.Context, request PublishRequest) (Definition, error) {
	if request.WorkspaceID == "" || request.Name == "" || !versioned.ValidSemVer(request.Version) || strings.TrimSpace(request.Notes) == "" {
		return Definition{}, ErrInvalid
	}
	if err := authorizeWrite(ctx, request.WorkspaceID); err != nil {
		return Definition{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureWorkspace(request.WorkspaceID)
	definition := m.workspaces[request.WorkspaceID][request.Name]
	if definition == nil {
		return Definition{}, ErrNotFound
	}
	state, violation, err := versionEngine(m.now).Publish(versionState(definition), versioned.PublishRequest{ExpectedRevision: request.ExpectedRevision, ExpectedTagRevision: request.ExpectedTagRev, Version: request.Version, Notes: request.Notes, UpdateLatest: request.UpdateLatest})
	if err != nil {
		return Definition{}, fmt.Errorf("digest worknode spec: %w", err)
	}
	if violation != versioned.ViolationNone {
		return Definition{}, versionError(violation)
	}
	touchAudit(ctx, definition, false, m.now())
	applyVersionState(definition, state)
	return cloneDefinition(definition), nil
}

func (m *Memory) MoveTag(ctx context.Context, request MoveTagRequest) (Definition, error) {
	if request.WorkspaceID == "" || request.Name == "" || !namePattern.MatchString(request.Tag) || !versioned.ValidSemVer(request.Version) {
		return Definition{}, ErrInvalid
	}
	if err := authorizeWrite(ctx, request.WorkspaceID); err != nil {
		return Definition{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureWorkspace(request.WorkspaceID)
	definition := m.workspaces[request.WorkspaceID][request.Name]
	if definition == nil {
		return Definition{}, ErrNotFound
	}
	state, violation := versionEngine(m.now).MoveTag(versionState(definition), versioned.MoveTagRequest{Tag: request.Tag, Version: request.Version, ExpectedTagRevision: request.ExpectedRevision})
	if violation != versioned.ViolationNone {
		return Definition{}, versionError(violation)
	}
	touchAudit(ctx, definition, false, m.now())
	applyVersionState(definition, state)
	return cloneDefinition(definition), nil
}

func (m *Memory) ensureWorkspace(workspaceID string) {
	if m.workspaces[workspaceID] != nil {
		return
	}
	m.workspaces[workspaceID] = make(map[string]*Definition)
}

func validateSpec(spec Spec) error {
	if strings.TrimSpace(spec.Title) == "" || strings.TrimSpace(spec.UnitGate) == "" || !validAgentSource(spec) {
		return ErrInvalid
	}
	if err := flowspec.ValidateMCPAllowedTools(spec.MCP, spec.MCPAllowedTools); err != nil {
		return ErrInvalid
	}
	if _, err := spec.AttemptBudget.ParseTimeout(); err != nil {
		return ErrInvalid
	}
	if source := spec.ExtractionSource; source != nil {
		if !namePattern.MatchString(strings.TrimSpace(source.FlowName)) || source.FlowRevision == 0 || !namePattern.MatchString(strings.TrimSpace(source.NodeID)) || len(source.Digest) != sha256.Size*2 {
			return ErrInvalid
		}
		if _, err := hex.DecodeString(source.Digest); err != nil {
			return ErrInvalid
		}
	}
	if !spec.AllowSubagents && len(spec.Subagents) > 0 {
		return ErrInvalid
	}
	if name := strings.TrimSpace(spec.AgentRuntime.Name); name != "" {
		if _, exists := agentruntime.Lookup(name); !exists {
			return ErrInvalid
		}
	}
	if spec.AllowSubagents && len(spec.Subagents) == 0 {
		return ErrInvalid
	}
	names := make(map[string]struct{}, len(spec.Subagents))
	for _, subagent := range spec.Subagents {
		if !namePattern.MatchString(subagent.Name) || strings.TrimSpace(subagent.Model) == "" || strings.TrimSpace(subagent.Prompt) == "" {
			return ErrInvalid
		}
		if _, exists := names[subagent.Name]; exists {
			return ErrInvalid
		}
		names[subagent.Name] = struct{}{}
	}
	return nil
}

// ValidateSpec exposes the Registry's public authoring contract to trusted
// import adapters without creating a Draft as a validation side effect.
func ValidateSpec(spec Spec) error { return validateSpec(spec) }

func specDigest(spec Spec) (string, error) {
	encoded, err := json.Marshal(spec)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

func cloneSpec(spec Spec) Spec {
	spec.Employee = flowspec.CloneEmployee(spec.Employee)
	spec.Skills = append([]string{}, spec.Skills...)
	spec.MCP = append([]string{}, spec.MCP...)
	spec.MCPAllowedTools = flowspec.CloneMCPAllowedTools(spec.MCPAllowedTools)
	spec.Subagents = append([]SubagentSpec{}, spec.Subagents...)
	spec.Hooks = append([]executionmanifest.RuntimeHook(nil), spec.Hooks...)
	spec.Environment = append([]executionmanifest.EnvironmentVariable(nil), spec.Environment...)
	spec.Caches = append([]executionmanifest.VersionReference(nil), spec.Caches...)
	if spec.ExtractionSource != nil {
		source := *spec.ExtractionSource
		spec.ExtractionSource = &source
	}
	return spec
}
func cloneDefinition(definition *Definition) Definition {
	clone := Definition{CreatedBy: definition.CreatedBy, UpdatedBy: definition.UpdatedBy, CreatedAt: definition.CreatedAt, UpdatedAt: definition.UpdatedAt, Scope: definition.Scope, WorkspaceID: definition.WorkspaceID, Name: definition.Name, TagRev: definition.TagRev, Tags: make(map[string]string, len(definition.Tags)), Releases: make([]Release, len(definition.Releases))}
	for key, value := range definition.Tags {
		clone.Tags[key] = value
	}
	for index, release := range definition.Releases {
		release.Spec = cloneSpec(release.Spec)
		clone.Releases[index] = release
	}
	if definition.Draft != nil {
		draft := *definition.Draft
		draft.Spec = cloneSpec(draft.Spec)
		clone.Draft = &draft
	}
	return clone
}

func validSaveDraftRequest(request SaveDraftRequest) bool {
	return request.WorkspaceID != "" && namePattern.MatchString(request.Name) && validateSpec(request.Spec) == nil && validScope(request.Scope) && (request.SuggestedVersion == "" || versioned.ValidSemVer(request.SuggestedVersion))
}
