package v1alpha1

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

var (
	identifierPattern  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	environmentPattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
)

// Encode validates and deterministically serializes one Manifest. Struct field
// order is the canonical YAML order; yaml.v3 sorts map keys.
func Encode(manifest Manifest) ([]byte, string, error) {
	if err := Validate(manifest); err != nil {
		return nil, "", err
	}
	content, err := yaml.Marshal(manifest)
	if err != nil {
		return nil, "", fmt.Errorf("encode execution manifest: %w", err)
	}
	digest := sha256.Sum256(content)
	return content, "sha256:" + hex.EncodeToString(digest[:]), nil
}

// DecodeStrict rejects unknown YAML fields, aliases hidden as additional
// documents, invalid manifests, and a digest mismatch.
func DecodeStrict(content []byte, expectedDigest string) (Manifest, error) {
	if len(content) == 0 {
		return Manifest{}, errors.New("execution manifest YAML is required")
	}
	if expectedDigest != "" {
		digest := sha256.Sum256(content)
		if expectedDigest != "sha256:"+hex.EncodeToString(digest[:]) {
			return Manifest{}, errors.New("execution manifest digest mismatch")
		}
	}
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	decoder.KnownFields(true)
	var manifest Manifest
	if err := decoder.Decode(&manifest); err != nil {
		return Manifest{}, fmt.Errorf("decode execution manifest YAML: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return Manifest{}, errors.New("execution manifest YAML contains multiple documents")
		}
		return Manifest{}, fmt.Errorf("decode trailing execution manifest YAML: %w", err)
	}
	if err := Validate(manifest); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func Validate(manifest Manifest) error {
	if manifest.APIVersion != APIVersion || manifest.Kind != Kind {
		return errors.New("unsupported execution manifest apiVersion or kind")
	}
	if manifest.Metadata.ID == "" || !strings.HasPrefix(manifest.Metadata.TaskID, "task-") || strings.TrimSpace(manifest.Metadata.WorkspaceID) == "" || strings.TrimSpace(manifest.Metadata.CreatedByUserID) == "" || manifest.Metadata.Revision == 0 {
		return errors.New("execution manifest metadata is incomplete")
	}
	if _, err := time.Parse(time.RFC3339, manifest.Metadata.GeneratedAt); err != nil {
		return errors.New("execution manifest generatedAt must be RFC3339")
	}
	if manifest.Spec.Platform.Observability.Mode != ObservabilityModeFull {
		return errors.New("execution manifest observability mode must be full")
	}
	if capabilities := manifest.Spec.ExecutionCapabilities; capabilities != nil {
		if err := capabilities.Validate(); err != nil {
			return err
		}
		for _, stage := range manifest.Spec.Flow.WorkNodes {
			if err := capabilities.ValidateStage(stage); err != nil {
				return err
			}
		}
	}
	task := manifest.Spec.Task
	if strings.TrimSpace(task.Title) == "" || !absoluteWithin(task.Workspace, "") {
		return errors.New("task title and absolute workspace are required")
	}
	if err := validateServices(task); err != nil {
		return err
	}
	if err := validateRepository(task); err != nil {
		return err
	}
	if strings.TrimSpace(task.Requirement.Title) == "" {
		return errors.New("task requirement title is required")
	}
	if err := validateRequirement(task.Requirement); err != nil {
		return err
	}
	if err := validatePersonalMemory(task.PersonalMemory); err != nil {
		return err
	}
	if len(manifest.Spec.Flow.WorkNodes) == 0 || strings.TrimSpace(manifest.Spec.Flow.Source.Name) == "" || strings.TrimSpace(manifest.Spec.Flow.Source.Version) == "" {
		return errors.New("execution flow identity and worknodes are required")
	}
	if err := validateRecovery(manifest.Spec.Flow.Policy.Recovery); err != nil {
		return err
	}
	workNodeIDs := make(map[string]struct{}, len(manifest.Spec.Flow.WorkNodes))
	for index, stage := range manifest.Spec.Flow.WorkNodes {
		if err := validateStage(task.Workspace, stage); err != nil {
			return fmt.Errorf("stage %d: %w", index, err)
		}
		if _, exists := workNodeIDs[stage.ID]; exists {
			return fmt.Errorf("duplicate stage ID %q", stage.ID)
		}
		workNodeIDs[stage.ID] = struct{}{}
	}
	for _, stage := range manifest.Spec.Flow.WorkNodes {
		for _, dependency := range stage.DependsOn {
			if dependency == stage.ID {
				return fmt.Errorf("stage %q depends on itself", stage.ID)
			}
			if _, exists := workNodeIDs[dependency]; !exists {
				return fmt.Errorf("stage %q depends on unknown stage %q", stage.ID, dependency)
			}
		}
	}
	if hasStageCycle(manifest.Spec.Flow.WorkNodes) {
		return errors.New("execution flow contains a dependency cycle")
	}
	return validateFlowArtifactInputs(manifest.Spec.Flow)
}

func validatePersonalMemory(snapshot PersonalMemorySnapshot) error {
	if snapshot.SnapshotID == "" && snapshot.SHA256 == "" && snapshot.Profile == nil && len(snapshot.Entries) == 0 {
		return nil
	}
	if strings.TrimSpace(snapshot.SnapshotID) == "" || len(snapshot.SHA256) != sha256.Size*2 {
		return errors.New("Personal Memory snapshot identity is invalid")
	}
	if _, err := hex.DecodeString(snapshot.SHA256); err != nil || len(snapshot.Entries) > 24 {
		return errors.New("Personal Memory snapshot digest or entry budget is invalid")
	}
	if snapshot.Profile != nil && (snapshot.Profile.ProfileID == "" || snapshot.Profile.Revision == 0) {
		return errors.New("Personal Memory Agent Profile is invalid")
	}
	for _, entry := range snapshot.Entries {
		if entry.MemoryID == "" || entry.Revision == 0 || strings.TrimSpace(entry.Title) == "" || strings.TrimSpace(entry.Content) == "" {
			return errors.New("Personal Memory entry is invalid")
		}
	}
	return nil
}

func validateRequirement(requirement Requirement) error {
	if requirement.Snapshot != nil {
		if len(requirement.Sources) != 0 {
			return errors.New("requirement snapshot cannot declare live sources")
		}
		return validateRequirementSnapshot(*requirement.Snapshot)
	}
	ids := make(map[string]struct{}, len(requirement.Sources))
	for _, source := range requirement.Sources {
		if !identifierPattern.MatchString(source.ID) || strings.TrimSpace(source.Title) == "" {
			return errors.New("requirement source identity is invalid")
		}
		if _, exists := ids[source.ID]; exists {
			return fmt.Errorf("duplicate requirement source ID %q", source.ID)
		}
		ids[source.ID] = struct{}{}
		switch source.Kind {
		case "markdown":
			parsed, err := url.Parse(source.URI)
			if err != nil || parsed.Scheme != "s3" || parsed.Host == "" || strings.Trim(parsed.Path, "/") == "" || source.MediaType != "text/markdown" || source.Authentication == nil {
				return fmt.Errorf("markdown requirement %q requires a full s3 URI, text/markdown media type, and authentication", source.ID)
			}
			if err := validateAuthentication(*source.Authentication); err != nil {
				return fmt.Errorf("markdown requirement %q authentication: %w", source.ID, err)
			}
			if source.Connector != nil || len(source.Locator) != 0 {
				return fmt.Errorf("markdown requirement %q cannot declare a connector or locator", source.ID)
			}
		default:
			if !identifierPattern.MatchString(source.Kind) {
				return fmt.Errorf("requirement source %q has invalid kind %q", source.ID, source.Kind)
			}
			if source.URI != "" || source.Authentication != nil || source.Connector == nil || len(source.Locator) == 0 {
				return fmt.Errorf("connector requirement %q is incomplete", source.ID)
			}
			if err := validateConnector(*source.Connector); err != nil {
				return fmt.Errorf("requirement source %q: %w", source.ID, err)
			}
		}
	}
	return nil
}

func validateRequirementSnapshot(snapshot RequirementSnapshot) error {
	if strings.TrimSpace(snapshot.SnapshotID) == "" || !validSHA256(snapshot.SHA256) || len(snapshot.Documents) == 0 || len(snapshot.Documents) > 12 {
		return errors.New("requirement snapshot is invalid")
	}
	primary := 0
	paths := map[string]struct{}{}
	for _, document := range snapshot.Documents {
		if !identifierPattern.MatchString(document.ID) || (document.Role != "primary" && document.Role != "supplemental") || strings.TrimSpace(document.Title) == "" || strings.TrimSpace(document.Source) == "" || strings.TrimSpace(document.Version) == "" || !validSHA256(document.SHA256) || document.Size <= 0 || document.Size > 256<<10 || filepath.Base(document.Path) != document.Path || !strings.HasSuffix(document.Path, ".md") || (document.MediaType != "text/markdown" && document.MediaType != "text/plain") {
			return errors.New("requirement snapshot document is invalid")
		}
		if document.Role == "primary" {
			primary++
		}
		if _, exists := paths[document.Path]; exists {
			return errors.New("duplicate requirement snapshot path")
		}
		paths[document.Path] = struct{}{}
	}
	if primary != 1 {
		return errors.New("requirement snapshot must contain exactly one primary document")
	}
	return nil
}

func validSHA256(value string) bool {
	if !strings.HasPrefix(value, "sha256:") || len(value) != len("sha256:")+sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(strings.TrimPrefix(value, "sha256:"))
	return err == nil
}

func validateConnector(connector Connector) error {
	parsed, err := url.Parse(connector.Address)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || connector.Name == "" || connector.Version == "" {
		return errors.New("connector name, version, and HTTP(S) address are required")
	}
	if err := validateAuthentication(connector.Authentication); err != nil {
		return fmt.Errorf("connector authentication: %w", err)
	}
	for name, header := range connector.Headers {
		if strings.TrimSpace(name) == "" || populated(header.Value, header.ValueFromSystemEnv, header.ValueFromManifest) != 1 || (header.ValueFromSystemEnv != "" && !environmentPattern.MatchString(header.ValueFromSystemEnv)) {
			return fmt.Errorf("connector header %q must have exactly one valid value source", name)
		}
	}
	return nil
}

func validateServices(task Task) error {
	services := task.Sandbox.Services
	if services.CodeServer.ListenAddress != "127.0.0.1" || services.CodeServer.Port < 1 || services.CodeServer.Port > 65535 || services.CodeServer.Workspace != task.Workspace {
		return errors.New("code-server requires a loopback address, valid internal port, and Task workspace")
	}
	if services.Terminal.ListenAddress != "127.0.0.1" || services.Terminal.Port < 1 || services.Terminal.Port > 65535 || services.Terminal.Port == services.CodeServer.Port || services.Terminal.Transport != "websocket" || services.Terminal.WorkingDirectory != task.Workspace {
		return errors.New("terminal requires a loopback address, distinct valid internal port, websocket transport, and Task workspace")
	}
	return nil
}

func validateRepository(task Task) error {
	repository := task.Repository
	parsed, err := url.Parse(repository.CloneURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || repository.RepositoryID == "" || repository.Provider == "" || repository.BaseBranch == "" || repository.DeliveryBranch == "" {
		return errors.New("repository selection is incomplete")
	}
	if !absoluteWithin(repository.CloneBasePath, task.Workspace) {
		return errors.New("repository clone base path must be absolute and inside Task workspace")
	}
	if err := validateAuthentication(repository.Authentication); err != nil {
		return fmt.Errorf("repository authentication: %w", err)
	}
	return nil
}

func validateRecovery(policy RecoveryPolicy) error {
	if policy.MaxAttemptsPerStage < 1 || policy.MaxRetriesPerAttempt < 0 || policy.MaxReworksPerTarget < 0 || policy.MaxTotalReworks < 0 || policy.MaxGateRepairsPerAttempt < 0 {
		return errors.New("flow recovery limits are invalid")
	}
	return nil
}

func validateStage(taskWorkspace string, stage Stage) error {
	if !identifierPattern.MatchString(stage.ID) || strings.TrimSpace(stage.DisplayName) == "" || strings.TrimSpace(stage.Prompt) == "" || len(stage.Outputs) == 0 {
		return errors.New("stage identity, prompt, and outputs are required")
	}
	if stage.WorkspaceLayout != StageWorkspaceLayoutV1 || !absoluteWithin(stage.Workspace, filepath.Join(taskWorkspace, "worknodes")) {
		return errors.New("stage workspace must use fusion.stage-workspace/v1 inside Task worknodes root")
	}
	if err := validateModel(stage.Agent.Model); err != nil {
		return err
	}
	runtime := stage.Agent.Runtime
	if runtime.Name == "" || runtime.Version == "" || runtime.Profile.Name == "" || runtime.Profile.Version == "" || runtime.Adapter.Name == "" || runtime.Adapter.Version == "" || runtime.Resolution.ResolvedBy != "control-plane" || runtime.Resolution.ModelKey == "" {
		return errors.New("stage agent runtime resolution is incomplete")
	}
	if stage.Agent.Model.Source == ModelSourceLocalCLI {
		if runtime.Name != stage.Agent.Model.LocalCLI.RuntimeID {
			return errors.New("stage runtime must match the frozen local CLI")
		}
		if err := ValidateLocalCLIEnvironment(stage.Environment); err != nil {
			return err
		}
	}
	for _, hook := range stage.Agent.Hooks {
		if err := validateRuntimeHook(hook); err != nil {
			return err
		}
	}
	if _, err := stage.AttemptBudget.ParseTimeout(); err != nil {
		return fmt.Errorf("stage attempt timeout: %w", err)
	}
	if stage.UnitGate != nil && (stage.UnitGate.Shell == "" || strings.TrimSpace(stage.UnitGate.Command) == "") {
		return errors.New("stage unit gate requires shell and command")
	}
	for _, skill := range stage.Skills {
		if skill.Name == "" || skill.Version == "" {
			return errors.New("stage skill requires name and exact version")
		}
	}
	for _, server := range stage.MCPServers {
		if server.Transport == "stdio" {
			if err := validateStdioMCP(server); err != nil {
				return err
			}
			continue
		}
		if server.Command != "" || len(server.Args) > 0 || len(server.EnvKeys) > 0 {
			return errors.New("remote MCP cannot contain a command")
		}
		if server.Name == "" || server.Transport == "" || server.Address == "" {
			return errors.New("stage MCP server connection is incomplete")
		}
		if err := validateAuthentication(server.Authentication); err != nil {
			return fmt.Errorf("stage MCP %q authentication: %w", server.Name, err)
		}
		for name, header := range server.Headers {
			if strings.TrimSpace(name) == "" || populated(header.Value, header.ValueFromSystemEnv, header.ValueFromManifest) != 1 || (header.ValueFromSystemEnv != "" && !environmentPattern.MatchString(header.ValueFromSystemEnv)) {
				return fmt.Errorf("stage MCP %q header %q is invalid", server.Name, name)
			}
		}
	}
	subagents := make(map[string]struct{}, len(stage.Subagents))
	for _, subagent := range stage.Subagents {
		if !identifierPattern.MatchString(subagent.Name) || strings.TrimSpace(subagent.Prompt) == "" || subagent.Model.InheritFrom != "stage" || subagent.Runtime.InheritFrom != "stage" {
			return errors.New("subagent requires a unique name, prompt, and Stage model/runtime inheritance")
		}
		if _, exists := subagents[subagent.Name]; exists {
			return fmt.Errorf("duplicate subagent %q", subagent.Name)
		}
		subagents[subagent.Name] = struct{}{}
	}
	for _, interaction := range []InteractionPolicy{stage.Interaction.Questions, stage.Interaction.Approval} {
		if interaction.Enabled {
			if _, err := ParseDuration(interaction.Timeout); err != nil || strings.TrimSpace(interaction.OnTimeout) == "" {
				return errors.New("enabled interaction policy requires timeout and onTimeout")
			}
		}
	}
	if approval := stage.CompletionApproval; approval != nil {
		if strings.TrimSpace(approval.Artifact) == "" || approval.OnTimeout != "fail-task" {
			return errors.New("completion approval requires an artifact and fail-task timeout policy")
		}
		if _, err := ParseDuration(approval.Timeout); err != nil {
			return errors.New("completion approval timeout is invalid")
		}
		found := false
		for _, output := range stage.Outputs {
			if output.Name == approval.Artifact || output.Path == approval.Artifact {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("completion approval artifact %q is not a declared output", approval.Artifact)
		}
	}
	environmentNames := make(map[string]bool, len(stage.Environment))
	for _, variable := range stage.Environment {
		if environmentNames[variable.Name] {
			return fmt.Errorf("duplicate stage environment variable %q", variable.Name)
		}
		environmentNames[variable.Name] = true
		if !environmentPattern.MatchString(variable.Name) || (variable.Value != "" && variable.ValueFromSystemEnv != "") || strings.ContainsRune(variable.Value, '\x00') || (variable.ValueFromSystemEnv != "" && !environmentPattern.MatchString(variable.ValueFromSystemEnv)) {
			return fmt.Errorf("stage environment variable %q is invalid", variable.Name)
		}
	}
	for _, cache := range stage.Caches {
		if cache.Name == "" || cache.Version == "" {
			return errors.New("stage cache requires name and version")
		}
	}
	outputs := make(map[string]struct{}, len(stage.Outputs))
	for _, output := range stage.Outputs {
		if output.Name == "" || output.Type == "" || (output.Path != "" && (filepath.IsAbs(output.Path) || filepath.Clean(output.Path) != output.Path || strings.HasPrefix(output.Path, ".."+string(filepath.Separator)))) {
			return errors.New("stage output identity or relative path is invalid")
		}
		if output.SchemaRef != "" || output.SchemaDigest != "" || output.GateKind != "" {
			decoded, err := hex.DecodeString(output.SchemaDigest)
			if output.MediaType != "application/json" || output.SchemaRef == "" || err != nil || len(decoded) != sha256.Size || !identifierPattern.MatchString(output.GateKind) {
				return fmt.Errorf("stage output %q contract is invalid", output.Name)
			}
		}
		if _, exists := outputs[output.Name]; exists {
			return fmt.Errorf("duplicate stage output %q", output.Name)
		}
		outputs[output.Name] = struct{}{}
	}
	return nil
}

func validateRuntimeHook(hook RuntimeHook) error {
	if hook.Name != "knowledge-quality" || hook.Version != "1.0.0" {
		return errors.New("agent runtime hook must name an installed platform handler with an exact version")
	}
	if hook.Phase != "worknode.complete" && hook.Phase != "worknode.error" {
		return errors.New("agent runtime hook phase is unsupported by this runtime")
	}
	if hook.Order < 0 || hook.FailurePolicy != "continue" {
		return errors.New("agent runtime hook requires non-negative order and continue failure policy")
	}
	if hook.Timeout == "" {
		return errors.New("agent runtime hook timeout is required")
	}
	duration, err := ParseDuration(hook.Timeout)
	if err != nil || duration <= 0 || duration > 5*time.Second {
		return errors.New("agent runtime hook timeout must be between zero and five seconds")
	}
	seen := make(map[string]struct{}, len(hook.RequiredCapabilities))
	for _, capability := range hook.RequiredCapabilities {
		key := capability.Name + "@" + capability.Version
		if capability.Name == "" || capability.Version == "" || key == "@" {
			return errors.New("agent runtime hook capability requires name and exact version")
		}
		if _, exists := seen[key]; exists {
			return errors.New("agent runtime hook capabilities must be unique")
		}
		seen[key] = struct{}{}
	}
	return nil
}

func populated(values ...string) int {
	count := 0
	for _, value := range values {
		if value != "" {
			count++
		}
	}
	return count
}

func hasStageCycle(worknodes []Stage) bool {
	dependencies := make(map[string][]string, len(worknodes))
	for _, stage := range worknodes {
		dependencies[stage.ID] = stage.DependsOn
	}
	visiting, visited := map[string]bool{}, map[string]bool{}
	var visit func(string) bool
	visit = func(id string) bool {
		if visiting[id] {
			return true
		}
		if visited[id] {
			return false
		}
		visiting[id] = true
		for _, dependency := range dependencies[id] {
			if visit(dependency) {
				return true
			}
		}
		visiting[id] = false
		visited[id] = true
		return false
	}
	for id := range dependencies {
		if visit(id) {
			return true
		}
	}
	return false
}

func validateAuthentication(value Authentication) error {
	switch value.Type {
	case "none":
		return nil
	case "bearer":
		if environmentPattern.MatchString(value.TokenFromSystemEnv) {
			return nil
		}
	case "api-key":
		if environmentPattern.MatchString(value.APIKeyFromSystemEnv) {
			return nil
		}
	case "aws-sigv4":
		if environmentPattern.MatchString(value.RegionFromSystemEnv) && environmentPattern.MatchString(value.AccessKeyIDFromSystemEnv) && environmentPattern.MatchString(value.SecretAccessKeyFromSystemEnv) {
			return nil
		}
	}
	return errors.New("authentication system environment references are invalid")
}

func absoluteWithin(candidate, parent string) bool {
	if !filepath.IsAbs(candidate) || filepath.Clean(candidate) != candidate {
		return false
	}
	if parent == "" {
		return true
	}
	relative, err := filepath.Rel(parent, candidate)
	return err == nil && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// ParseTimeout 将省略或空字符串映射为不限时的零值；显式值必须是正 ISO-8601 时长。
// 仅 WorkNode 执行预算可省略，提问、审批和 Hook 继续使用必填 ParseDuration 合同。
func (budget AttemptBudget) ParseTimeout() (time.Duration, error) {
	if budget.Timeout == "" {
		return 0, nil
	}
	return ParseDuration(budget.Timeout)
}

// ParseDuration accepts the ISO-8601 duration subset used by Manifest budgets.
func ParseDuration(value string) (time.Duration, error) {
	if !strings.HasPrefix(value, "PT") || len(value) <= 2 {
		return 0, errors.New("duration must use PT#H#M#S")
	}
	remaining := strings.TrimPrefix(value, "PT")
	var total time.Duration
	var number strings.Builder
	for _, character := range remaining {
		if character >= '0' && character <= '9' {
			number.WriteRune(character)
			continue
		}
		if number.Len() == 0 {
			return 0, errors.New("duration contains an invalid component")
		}
		parsed, err := time.ParseDuration(number.String() + strings.ToLower(string(character)))
		if err != nil || (character != 'H' && character != 'M' && character != 'S') {
			return 0, errors.New("duration contains an invalid component")
		}
		total += parsed
		number.Reset()
	}
	if number.Len() != 0 || total <= 0 {
		return 0, errors.New("duration contains an invalid trailing component")
	}
	return total, nil
}
