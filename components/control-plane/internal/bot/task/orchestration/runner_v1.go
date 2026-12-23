package remotetask

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	runnerv1semantic "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func (m *Manager) managedTaskModelKey(ctx context.Context, record persistedRecord, modelAPIKey string) (string, error) {
	if modelAPIKey != "" {
		return modelAPIKey, nil
	}
	resolved, err := m.resolveRecordModel(ctx, record)
	if err != nil {
		return "", fmt.Errorf("resolve frozen managed task model: %w", err)
	}
	resolved = refreshedFrozenModel(record.Model, resolved)
	if err := validateReplacementModel(record, resolved); err != nil {
		return "", err
	}
	if resolved.Secret == "" {
		return "", llmgateway.ErrSecretUnavailable
	}
	return resolved.Secret, nil
}

// frozenRunnerV1Spec converts the persisted control-plane decision to the
// transport-neutral Runner port model. Proto canonicalization belongs to the
// runnerclient adapter and never leaks into this module.
func frozenRunnerV1Spec(record persistedRecord, _ string) (runnerport.FrozenExecutionSpec, error) {
	request := record.Request
	if request.FrozenAt.IsZero() {
		return runnerport.FrozenExecutionSpec{}, errors.New("task frozen time is required")
	}
	frozenAt := request.FrozenAt.UTC().Truncate(time.Millisecond)
	record.Request.FrozenAt = frozenAt
	manifest, err := buildExecutionManifest(record)
	if err != nil {
		return runnerport.FrozenExecutionSpec{}, err
	}
	content, digest, err := executionmanifest.Encode(manifest)
	if err != nil {
		return runnerport.FrozenExecutionSpec{}, fmt.Errorf("encode AgentExecutionManifest: %w", err)
	}
	return runnerport.FrozenExecutionSpec{ManifestSchema: executionmanifest.APIVersion, ManifestYAML: content, ManifestSHA256: digest, FrozenAt: frozenAt}, nil
}

func buildExecutionManifest(record persistedRecord) (executionmanifest.Manifest, error) {
	request := record.Request
	if request.TaskID == "" {
		request.TaskID = record.TaskID
	}
	if request.WorkspaceID == "" {
		request.WorkspaceID = record.WorkspaceID
	}
	if strings.TrimSpace(request.Title) == "" {
		request.Title = request.TaskID
	}
	if strings.TrimSpace(request.FlowID) == "" {
		return executionmanifest.Manifest{}, errors.New("frozen Flow ID is required")
	}
	if strings.TrimSpace(request.FlowVersion) == "" {
		return executionmanifest.Manifest{}, errors.New("frozen Flow version is required")
	}
	flow, err := frozenExecutableFlow(request)
	if err != nil {
		return executionmanifest.Manifest{}, err
	}
	executionCapabilities, err := manifestExecutionCapabilities(record, request)
	if err != nil {
		return executionmanifest.Manifest{}, fmt.Errorf("validate frozen execution capabilities: %w", err)
	}
	taskWorkspace := path.Join("/workspace/tasks", request.TaskID)
	repository := manifestRepository(request, taskWorkspace)
	pricingDigest, err := opaqueDigest(record.Model.Pricing)
	if err != nil {
		return executionmanifest.Manifest{}, fmt.Errorf("digest model pricing: %w", err)
	}
	manifest := executionmanifest.Manifest{
		APIVersion: executionmanifest.APIVersion,
		Kind:       executionmanifest.Kind,
		Metadata: executionmanifest.Metadata{
			ID: "aem-" + request.TaskID, Revision: 1, TaskID: request.TaskID,
			WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID, CreatedByUserID: request.CreatedByUserID,
			GeneratedAt: request.FrozenAt.UTC().Format(time.RFC3339Nano),
		},
		Spec: executionmanifest.Spec{
			ExecutionCapabilities: executionCapabilities,
			Platform:              executionmanifest.Platform{Observability: executionmanifest.Observability{Mode: executionmanifest.ObservabilityModeFull}},
			Task: executionmanifest.Task{
				Title: request.Title, Workspace: taskWorkspace,
				Sandbox: executionmanifest.Sandbox{Services: executionmanifest.SandboxServices{
					CodeServer: executionmanifest.DeveloperService{ListenAddress: "127.0.0.1", Port: executionmanifest.DefaultCodeServerPort, Workspace: taskWorkspace},
					Terminal:   executionmanifest.TerminalService{ListenAddress: "127.0.0.1", Port: executionmanifest.DefaultTerminalPort, Transport: "websocket", WorkingDirectory: taskWorkspace},
				}},
				Repository:     repository,
				Requirement:    manifestRequirement(request),
				PersonalMemory: manifestPersonalMemory(request.PersonalMemory),
				ProjectMemory:  manifestProjectMemory(request.ProjectMemory),
				Inputs:         manifestInputs(request.FlowInputs),
			},
			Flow: executionmanifest.Flow{
				Source: manifestFlowSource(request),
				Policy: manifestFlowPolicy(request),
			},
		},
	}
	for _, worknode := range flow.WorkNodes {
		if model := strings.TrimSpace(worknode.Model); model != "" && model != "task-default" && model != record.Model.Profile {
			return executionmanifest.Manifest{}, fmt.Errorf("worknode %q model differs from frozen Task model; per-node gateways are not supported", worknode.ID)
		}
		if runtimeID := strings.TrimSpace(worknode.AgentRuntime.Name); runtimeID != "" {
			if _, exists := agentruntime.Lookup(runtimeID); !exists {
				return executionmanifest.Manifest{}, fmt.Errorf("worknode %q selects unknown Agent Runtime %q", worknode.ID, runtimeID)
			}
		}
		stage := manifestStage(record, taskWorkspace, pricingDigest, worknode)
		runtimeID := strings.TrimSpace(worknode.AgentRuntime.Name)
		if runtimeID == "" {
			runtimeID = stage.Agent.Runtime.Name
		}
		if !agentruntime.Supports(runtimeID, runnerv1semantic.ModelProtocol(stage.Agent.Model.Protocol)) {
			return executionmanifest.Manifest{}, fmt.Errorf("worknode %q Agent Runtime %q is incompatible with model protocol %q", worknode.ID, runtimeID, stage.Agent.Model.Protocol)
		}
		if executionCapabilities != nil {
			if err := executionCapabilities.ValidateStage(stage); err != nil {
				return executionmanifest.Manifest{}, err
			}
		}
		manifest.Spec.Flow.WorkNodes = append(manifest.Spec.Flow.WorkNodes, stage)
	}
	return manifest, nil
}

