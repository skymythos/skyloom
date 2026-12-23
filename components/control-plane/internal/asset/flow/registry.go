// Package flowregistry 拥有工作区私有 Flow 草稿、不可变版本与标签。
package flowregistry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/versioned"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

var (
	ErrNotFound         = errors.New("flow not found")
	ErrVersionExists    = errors.New("flow version already exists")
	ErrRevisionConflict = errors.New("flow revision conflict")
	ErrInvalid          = errors.New("invalid flow")
)

var (
	namePattern      = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	inputNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
)

type Scope string

const (
	ScopeWorkspace Scope = "workspace_private"
	ScopePublic    Scope = "public"
)

type InputDefinition struct {
	Type     string `json:"type"`
	Required *bool  `json:"required,omitempty"`
}

type Spec struct {
	Title       string                       `json:"title"`
	Description string                       `json:"description,omitempty"`
	Inputs      map[string]InputDefinition   `json:"inputs,omitempty"`
	WorkNodes   []flowspec.WorkNode          `json:"worknodes"`
	Policy      executionmanifest.FlowPolicy `json:"policy,omitempty"`
}

// Preserve the canonical JSON of releases created before FlowPolicy existed.
// A zero policy is semantic absence and must not invalidate immutable digests.
func (s Spec) MarshalJSON() ([]byte, error) {
	type wire struct {
		Title       string                        `json:"title"`
		Description string                        `json:"description,omitempty"`
		Inputs      map[string]InputDefinition    `json:"inputs,omitempty"`
		WorkNodes   []flowspec.WorkNode           `json:"worknodes"`
		Policy      *executionmanifest.FlowPolicy `json:"policy,omitempty"`
	}
	var policy *executionmanifest.FlowPolicy
	if s.Policy != (executionmanifest.FlowPolicy{}) {
		policy = &s.Policy
	}
	return json.Marshal(wire{Title: s.Title, Description: s.Description, Inputs: s.Inputs, WorkNodes: s.WorkNodes, Policy: policy})
}

// UnmarshalJSON rejects obsolete or misspelled Flow fields. In particular,
// persisted specs that still contain "stages" must fail closed instead of
// decoding into an apparently valid Flow with no WorkNodes.
func (s *Spec) UnmarshalJSON(content []byte) error {
	type wire Spec
	decoder := json.NewDecoder(strings.NewReader(string(content)))
	decoder.DisallowUnknownFields()
	var decoded wire
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	*s = Spec(decoded)
	return nil
}

type Draft = versioned.Draft[Spec]
type Release = versioned.Release[Spec]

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
	TagRevision uint64            `json:"tagRevision"`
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
	WorkspaceID         string `json:"workspaceId"`
	Name                string `json:"name"`
	ExpectedRevision    uint64 `json:"expectedRevision"`
	ExpectedTagRevision uint64 `json:"expectedTagRevision"`
	Version             string `json:"version"`
	Notes               string `json:"notes"`
	UpdateLatest        bool   `json:"updateLatest"`
}

type MoveTagRequest struct {
	WorkspaceID         string `json:"workspaceId"`
	Name                string `json:"name"`
	Tag                 string `json:"tag"`
	Version             string `json:"version"`
	ExpectedTagRevision uint64 `json:"expectedTagRevision"`
}

// PublishedReader is the execution catalog boundary. It returns immutable
// releases and their tags without loading mutable drafts. Draft-only
// definitions are absent; malformed published content still fails closed.
type PublishedReader interface {
	ListPublished(context.Context, string) ([]Definition, error)
	GetPublished(context.Context, string, string) (Definition, error)
}

type Service interface {
	PublishedReader
	List(context.Context, string) ([]Definition, error)
	Get(context.Context, string, string) (Definition, error)
	SaveDraft(context.Context, SaveDraftRequest) (Definition, error)
	Delete(context.Context, DeleteRequest) error
	DiscardDraft(context.Context, string, string, uint64) error
	Publish(context.Context, PublishRequest) (Definition, error)
	MoveTag(context.Context, MoveTagRequest) (Definition, error)
}

type Registry struct {
	mu         sync.RWMutex
	workspaces map[string]map[string]*Definition
	now        func() time.Time
}

func NewMemory() *Registry {
	return &Registry{workspaces: map[string]map[string]*Definition{}, now: time.Now}
}