func manifestExecutionCapabilities(record persistedRecord, request CreateRequest) (*executionmanifest.ExecutionCapabilitySnapshot, error) {
	snapshot := request.ExecutionCapabilities
	if request.FrozenFlow != nil {
		planned := request.FrozenFlow.ExecutionCapabilities
		if !reflect.DeepEqual(snapshot, planned) {
			return nil, errors.New("Flow and Task execution capabilities differ")
		}
		snapshot = planned
	}
	if snapshot == nil {
		return nil, nil // 历史任务在引入能力快照前已冻结，恢复时沿用原合同。
	}
	if err := snapshot.Validate(); err != nil {
		return nil, err
	}
	model := record.Model
	resolved := llmgateway.ResolvedModel{GatewayID: model.GatewayID, GatewayRevision: model.GatewayRevision, CredentialRevision: model.CredentialRevision, Model: model.Profile, ProviderID: model.ProviderID, ModelID: model.ModelID, Protocol: frozenModelProtocol(model), SupportedProtocols: frozenSupportedProtocols(model)}
	if snapshot.TargetKind != executionmanifest.ExecutionTargetSandbox || snapshot.TargetID != request.Runtime.RunnerImage || snapshot.Profile.ModelSource != executionmanifest.ModelSourcePlatform || snapshot.Profile.ID != model.Profile || snapshot.Profile.ModelID != model.ModelID || snapshot.Profile.Revision != CloudExecutionProfileRevision(resolved, request.Runtime) {
		return nil, errors.New("frozen cloud execution capabilities differ from resolved model or runtime")
	}
	return snapshot.Clone(), nil
}

func manifestPersonalMemory(source PersonalMemorySnapshot) executionmanifest.PersonalMemorySnapshot {
	result := executionmanifest.PersonalMemorySnapshot{SnapshotID: source.SnapshotID, SHA256: source.SHA256, RecallEventID: source.RecallEventID, Paused: source.Paused, WorkflowLearningPaused: source.WorkflowLearningPaused, Summary: source.Summary, Entries: make([]executionmanifest.PersonalMemoryEntry, 0, len(source.Entries))}
	if source.Profile != nil {
		result.Profile = &executionmanifest.PersonalAgentProfile{ProfileID: source.Profile.ProfileID, Revision: source.Profile.Revision, Name: source.Profile.Name, Role: source.Profile.Role, BehaviorInstructions: source.Profile.BehaviorInstructions, LongTermGoals: append([]string(nil), source.Profile.LongTermGoals...)}
	}
	for _, entry := range source.Entries {
		result.Entries = append(result.Entries, executionmanifest.PersonalMemoryEntry{MemoryID: entry.MemoryID, Revision: entry.Revision, Layer: entry.Layer, Category: entry.Category, Title: entry.Title, Content: entry.Content, SourceKind: entry.SourceKind, SourceLabel: entry.SourceLabel, Reason: entry.Reason})
	}
	return result
}

func manifestProjectMemory(source ProjectMemorySnapshot) executionmanifest.ProjectMemorySnapshot {
	result := executionmanifest.ProjectMemorySnapshot{SnapshotID: source.SnapshotID, SHA256: source.SHA256, UserID: source.UserID, WorkspaceID: source.WorkspaceID, ProjectID: source.ProjectID, Entries: make([]executionmanifest.ProjectMemoryEntry, 0, len(source.Entries))}
	for _, entry := range source.Entries {
		result.Entries = append(result.Entries, executionmanifest.ProjectMemoryEntry{SourceURI: entry.SourceURI, MemoryID: entry.MemoryID, Revision: entry.Revision, Title: entry.Title, Content: entry.Content})
	}
	return result
}

func manifestRequirement(request CreateRequest) executionmanifest.Requirement {
	result := executionmanifest.Requirement{Title: request.Title}
	if request.RequirementSnapshot == nil {
		result.Sources = manifestRequirementSources(request)
		return result
	}
	documents := make([]executionmanifest.RequirementDocument, 0, len(request.RequirementSnapshot.Documents))
	for _, document := range request.RequirementSnapshot.Documents {
		documents = append(documents, executionmanifest.RequirementDocument{ID: document.ID, Role: document.Role, Kind: document.Kind, Title: document.Title, Source: document.Source, URI: document.URI, Version: document.Version, MediaType: document.MediaType, Path: document.Path, SHA256: document.SHA256, Size: document.Size})
	}
	result.Snapshot = &executionmanifest.RequirementSnapshot{SnapshotID: request.RequirementSnapshot.Ref.SnapshotID, SHA256: request.RequirementSnapshot.Ref.SHA256, Documents: documents}
	return result
}

func manifestFlowPolicy(request CreateRequest) executionmanifest.FlowPolicy {
	if request.FrozenFlow != nil && request.FrozenFlow.Policy.Recovery.MaxAttemptsPerStage > 0 {
		return request.FrozenFlow.Policy
	}
	return executionmanifest.FlowPolicy{
		Recovery: executionmanifest.RecoveryPolicy{MaxAttemptsPerStage: 4, MaxRetriesPerAttempt: 2, MaxReworksPerTarget: 2, MaxTotalReworks: 5, MaxGateRepairsPerAttempt: 2},
		Failure:  executionmanifest.FailurePolicy{BlockDependentStages: true, ContinueIndependentBranches: true},
	}
}

func manifestRepository(request CreateRequest, taskWorkspace string) executionmanifest.Repository {
	cloneURL := request.Repository
	if normalized, err := normalizeRepositoryURL(request.Repository); err == nil {
		cloneURL = normalized
	}
	provider := strings.TrimSpace(request.Git.Provider)
	if provider == "" {
		provider = "git"
	}
	repositoryID := strings.TrimSpace(request.Git.ConnectorID)
	if repositoryID == "" {
		repositoryID = "task-repository"
	}
	result := executionmanifest.Repository{
		RepositoryID: repositoryID, Provider: provider, CloneURL: cloneURL, BaseBranch: request.BaseBranch,
		DeliveryBranch: "fusion/" + request.TaskID, CloneBasePath: path.Join(taskWorkspace, "repository"),
		Authentication: executionmanifest.Authentication{Type: "bearer", TokenFromSystemEnv: "FUSION_GIT_TOKEN"},
	}
	if parsed, err := url.Parse(cloneURL); err == nil {
		result.WebURL = strings.TrimSuffix(parsed.String(), ".git")
		parts := strings.Split(strings.Trim(strings.TrimSuffix(parsed.Path, ".git"), "/"), "/")
		if len(parts) >= 2 {
			result.Owner, result.Name = strings.Join(parts[:len(parts)-1], "/"), parts[len(parts)-1]
		}
	}
	return result
}

func manifestRequirementSources(request CreateRequest) []executionmanifest.RequirementSource {
	result := make([]executionmanifest.RequirementSource, 0, len(request.Documents)+len(request.WorkItems))
	for index, document := range request.Documents {
		if strings.TrimSpace(document.URI) == "" {
			continue
		}
		parsed, _ := url.Parse(document.URI)
		if parsed != nil && parsed.Scheme == "s3" {
			authentication := executionmanifest.Authentication{Type: "aws-sigv4", RegionFromSystemEnv: "AWS_REGION", AccessKeyIDFromSystemEnv: "AWS_ACCESS_KEY_ID", SecretAccessKeyFromSystemEnv: "AWS_SECRET_ACCESS_KEY", SessionTokenFromSystemEnv: "AWS_SESSION_TOKEN"}
			result = append(result, executionmanifest.RequirementSource{ID: fmt.Sprintf("document-%d", index+1), Kind: "markdown", Title: document.Title, Required: true, URI: document.URI, MediaType: "text/markdown", Authentication: &authentication})
			continue
		}
		provider := strings.ToLower(strings.TrimSpace(document.Source))
		kind, connectorName, address, tokenEnv := "document", provider+"-document", originURL(document.URI), "FUSION_REQUIREMENT_CONNECTOR_TOKEN"
		switch provider {
		case "lark", "feishu":
			kind, connectorName, address, tokenEnv = "lark-doc", "lark-document", "https://open.feishu.cn", "FUSION_LARK_ACCESS_TOKEN"
		case "slack":
			kind, connectorName, address, tokenEnv = "slack-message", "slack-message", "https://slack.com/api", "FUSION_SLACK_ACCESS_TOKEN"
		}
		if connectorName == "-document" {
			connectorName = "http-document"
		}
		result = append(result, executionmanifest.RequirementSource{ID: fmt.Sprintf("document-%d", index+1), Kind: kind, Title: document.Title, Required: true, Connector: &executionmanifest.Connector{Name: connectorName, Version: "1.0.0", Address: address, Authentication: executionmanifest.Authentication{Type: "bearer", TokenFromSystemEnv: tokenEnv}}, Locator: map[string]any{"url": document.URI}})
	}
	for index, item := range request.WorkItems {
		if strings.TrimSpace(item.URI) == "" {
			continue
		}
		provider := strings.ToLower(strings.TrimSpace(item.Provider))
		kind := provider + "-issue"
		if provider == "github" || provider == "gitlab" {
			kind = "git-issue"
		}
		result = append(result, executionmanifest.RequirementSource{
			ID: fmt.Sprintf("work-item-%d", index+1), Kind: kind, Title: item.Title, Required: true,
			Connector: &executionmanifest.Connector{Name: provider + "-issue", Version: "1.0.0", Address: item.URI, Authentication: executionmanifest.Authentication{Type: "bearer", TokenFromSystemEnv: "FUSION_REQUIREMENT_CONNECTOR_TOKEN"}},
			Locator:   map[string]any{"key": item.Key, "url": item.URI},
		})
	}
	return result
}

func originURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return raw
	}
	return parsed.Scheme + "://" + parsed.Host
}

func manifestInputs(values map[string]string) map[string]executionmanifest.LiteralValue {
	result := make(map[string]executionmanifest.LiteralValue, len(values))
	for name, value := range values {
		result[name] = executionmanifest.LiteralValue{Type: "string", Value: value}
	}
	return result
}

func manifestFlowSource(request CreateRequest) executionmanifest.FlowSource {
	result := executionmanifest.FlowSource{Kind: "FlowRelease", Name: request.FlowID, Version: request.FlowVersion}
	if request.FrozenFlow != nil {
		result.Kind = "GeneratedFlowSnapshot"
		result.Digest = request.FrozenFlow.SHA256
	}
	return result
}

// DefaultKnowledgeQualityHookTimeout uses the integer-second Manifest contract
// understood by already frozen Runner images. It bounds local enqueue only.
const DefaultKnowledgeQualityHookTimeout = "PT1S"

func manifestRuntimeHooks(hooks []executionmanifest.RuntimeHook) []executionmanifest.RuntimeHook {
	result := append([]executionmanifest.RuntimeHook(nil), hooks...)
	for index := range result {
		hook := &result[index]
		// A previous platform release emitted this invalid duration. Repair only
		// that exact installed handler value; preserve the durable frozen request.
		if hook.Name == "knowledge-quality" && hook.Version == "1.0.0" && hook.Timeout == "PT500MS" {
			hook.Timeout = DefaultKnowledgeQualityHookTimeout
		}
	}
	return result
}

func manifestStage(record persistedRecord, taskWorkspace, pricingDigest string, worknode ExecutableStage) executionmanifest.Stage {
	prompt := strings.TrimSpace(worknode.Prompt)
	if prompt == "" {
		prompt = "Execute the declared WorkNode inputs and produce every required output."
	}
	model, descriptor, mapping, modelKey := manifestStageModelRuntime(record, pricingDigest, worknode)
	runtimeProfile := worknode.AgentRuntime.Profile
	if runtimeProfile.Name == "" || runtimeProfile.Version == "" {
		runtimeProfile = executionmanifest.VersionReference{Name: "autonomous-worknode", Version: "1.0.0"}
	}
	settings := worknode.AgentRuntime.Settings
	if settings.SessionMode == "" {
		settings.SessionMode = "persistent-per-task"
	}
	runtime := executionmanifest.AgentRuntime{Name: descriptor.RuntimeID, Version: descriptor.AgentVersion, Profile: runtimeProfile, Adapter: executionmanifest.VersionReference{Name: descriptor.AdapterPackage, Version: descriptor.AdapterVersion}, Resolution: executionmanifest.RuntimeResolution{ResolvedBy: "control-plane", Mapping: mapping, MappingRevision: "1", ModelKey: modelKey}, Settings: settings}
	budget := worknode.AttemptBudget
	// 保留旧执行定义中的显式时长；缺省值不再隐式补成 45 分钟。
	if budget.Timeout == "" && worknode.Timeout > 0 {
		budget.Timeout = isoDuration(worknode.Timeout)
	}
	interaction := worknode.Interaction
	if interaction == (executionmanifest.Interaction{}) {
		interaction = executionmanifest.Interaction{Questions: executionmanifest.InteractionPolicy{Enabled: true, Timeout: "PT24H", OnTimeout: "fail-task"}}
	}
	result := executionmanifest.Stage{
		EmployeeID: worknode.EmployeeID,
		ID:         worknode.ID, DisplayName: worknode.Title, DependsOn: append([]string(nil), worknode.DependsOn...),
		Workspace: path.Join(taskWorkspace, "worknodes", worknode.ID), WorkspaceLayout: executionmanifest.StageWorkspaceLayoutV1,
		Inputs: make(map[string]executionmanifest.InputBinding, len(worknode.Inputs)),
		Agent: executionmanifest.Agent{
			Model:   model,
			Runtime: runtime,
			Hooks:   manifestRuntimeHooks(worknode.Hooks),
		},
		Prompt: prompt, AttemptBudget: budget,
		Interaction:        interaction,
		Subagents:          cloneManifestSubagents(worknode.Subagents),
		Environment:        append([]executionmanifest.EnvironmentVariable(nil), worknode.Environment...),
		Caches:             append([]executionmanifest.VersionReference(nil), worknode.Caches...),
		PromoteChanges:     worknode.PromoteChanges,
		CompletionApproval: manifestCompletionApproval(worknode.CompletionApproval),
	}
	for _, input := range worknode.Inputs {
		name := path.Base(input)
		if _, exists := result.Inputs[name]; exists {
			name = strings.ReplaceAll(input, ".", "-")
		}
		result.Inputs[name] = executionmanifest.InputBinding{From: input}
	}
	for _, output := range worknode.Outputs {
		contract := worknode.OutputContracts[output]
		mediaType := contract.MediaType
		if mediaType == "" {
			mediaType = "text/markdown"
		}
		result.Outputs = append(result.Outputs, executionmanifest.StageOutput{Name: path.Base(output), Type: "document", MediaType: mediaType, Path: output, SchemaRef: contract.SchemaRef, SchemaDigest: contract.SchemaDigest, GateKind: contract.GateKind, Required: true})
	}
	if worknode.UnitGate != nil {
		result.UnitGate = &executionmanifest.UnitGate{Shell: "bash", Command: strings.Join(append([]string{worknode.UnitGate.Command}, worknode.UnitGate.Args...), " ")}
	}
	result.Skills, result.MCPServers = manifestStageCapabilities(record, worknode.ID)
	return result
}