func (r *Registry) List(_ context.Context, workspaceID string) ([]Definition, error) {
	if r == nil || strings.TrimSpace(workspaceID) == "" {
		return nil, ErrInvalid
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := []Definition{}
	for source, entries := range r.workspaces {
		for _, entry := range entries {
			if source != workspaceID && entry.Scope != ScopePublic {
				continue
			}
			definition, _ := visibleDefinition(cloneDefinition(entry), workspaceID)
			result = append(result, definition)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Name != result[j].Name {
			return result[i].Name < result[j].Name
		}
		return result[i].WorkspaceID < result[j].WorkspaceID
	})
	return result, nil
}

func (r *Registry) Get(ctx context.Context, workspaceID, name string) (Definition, error) {
	if r == nil || workspaceID == "" || name == "" {
		return Definition{}, ErrInvalid
	}
	definitions, err := r.List(ctx, workspaceID)
	if err != nil {
		return Definition{}, err
	}
	return SelectDefinition(definitions, workspaceID, name, "")
}

func (r *Registry) ListPublished(ctx context.Context, workspaceID string) ([]Definition, error) {
	definitions, err := r.List(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	published := make([]Definition, 0, len(definitions))
	for _, definition := range definitions {
		if len(definition.Releases) == 0 {
			continue
		}
		definition.Draft = nil
		published = append(published, definition)
	}
	return published, nil
}

func (r *Registry) GetPublished(ctx context.Context, workspaceID, name string) (Definition, error) {
	definition, err := r.Get(ctx, workspaceID, name)
	if err != nil {
		return Definition{}, err
	}
	if len(definition.Releases) == 0 {
		return Definition{}, ErrNotFound
	}
	definition.Draft = nil
	return definition, nil
}

func (r *Registry) SaveDraft(ctx context.Context, request SaveDraftRequest) (Definition, error) {
	request.Spec = NormalizeSpec(request.Spec)
	if r == nil || !validSaveDraftRequest(request) {
		return Definition{}, ErrInvalid
	}
	if err := authorizeWrite(ctx, request.WorkspaceID); err != nil {
		return Definition{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureWorkspace(request.WorkspaceID)
	entry := r.workspaces[request.WorkspaceID][request.Name]
	isNew := entry == nil
	if entry == nil {
		entry = &Definition{Scope: ScopeWorkspace, WorkspaceID: request.WorkspaceID, Name: request.Name, Tags: map[string]string{}, Releases: []Release{}}
	}
	state, violation := versionEngine(r.now).SaveDraft(versionState(entry), versioned.SaveDraftRequest[Spec]{ExpectedRevision: request.ExpectedRevision, BaseVersion: request.BaseVersion, SuggestedVersion: request.SuggestedVersion, Spec: request.Spec})
	if violation != versioned.ViolationNone {
		return Definition{}, versionError(violation)
	}
	if request.SaveCurrent {
		var err error
		state, err = currentState(state, r.now())
		if err != nil {
			return Definition{}, err
		}
	}
	if request.Scope != "" {
		entry.Scope = request.Scope
	}
	touchAudit(ctx, entry, isNew, r.now())
	applyVersionState(entry, state)
	r.workspaces[request.WorkspaceID][request.Name] = entry
	if err := r.flushLocked(); err != nil {
		return Definition{}, err
	}
	return cloneDefinition(entry), nil
}

func (r *Registry) DiscardDraft(ctx context.Context, workspaceID, name string, expectedRevision uint64) error {
	if r == nil || workspaceID == "" || name == "" {
		return ErrInvalid
	}
	if err := authorizeWrite(ctx, workspaceID); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.workspaces[workspaceID][name]
	if entry == nil {
		return ErrNotFound
	}
	state, deleteDefinition, violation := versionEngine(r.now).DiscardDraft(versionState(entry), expectedRevision)
	if violation != versioned.ViolationNone {
		return versionError(violation)
	}
	if deleteDefinition {
		if err := authorizeDelete(ctx, workspaceID, entry.CreatedBy); err != nil {
			return err
		}
		delete(r.workspaces[workspaceID], name)
	} else {
		touchAudit(ctx, entry, false, r.now())
		applyVersionState(entry, state)
	}
	return r.flushLocked()
}

func (r *Registry) Publish(ctx context.Context, request PublishRequest) (Definition, error) {
	if r == nil || !validPublishRequest(request) {
		return Definition{}, ErrInvalid
	}
	if err := authorizeWrite(ctx, request.WorkspaceID); err != nil {
		return Definition{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.workspaces[request.WorkspaceID][request.Name]
	if entry == nil {
		return Definition{}, ErrNotFound
	}
	if entry.Draft == nil || !validFlowSpec(entry.Draft.Spec) {
		return Definition{}, ErrInvalid
	}
	state, violation, err := versionEngine(r.now).Publish(versionState(entry), versioned.PublishRequest{ExpectedRevision: request.ExpectedRevision, ExpectedTagRevision: request.ExpectedTagRevision, Version: request.Version, Notes: request.Notes, UpdateLatest: request.UpdateLatest})
	if err != nil {
		return Definition{}, err
	}
	if violation != versioned.ViolationNone {
		return Definition{}, versionError(violation)
	}
	touchAudit(ctx, entry, false, r.now())
	applyVersionState(entry, state)
	if err := r.flushLocked(); err != nil {
		return Definition{}, err
	}
	return cloneDefinition(entry), nil
}

func (r *Registry) MoveTag(ctx context.Context, request MoveTagRequest) (Definition, error) {
	if r == nil || request.WorkspaceID == "" || request.Name == "" || !namePattern.MatchString(request.Tag) || !versioned.ValidSemVer(request.Version) {
		return Definition{}, ErrInvalid
	}
	if err := authorizeWrite(ctx, request.WorkspaceID); err != nil {
		return Definition{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.workspaces[request.WorkspaceID][request.Name]
	if entry == nil {
		return Definition{}, ErrNotFound
	}
	state, violation := versionEngine(r.now).MoveTag(versionState(entry), versioned.MoveTagRequest{Tag: request.Tag, Version: request.Version, ExpectedTagRevision: request.ExpectedTagRevision})
	if violation != versioned.ViolationNone {
		return Definition{}, versionError(violation)
	}
	touchAudit(ctx, entry, false, r.now())
	applyVersionState(entry, state)
	if err := r.flushLocked(); err != nil {
		return Definition{}, err
	}
	return cloneDefinition(entry), nil
}

func (r *Registry) ensureWorkspace(workspaceID string) {
	if r.workspaces[workspaceID] == nil {
		r.workspaces[workspaceID] = map[string]*Definition{}
	}
}
func (r *Registry) flushLocked() error {
	return nil
}

func validSHA(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// validFlowSpec 是发布准入：结构正确后，产物绑定必须有确定的生产者和执行顺序。
// 草稿可暂存尚未填完的绑定，不能因此发布为可执行 Release。
func validFlowSpec(spec Spec) bool {
	return validFlowStructure(spec) && validFlowArtifactInputs(spec)
}

func validFlowStructure(spec Spec) bool {
	if strings.TrimSpace(spec.Title) == "" || len(spec.WorkNodes) == 0 {
		return false
	}
	for name, input := range spec.Inputs {
		if !inputNamePattern.MatchString(strings.TrimSpace(name)) || strings.TrimSpace(input.Type) == "" {
			return false
		}
	}
	ids := map[string]bool{}
	for _, worknode := range spec.WorkNodes {
		if len(worknode.EmployeeMCPToolPolicies) != 0 || !flowspec.ValidEmployeeSource(worknode) || !namePattern.MatchString(strings.TrimSpace(worknode.ID)) || strings.TrimSpace(worknode.Title) == "" || len(worknode.Outputs) == 0 || ids[worknode.ID] {
			return false
		}
		for output, contract := range worknode.OutputContracts {
			if !declaresOutput(worknode.Outputs, output) || contract.MediaType != "application/json" || strings.TrimSpace(contract.SchemaRef) == "" || !validSHA(strings.TrimSpace(contract.SchemaDigest)) || !namePattern.MatchString(strings.TrimSpace(contract.GateKind)) {
				return false
			}
		}
		switch worknode.Kind {
		case flowspec.WorkNodeTemplate:
			if worknode.Template == nil || !validWorkNodeReference(*worknode.Template) || len(worknode.MCPAllowedTools) > 0 {
				return false
			}
		case flowspec.WorkNodeGenerated:
			if worknode.Template != nil || !flowspec.ValidEmployeeSource(worknode) || (worknode.Employee == nil && strings.TrimSpace(worknode.Model) == "") || flowspec.ValidateMCPAllowedTools(worknode.MCP, worknode.MCPAllowedTools) != nil {
				return false
			}
			if _, err := worknode.AttemptBudget.ParseTimeout(); err != nil {
				return false
			}
		default:
			return false
		}
		ids[worknode.ID] = true
	}
	for _, worknode := range spec.WorkNodes {
		seenDependencies := map[string]bool{}
		for _, dependency := range worknode.DependsOn {
			if !ids[dependency] || dependency == worknode.ID || seenDependencies[dependency] {
				return false
			}
			seenDependencies[dependency] = true
		}
	}
	visiting, visited := map[string]bool{}, map[string]bool{}
	byID := make(map[string]flowspec.WorkNode, len(spec.WorkNodes))
	for _, worknode := range spec.WorkNodes {
		byID[worknode.ID] = worknode
	}
	var visit func(string) bool
	visit = func(id string) bool {
		if visiting[id] {
			return false
		}
		if visited[id] {
			return true
		}
		visiting[id] = true
		for _, dependency := range byID[id].DependsOn {
			if !visit(dependency) {
				return false
			}
		}
		visiting[id], visited[id] = false, true
		return true
	}
	for id := range byID {
		if !visit(id) {
			return false
		}
	}
	return true
}

func validFlowArtifactInputs(spec Spec) bool {
	dependencies := make(map[string][]string, len(spec.WorkNodes))
	producers := map[string]string{}
	for _, node := range spec.WorkNodes {
		dependencies[node.ID] = node.DependsOn
		for _, output := range node.Outputs {
			producers[node.ID+"."+output] = node.ID
		}
	}
	for _, node := range spec.WorkNodes {
		for _, input := range node.Inputs {
			if executionmanifest.ValidateArtifactInput(dependencies, producers, node.ID, input) != nil {
				return false
			}
		}
	}
	return true
}

func validDraftSpec(spec Spec) bool {
	if strings.TrimSpace(spec.Title) == "" {
		return false
	}
	return len(spec.WorkNodes) == 0 || validFlowStructure(spec)
}

func declaresOutput(outputs []string, want string) bool {
	for _, output := range outputs {
		if output == want {
			return true
		}
	}
	return false
}

func validWorkNodeReference(reference flowspec.WorkNodeReference) bool {
	if !namePattern.MatchString(strings.TrimSpace(reference.Name)) {
		return false
	}
	if version := strings.TrimSpace(reference.Version); version == "" || version == "latest" {
		return strings.TrimSpace(reference.Digest) == ""
	}
	return versioned.ValidSemVer(strings.TrimSpace(reference.Version)) && validSHA(strings.TrimSpace(reference.Digest))
}

// ValidateSpec exposes the Registry's public authoring contract to trusted
// import adapters without creating a Draft as a validation side effect.
func ValidateSpec(spec Spec) bool { return validFlowSpec(NormalizeSpec(spec)) }

// ValidateDraftSpec exposes the Registry's Draft authoring contract to trusted
// import adapters without creating a Draft as a validation side effect.
func ValidateDraftSpec(spec Spec) bool { return validDraftSpec(NormalizeSpec(spec)) }
func specDigest(spec Spec) (string, error) {
	encoded, err := json.Marshal(cloneSpec(spec))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
func cloneSpec(spec Spec) Spec {
	spec.Title, spec.Description = strings.TrimSpace(spec.Title), strings.TrimSpace(spec.Description)
	if spec.Inputs != nil {
		inputs := make(map[string]InputDefinition, len(spec.Inputs))
		for name, input := range spec.Inputs {
			input.Type = strings.TrimSpace(input.Type)
			if input.Required != nil {
				required := *input.Required
				input.Required = &required
			}
			inputs[strings.TrimSpace(name)] = input
		}
		spec.Inputs = inputs
	}
	spec.WorkNodes = cloneStages(spec.WorkNodes)
	return spec
}

// NormalizeSpec keeps reusable WorkNode execution profiles out of template Flow
// invocations. Generated worknodes have no WorkNode Release authority and therefore
// retain their inline execution configuration.
func NormalizeSpec(spec Spec) Spec {
	spec = cloneSpec(spec)
	for index := range spec.WorkNodes {
		worknode := &spec.WorkNodes[index]
		if worknode.Kind == "" {
			if worknode.Template != nil {
				worknode.Kind = flowspec.WorkNodeTemplate
			} else {
				worknode.Kind = flowspec.WorkNodeGenerated
			}
		} else if worknode.Kind == "inline" && worknode.Template == nil {
			worknode.Kind = flowspec.WorkNodeGenerated
		}
		if worknode.Kind != flowspec.WorkNodeTemplate || worknode.Template == nil {
			continue
		}
		worknode.Prompt = ""
		worknode.Model = ""
		worknode.Skills, worknode.MCP, worknode.MCPAllowedTools = nil, nil, nil
		worknode.AgentRuntime = executionmanifest.AgentRuntime{}
		worknode.Hooks = nil
		worknode.Subagents = nil
		worknode.AttemptBudget = executionmanifest.AttemptBudget{}
		worknode.Interaction = executionmanifest.Interaction{}
		worknode.Environment = nil
		worknode.Caches = nil
	}
	return spec
}
func cloneStages(worknodes []flowspec.WorkNode) []flowspec.WorkNode {
	result := make([]flowspec.WorkNode, len(worknodes))
	for i, worknode := range worknodes {
		result[i] = worknode
		result[i].Employee = flowspec.CloneEmployee(worknode.Employee)
		result[i].DependsOn = append([]string(nil), worknode.DependsOn...)
		result[i].Inputs = append([]string(nil), worknode.Inputs...)
		result[i].Outputs = append([]string(nil), worknode.Outputs...)
		result[i].OutputContracts = cloneOutputContracts(worknode.OutputContracts)
		result[i].Skills, result[i].MCP, result[i].MCPAllowedTools = append([]string(nil), worknode.Skills...), append([]string(nil), worknode.MCP...), flowspec.CloneMCPAllowedTools(worknode.MCPAllowedTools)
		result[i].Hooks = append([]executionmanifest.RuntimeHook(nil), worknode.Hooks...)
		result[i].Environment = append([]executionmanifest.EnvironmentVariable(nil), worknode.Environment...)
		result[i].Caches = append([]executionmanifest.VersionReference(nil), worknode.Caches...)
		result[i].Subagents = make([]executionmanifest.Subagent, len(worknode.Subagents))
		for index, subagent := range worknode.Subagents {
			subagent.Skills = append([]executionmanifest.VersionReference(nil), subagent.Skills...)
			subagent.MCPServers = append([]string(nil), subagent.MCPServers...)
			result[i].Subagents[index] = subagent
		}
		if worknode.Template != nil {
			ref := *worknode.Template
			if strings.TrimSpace(ref.Version) == "" {
				ref.Version = "latest"
			}
			result[i].Template = &ref
		}
	}
	return result
}

func cloneOutputContracts(contracts map[string]flowspec.ArtifactContract) map[string]flowspec.ArtifactContract {
	if len(contracts) == 0 {
		return nil
	}
	result := make(map[string]flowspec.ArtifactContract, len(contracts))
	for name, contract := range contracts {
		result[name] = contract
	}
	return result
}
func cloneDefinition(entry *Definition) Definition {
	clone := *entry
	clone.Tags = map[string]string{}
	for k, v := range entry.Tags {
		clone.Tags[k] = v
	}
	clone.Releases = make([]Release, len(entry.Releases))
	for i, release := range entry.Releases {
		release.Spec = cloneSpec(release.Spec)
		clone.Releases[i] = release
	}
	if entry.Draft != nil {
		draft := *entry.Draft
		draft.Spec = cloneSpec(draft.Spec)
		clone.Draft = &draft
	}
	return clone
}

func validSaveDraftRequest(request SaveDraftRequest) bool {
	return request.WorkspaceID != "" && namePattern.MatchString(request.Name) && validDraftSpec(request.Spec) && validScope(request.Scope) && (request.SuggestedVersion == "" || versioned.ValidSemVer(request.SuggestedVersion))
}

func validPublishRequest(request PublishRequest) bool {
	return request.WorkspaceID != "" && request.Name != "" && versioned.ValidSemVer(request.Version) && strings.TrimSpace(request.Notes) != ""
}