func manifestStageModelRuntime(record persistedRecord, pricingDigest string, worknode ExecutableStage) (executionmanifest.Model, agentruntime.Descriptor, string, string) {
	applyManifestModelDefaults(&record)
	profile := strings.TrimSpace(worknode.Model)
	if profile == "" || profile == "task-default" {
		profile = record.Model.Profile
	}
	protocol := frozenModelProtocol(record.Model)
	runtimeID := strings.TrimSpace(worknode.AgentRuntime.Name)
	descriptor, exists := agentruntime.Lookup(runtimeID)
	mapping := "explicit-compatible-runtime"
	if record.Model.SupportedProtocols != nil {
		if runtimeID == "" {
			runtimeID = "pi"
			mapping = "default-compatible-runtime"
		}
		descriptor, _ = agentruntime.Lookup(runtimeID)
		protocol, _ = selectTaskCLIProtocol(llmgateway.ResolvedModel{Protocol: protocol, SupportedProtocols: frozenSupportedProtocols(record.Model)}, runtimeID)
	} else if runtimeID == "" || !exists || !agentruntime.Supports(runtimeID, protocol) {
		descriptor, _ = agentruntime.Default(protocol)
		mapping = "default-compatible-runtime"
	}
	address := record.ModelBaseURL
	if record.Model.SupportedProtocols != nil {
		address = llmgateway.RuntimeBaseURL(address, protocol)
	}
	model := executionmanifest.Model{Provider: record.Model.ProviderID, Name: record.Model.ModelID, Profile: profile, Protocol: string(protocol), RuntimeCapabilities: (modelv1.Capabilities{ContextWindowTokens: record.Model.ContextWindowTokens, MaxOutputTokens: record.Model.MaxOutputTokens, InputModalities: record.Model.InputModalities}).ToRuntime(), Gateway: executionmanifest.ModelGateway{ID: record.Model.GatewayID, Revision: record.Model.GatewayRevision, CredentialRevision: record.Model.CredentialRevision, Address: address, APIKeyFromSystemEnv: runnerv1semantic.RunnerModelAPIKeyEnv, PricingDigest: pricingDigest}}
	return model, descriptor, mapping, record.Model.ProviderID + "/" + record.Model.ModelID
}

// applyManifestModelDefaults 仅补齐旧冻结记录的缺省值，不改变已绑定的路由。
func applyManifestModelDefaults(record *persistedRecord) {
	if record.Model.ProviderID == "" {
		record.Model.ProviderID = "openai"
	}
	if record.Model.ModelID == "" {
		record.Model.ModelID = "default"
	}
	if record.Model.Profile == "" {
		record.Model.Profile = "default"
	}
	if record.Model.GatewayID == "" {
		record.Model.GatewayID = "default"
	}
	if record.Model.GatewayRevision == 0 {
		record.Model.GatewayRevision = 1
	}
	if record.Model.CredentialRevision == 0 {
		record.Model.CredentialRevision = 1
	}
}

func stageAgentSnapshot(worknode executionmanifest.Stage) StageAgentSnapshot {
	descriptor, _ := agentruntime.Lookup(worknode.Agent.Runtime.Name)
	result := StageAgentSnapshot{
		EmployeeID: worknode.EmployeeID,
		Model: StageAgentModelSnapshot{
			ProviderID: worknode.Agent.Model.Provider,
			ModelID:    worknode.Agent.Model.Name,
			Profile:    worknode.Agent.Model.Profile,
			Protocol:   worknode.Agent.Model.Protocol,
		},
		Runtime: StageAgentRuntimeSnapshot{
			Driver:          "acp",
			ID:              worknode.Agent.Runtime.Name,
			DisplayName:     descriptor.DisplayName,
			Version:         worknode.Agent.Runtime.Version,
			Adapter:         worknode.Agent.Runtime.Adapter.Name,
			AdapterVersion:  worknode.Agent.Runtime.Adapter.Version,
			ProtocolVersion: descriptor.ACPProtocolVersion,
		},
		Prompt:    worknode.Prompt,
		Subagents: make([]StageSubagentSnapshot, 0, len(worknode.Subagents)),
		Skills:    make([]StageCapabilitySnapshot, 0, len(worknode.Skills)),
		MCP:       make([]StageCapabilitySnapshot, 0, len(worknode.MCPServers)),
	}
	if result.Runtime.DisplayName == "" {
		result.Runtime.DisplayName = worknode.Agent.Runtime.Name
	}
	for _, skill := range worknode.Skills {
		result.Skills = append(result.Skills, StageCapabilitySnapshot{Name: skill.Name, Version: skill.Version})
	}
	for _, server := range worknode.MCPServers {
		result.MCP = append(result.MCP, StageCapabilitySnapshot{Name: server.Name, Version: server.Version})
	}
	for _, subagent := range worknode.Subagents {
		snapshot := StageSubagentSnapshot{Name: subagent.Name, Description: subagent.Description, Prompt: subagent.Prompt, ModelInheritFrom: subagent.Model.InheritFrom, RuntimeInheritFrom: subagent.Runtime.InheritFrom, MCP: append([]string(nil), subagent.MCPServers...), Skills: make([]StageCapabilitySnapshot, 0, len(subagent.Skills))}
		for _, skill := range subagent.Skills {
			snapshot.Skills = append(snapshot.Skills, StageCapabilitySnapshot{Name: skill.Name, Version: skill.Version})
		}
		result.Subagents = append(result.Subagents, snapshot)
	}
	return result
}

func frozenModelProtocol(model ModelSelection) runnerv1semantic.ModelProtocol {
	protocol := runnerv1semantic.ModelProtocol(model.Protocol)
	if protocol.Valid() {
		return protocol
	}
	if strings.EqualFold(model.ProviderID, "anthropic") {
		return runnerv1semantic.ModelProtocolAnthropicMessages
	}
	return runnerv1semantic.ModelProtocolOpenAIResponses
}

func manifestStageCapabilities(record persistedRecord, workNodeID string) ([]executionmanifest.VersionReference, []executionmanifest.MCPServer) {
	profileSkills, profileMCP := map[string]bool{}, map[string]bool{}
	for _, profile := range record.CapabilityLock.StageProfiles {
		if profile.WorkNodeID == workNodeID {
			for _, id := range profile.Skills {
				profileSkills[id] = true
			}
			for _, id := range profile.MCP {
				profileMCP[id] = true
			}
		}
	}
	skills := make([]executionmanifest.VersionReference, 0, len(record.CapabilityLock.Skills))
	for _, skill := range record.CapabilityLock.Skills {
		if profileSkills[skill.ID] {
			skills = append(skills, executionmanifest.VersionReference{Name: skill.SkillName, Version: skill.Version})
		}
	}
	servers := make([]executionmanifest.MCPServer, 0)
	for _, server := range record.CapabilityLock.StdioMCP {
		if profileMCP[server.ID] {
			servers = append(servers, executionmanifest.MCPServer{Name: server.ServerName, Version: server.Version, Transport: "stdio", Command: server.Command, Args: append([]string(nil), server.Args...), EnvKeys: append([]string(nil), server.EnvKeys...), Authentication: executionmanifest.Authentication{Type: "none"}})
		}
	}
	for _, server := range record.CapabilityLock.LocalMCP {
		if profileMCP[server.ID] {
			servers = append(servers, executionmanifest.MCPServer{Name: server.ServerName, Version: server.Version, Transport: server.Transport, Address: fmt.Sprintf("http://127.0.0.1:%d%s", server.Port, server.EndpointPath), Authentication: executionmanifest.Authentication{Type: "none"}})
		}
	}
	for _, server := range record.CapabilityLock.RemoteMCP {
		if !profileMCP[server.ID] {
			continue
		}
		// Remote credentials and upstream network access belong exclusively to
		// the per-capability localhost proxy sidecar. The WorkNode Agent receives
		// neither the upstream address nor credential environment names.
		servers = append(servers, executionmanifest.MCPServer{Name: server.ServerName, Version: server.Version, Transport: server.Transport, Address: fmt.Sprintf("http://127.0.0.1:%d%s", server.ProxyPort, server.EndpointPath), Authentication: executionmanifest.Authentication{Type: "none"}})
	}
	return skills, servers
}

func isoDuration(value time.Duration) string {
	seconds := int64(value / time.Second)
	hours, seconds := seconds/3600, seconds%3600
	minutes, seconds := seconds/60, seconds%60
	var result strings.Builder
	result.WriteString("PT")
	if hours > 0 {
		result.WriteString(strconv.FormatInt(hours, 10))
		result.WriteByte('H')
	}
	if minutes > 0 {
		result.WriteString(strconv.FormatInt(minutes, 10))
		result.WriteByte('M')
	}
	if seconds > 0 || (hours == 0 && minutes == 0) {
		result.WriteString(strconv.FormatInt(seconds, 10))
		result.WriteByte('S')
	}
	return result.String()
}

func frozenExecutableFlow(request CreateRequest) (ExecutableFlow, error) {
	var flow ExecutableFlow
	switch {
	case request.ExecutableFlow != nil:
		flow = cloneExecutableFlow(*request.ExecutableFlow)
	case request.FrozenFlow != nil:
		if err := flowplanner.VerifySnapshotDigest(*request.FrozenFlow); err != nil {
			return ExecutableFlow{}, fmt.Errorf("compile frozen Flow: %w", err)
		}
		for _, planned := range request.FrozenFlow.WorkNodes {
			if planned.Employee != nil {
				return ExecutableFlow{}, errors.New("employee WorkNode must be resolved before Flow freeze")
			}
			outputs := make([]string, len(planned.Outputs))
			for index, output := range planned.Outputs {
				outputs[index] = planned.ID + "." + output
			}
			flow.WorkNodes = append(flow.WorkNodes, ExecutableStage{EmployeeID: planned.EmployeeID, ID: planned.ID, Title: planned.Title, Prompt: planned.Prompt, Model: planned.Model, DependsOn: append([]string(nil), planned.DependsOn...), Inputs: append([]string(nil), planned.Inputs...), Outputs: outputs, OutputContracts: prefixedFlowOutputContracts(planned.ID, planned.OutputContracts), CompletionApproval: prefixedCompletionApproval(planned.ID, planned.CompletionApproval), PromoteChanges: planned.PromoteChanges, AgentRuntime: planned.AgentRuntime, Hooks: append([]executionmanifest.RuntimeHook(nil), planned.Hooks...), Subagents: cloneManifestSubagents(planned.Subagents), AttemptBudget: planned.AttemptBudget, Interaction: planned.Interaction, Environment: append([]executionmanifest.EnvironmentVariable(nil), planned.Environment...), Caches: append([]executionmanifest.VersionReference(nil), planned.Caches...)})
		}
	default:
		return ExecutableFlow{}, errors.New("frozen executable Flow is required")
	}
	if err := resolveCompletionApprovals(&flow, request.FlowInputs); err != nil {
		return ExecutableFlow{}, fmt.Errorf("resolve completion approval: %w", err)
	}
	if err := validateExecutableFlow(flow); err != nil {
		return ExecutableFlow{}, fmt.Errorf("validate frozen Flow: %w", err)
	}
	return flow, nil
}

// applyKnowledgeQualityHooks adds only missing platform Hooks. A published
// Flow may already pin a phase; policy resolution must not replace that
// definition-owned configuration during Task freeze.
func applyKnowledgeQualityHooks(flow *ExecutableFlow, defaults []executionmanifest.RuntimeHook) {
	if flow == nil || len(defaults) == 0 {
		return
	}
	for index := range flow.WorkNodes {
		existing := make(map[string]struct{}, len(flow.WorkNodes[index].Hooks))
		for _, hook := range flow.WorkNodes[index].Hooks {
			existing[hook.Name+"@"+hook.Version+":"+hook.Phase] = struct{}{}
		}
		for _, hook := range defaults {
			key := hook.Name + "@" + hook.Version + ":" + hook.Phase
			if _, found := existing[key]; found {
				continue
			}
			flow.WorkNodes[index].Hooks = append(flow.WorkNodes[index].Hooks, hook)
			existing[key] = struct{}{}
		}
	}
}

func resolveCompletionApprovals(flow *ExecutableFlow, inputs map[string]string) error {
	for index := range flow.WorkNodes {
		approval := flow.WorkNodes[index].CompletionApproval
		if approval == nil || approval.EnabledWhenInput == "" {
			continue
		}
		value := strings.TrimSpace(inputs[approval.EnabledWhenInput])
		switch value {
		case "", "false":
			flow.WorkNodes[index].CompletionApproval = nil
		case "true":
			approval.EnabledWhenInput = ""
		default:
			return fmt.Errorf("input %q must be true or false", approval.EnabledWhenInput)
		}
	}
	return nil
}

func cloneExecutableFlow(value ExecutableFlow) ExecutableFlow {
	result := ExecutableFlow{WorkNodes: make([]ExecutableStage, len(value.WorkNodes))}
	for index, worknode := range value.WorkNodes {
		worknode.DependsOn = append([]string(nil), worknode.DependsOn...)
		worknode.Inputs = append([]string(nil), worknode.Inputs...)
		worknode.Outputs = append([]string(nil), worknode.Outputs...)
		worknode.OutputContracts = cloneFlowOutputContracts(worknode.OutputContracts)
		worknode.CompletionApproval = cloneCompletionApproval(worknode.CompletionApproval)
		worknode.Hooks = append([]executionmanifest.RuntimeHook(nil), worknode.Hooks...)
		worknode.Subagents = cloneManifestSubagents(worknode.Subagents)
		worknode.Environment = append([]executionmanifest.EnvironmentVariable(nil), worknode.Environment...)
		worknode.Caches = append([]executionmanifest.VersionReference(nil), worknode.Caches...)
		if worknode.UnitGate != nil {
			gate := *worknode.UnitGate
			gate.Args = append([]string(nil), gate.Args...)
			worknode.UnitGate = &gate
		}
		result.WorkNodes[index] = worknode
	}
	return result
}

func cloneManifestSubagents(values []executionmanifest.Subagent) []executionmanifest.Subagent {
	result := make([]executionmanifest.Subagent, len(values))
	for index, value := range values {
		value.Skills = append([]executionmanifest.VersionReference(nil), value.Skills...)
		value.MCPServers = append([]string(nil), value.MCPServers...)
		result[index] = value
	}
	return result
}

func cloneFlowOutputContracts(contracts map[string]flowspec.ArtifactContract) map[string]flowspec.ArtifactContract {
	if len(contracts) == 0 {
		return nil
	}
	result := make(map[string]flowspec.ArtifactContract, len(contracts))
	for output, contract := range contracts {
		result[output] = contract
	}
	return result
}

func prefixedFlowOutputContracts(workNodeID string, contracts map[string]flowspec.ArtifactContract) map[string]flowspec.ArtifactContract {
	if len(contracts) == 0 {
		return nil
	}
	result := make(map[string]flowspec.ArtifactContract, len(contracts))
	for output, contract := range contracts {
		result[workNodeID+"."+output] = contract
	}
	return result
}

func cloneCompletionApproval(value *flowspec.CompletionApproval) *flowspec.CompletionApproval {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func prefixedCompletionApproval(workNodeID string, value *flowspec.CompletionApproval) *flowspec.CompletionApproval {
	cloned := cloneCompletionApproval(value)
	if cloned != nil {
		cloned.Artifact = workNodeID + "." + cloned.Artifact
	}
	return cloned
}

func manifestCompletionApproval(value *flowspec.CompletionApproval) *executionmanifest.CompletionApproval {
	if value == nil {
		return nil
	}
	return &executionmanifest.CompletionApproval{Artifact: value.Artifact, Timeout: value.Timeout, OnTimeout: value.OnTimeout}
}

func validateExecutableFlow(flow ExecutableFlow) error {
	if len(flow.WorkNodes) == 0 {
		return errors.New("flow requires at least one worknode")
	}
	worknodes, outputs := make(map[string]struct{}, len(flow.WorkNodes)), make(map[string]string)
	for _, worknode := range flow.WorkNodes {
		if strings.TrimSpace(worknode.ID) == "" {
			return errors.New("worknode ID is required")
		}
		if _, exists := worknodes[worknode.ID]; exists {
			return fmt.Errorf("duplicate worknode ID %q", worknode.ID)
		}
		worknodes[worknode.ID] = struct{}{}
		for _, output := range worknode.Outputs {
			producer, exists := outputs[output]
			if strings.TrimSpace(output) == "" || exists {
				return fmt.Errorf("invalid or duplicate output %q from %q", output, producer)
			}
			outputs[output] = worknode.ID
		}
	}
	for _, worknode := range flow.WorkNodes {
		for _, dependency := range worknode.DependsOn {
			if dependency == worknode.ID {
				return fmt.Errorf("worknode %q depends on itself", worknode.ID)
			}
			if _, exists := worknodes[dependency]; !exists {
				return fmt.Errorf("worknode %q depends on unknown worknode %q", worknode.ID, dependency)
			}
		}
		for _, input := range worknode.Inputs {
			if !strings.HasPrefix(input, "task.") {
				if _, exists := outputs[input]; !exists {
					return fmt.Errorf("worknode %q requires unknown artifact %q", worknode.ID, input)
				}
			}
		}
	}
	visiting, visited := make(map[string]bool), make(map[string]bool)
	dependencies := make(map[string][]string, len(flow.WorkNodes))
	for _, worknode := range flow.WorkNodes {
		dependencies[worknode.ID] = worknode.DependsOn
	}
	var visit func(string) error
	visit = func(id string) error {
		if visiting[id] {
			return errors.New("flow contains a dependency cycle")
		}
		if visited[id] {
			return nil
		}
		visiting[id] = true
		for _, dependency := range dependencies[id] {
			if err := visit(dependency); err != nil {
				return err
			}
		}
		visiting[id], visited[id] = false, true
		return nil
	}
	for id := range worknodes {
		if err := visit(id); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) hydrateRunnerEvent(taskID string, event TaskEvent) TaskEvent {
	if event.Snapshot == nil {
		return event
	}
	m.mu.RLock()
	record, exists := m.records[taskID]
	m.mu.RUnlock()
	if !exists {
		return event
	}
	snapshot := hydrateRunnerSnapshot(initialSnapshot(record), *event.Snapshot)
	event.Snapshot = &snapshot
	return event
}

func hydrateRunnerSnapshot(base, execution TaskSnapshot) TaskSnapshot {
	result := base.Clone()
	result.Status = execution.Status
	result.RuntimeAvailable = execution.RuntimeAvailable
	result.RuntimeGeneration = execution.RuntimeGeneration
	result.ExecutionGeneration = execution.ExecutionGeneration
	result.MergeRequest = execution.MergeRequest
	result.PendingApproval = execution.PendingApproval
	result.Questions = execution.Clone().Questions
	if len(execution.WorkNodes) > 0 {
		metadata := make(map[string]StageSnapshot, len(result.WorkNodes))
		for _, worknode := range result.WorkNodes {
			metadata[worknode.ID] = worknode
		}
		result.WorkNodes = make([]StageSnapshot, len(execution.WorkNodes))
		for index, worknode := range execution.WorkNodes {
			if frozen, ok := metadata[worknode.ID]; ok {
				if worknode.Title == "" {
					worknode.Title = frozen.Title
				}
				if len(worknode.DependsOn) == 0 {
					worknode.DependsOn = append([]string(nil), frozen.DependsOn...)
				}
				if len(worknode.Inputs) == 0 {
					worknode.Inputs = append([]string(nil), frozen.Inputs...)
				}
				if len(worknode.Outputs) == 0 {
					worknode.Outputs = append([]string(nil), frozen.Outputs...)
				}
				if !worknode.Agent.Recorded() {
					worknode.Agent = frozen.Agent.Clone()
				}
			}
			result.WorkNodes[index] = worknode
		}
	}
	return result
}

func opaqueDigest(value any) (string, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(digest[:]), nil
}
