package acpdriver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	acp "github.com/coder/acp-go-sdk"
)

func replaceEnvironment(environment []string, name, value string) []string {
	prefix := name + "="
	result := environment[:0]
	for _, item := range environment {
		if !strings.HasPrefix(item, prefix) {
			result = append(result, item)
		}
	}
	return append(result, prefix+value)
}

func acpHeaders(values map[string]string) []acp.HttpHeader {
	result := make([]acp.HttpHeader, 0, len(values))
	for name, value := range values {
		result = append(result, acp.HttpHeader{Name: name, Value: value})
	}
	return result
}

// gatewayHeaders is used by adapters whose gateway handshake faithfully
// forwards its credential. Claude uses its native credential environment below
// because claude-agent-acp (verified through 0.84.0) replaces ANTHROPIC_AUTH_TOKEN with a blank
// login-bypass value after receiving authenticate, which breaks compatible
// providers such as DeepSeek before the first Messages request.
func gatewayHeaders(resolved model.Resolved) map[string]string {
	return map[string]string{"Authorization": "Bearer " + resolved.Secret}
}

func effectiveProtocol(raw, providerID string) runnerv1.ModelProtocol {
	protocol := runnerv1.ModelProtocol(raw)
	if !protocol.Valid() {
		return inferredModelProtocol(providerID)
	}
	return protocol
}

func enforceModelLock(request dagrun.StageRequest, resolved model.Resolved) error {
	lock := request.Model
	if lock.Source == executionmanifest.ModelSourceLocalCLI || resolved.Source == executionmanifest.ModelSourceLocalCLI {
		if lock.Source != resolved.Source || !model.SameLocalCLI(lock.LocalCLI, resolved.LocalCLI) || request.Stage.AgentRuntime.RuntimeID != resolved.LocalCLI.RuntimeID {
			return fmt.Errorf("stage %q local CLI lock does not match frozen profile", request.Stage.ID)
		}
		return nil
	}
	if !remoteModelLockMatches(lock, resolved) {
		return fmt.Errorf("stage %q model lock does not match the injected task credential", request.Stage.ID)
	}
	return nil
}

func remoteModelLockMatches(lock dagrun.ModelSelection, resolved model.Resolved) bool {
	if lock.GatewayID != resolved.GatewayID || lock.GatewayRevision != resolved.GatewayRevision || lock.CredentialRevision != resolved.CredentialRevision {
		return false
	}
	if lock.Profile != resolved.Model || lock.ProviderID != resolved.ProviderID || lock.ModelID != resolved.ModelID {
		return false
	}
	if lock.ContextWindowTokens != resolved.ContextWindowTokens || lock.MaxOutputTokens != resolved.MaxOutputTokens || !slices.Equal(lock.InputModalities, resolved.InputModalities) {
		return false
	}
	return effectiveProtocol(lock.Protocol, lock.ProviderID) == effectiveProtocol(resolved.Protocol, resolved.ProviderID)
}

func inferredModelProtocol(providerID string) runnerv1.ModelProtocol {
	if strings.EqualFold(strings.TrimSpace(providerID), "anthropic") {
		return runnerv1.ModelProtocolAnthropicMessages
	}
	return runnerv1.ModelProtocolOpenAIResponses
}

func enforceSessionModelForSource(ctx context.Context, client *acp.ClientSideConnection, session acp.NewSessionResponse, selection dagrun.ModelSelection, runtimeID string) error {
	if selection.Source == executionmanifest.ModelSourceLocalCLI && selection.ModelID == "" {
		return nil
	}
	return enforceSessionModel(ctx, client, session, agentruntime.ModelValueForRoute(runtimeID, selection.ModelID, selection.Protocol, false))
}

func enforceSessionModel(ctx context.Context, client *acp.ClientSideConnection, session acp.NewSessionResponse, target string) error {
	return selectSessionModel(ctx, client, session, target, false)
}

func selectSessionModel(ctx context.Context, client *acp.ClientSideConnection, session acp.NewSessionResponse, target string, force bool) error {
	if strings.TrimSpace(target) == "" {
		return errors.New("frozen Stage model ID is required")
	}
	option, exists := modelOption(session.ConfigOptions)
	if !exists {
		// Adapters may expose model selection only through their native process
		// configuration. That environment is frozen before the process starts.
		return nil
	}
	current := string(option.CurrentValue)
	if current == target && !force {
		return nil
	}
	if !hasSelectOptionValue(option.Options, target) {
		return fmt.Errorf("ACP adapter does not offer frozen model %q (current %q)", target, current)
	}
	updated, err := client.SetSessionConfigOption(ctx, acp.SetSessionConfigOptionRequest{ValueId: &acp.SetSessionConfigOptionValueId{
		SessionId: session.SessionId,
		ConfigId:  option.Id,
		Value:     acp.SessionConfigValueId(target),
	}})
	if err != nil {
		return fmt.Errorf("select frozen ACP model %q: %w", target, err)
	}
	selected, exists := modelOption(updated.ConfigOptions)
	if !exists || string(selected.CurrentValue) != target {
		return fmt.Errorf("ACP adapter did not retain frozen model %q", target)
	}
	return nil
}

func hasSelectOptionValue(options acp.SessionConfigSelectOptions, target string) bool {
	for _, option := range selectOptions(options) {
		if string(option.Value) == target {
			return true
		}
	}
	return false
}

func selectOptions(options acp.SessionConfigSelectOptions) []acp.SessionConfigSelectOption {
	if options.Ungrouped != nil {
		return append([]acp.SessionConfigSelectOption(nil), (*options.Ungrouped)...)
	}
	if options.Grouped == nil {
		return nil
	}
	var result []acp.SessionConfigSelectOption
	for _, group := range *options.Grouped {
		result = append(result, group.Options...)
	}
	return result
}

func modelOption(options []acp.SessionConfigOption) (acp.SessionConfigOptionSelect, bool) {
	for _, option := range options {
		if option.Select == nil {
			continue
		}
		category := ""
		if option.Select.Category != nil {
			category = string(*option.Select.Category)
		}
		if category == "model" || option.Select.Id == "model" {
			return *option.Select, true
		}
	}
	return acp.SessionConfigOptionSelect{}, false
}

type limitedWriter struct {
	writer    *bytes.Buffer
	remaining int
}

func (w *limitedWriter) Write(value []byte) (int, error) {
	original := len(value)
	if w.remaining > 0 {
		if len(value) > w.remaining {
			value = value[:w.remaining]
		}
		_, _ = w.writer.Write(value)
		w.remaining -= len(value)
	}
	return original, nil
}

func stagePrompt(request dagrun.StageRequest) string {
	base := strings.TrimSpace(request.Stage.Prompt)
	if base == "" {
		base = "Complete this frozen workflow stage autonomously and verify the work."
	}
	// 人的恢复意图只进入目标节点这次 Prompt，不改变冻结 Flow 或注入下游节点。
	if directive := request.ResumeDirective; directive != nil {
		if directive.Text != "" {
			base += "\n\n## Human correction for this resumed attempt\n\n" + directive.Text
		}
		if directive.Markdown != "" {
			base += "\n\n## Supporting Markdown supplied for this attempt\n\n" + directive.Markdown
		}
	}
	return base
}

func materializeStageContext(request dagrun.StageRequest) (string, error) {
	type artifact struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	type manifest struct {
		Artifacts []artifact `json:"artifacts"`
	}
	declared := make([]string, 0, len(request.Stage.Outputs))
	artifacts := make([]artifact, 0, len(request.Stage.Outputs))
	for _, output := range request.Stage.Outputs {
		declared = append(declared, "- "+filepath.Join(request.OutputDir, output))
		artifacts = append(artifacts, artifact{Name: output, Path: output})
	}
	artifactManifest, err := json.Marshal(manifest{Artifacts: artifacts})
	if err != nil {
		return "", fmt.Errorf("encode Stage execution context: %w", err)
	}
	if len(declared) == 0 {
		declared = append(declared, "- 无 / None")
	}
	requirement := ""
	if request.TaskContext.RequirementPath != "" {
		requirement = fmt.Sprintf("\n## Frozen requirements\n\n- Index: %s/index.json\n- Snapshot: %s\n- Digest: %s\n- Read the index and declared requirement files before making conclusions.\n", request.TaskContext.RequirementPath, request.TaskContext.RequirementSnapshotID, request.TaskContext.RequirementSHA256)
	}
	if request.TaskContext.WorkspaceInputsPath != "" {
		requirement += fmt.Sprintf("\n## Checkpoint Task materials\n\n- Directory: %s\n- Read the complete Task material directory captured for this execution generation.\n", request.TaskContext.WorkspaceInputsPath)
	}
	personalMemory := materializePersonalMemoryContext(request.TaskContext.PersonalMemory)
	projectMemory := materializeProjectMemoryContext(request.TaskContext.ProjectMemory)
	content := fmt.Sprintf("# Frozen Fusion Stage execution context\n\n- Stage: %s (%s)\n- Worktree: %s\n- Artifact manifest: %s\n- Stage Summary: %s%s%s%s\n## Declared outputs\n\n%s\n\n## Exact artifacts.json content\n\n```json\n%s\n```\n", request.Stage.Title, request.Stage.ID, request.WorkDir, filepath.Join(request.AttemptDir, "artifacts.json"), filepath.Join(request.AttemptDir, "result.md"), requirement, personalMemory, projectMemory, strings.Join(declared, "\n"), artifactManifest)
	if err := os.MkdirAll(request.AttemptDir, 0o700); err != nil {
		return "", fmt.Errorf("create Stage Attempt directory: %w", err)
	}
	contextPath := filepath.Join(request.AttemptDir, ".fusion-stage-context.md")
	if err := replacePrivateStageContext(contextPath, []byte(content)); err != nil {
		return "", fmt.Errorf("materialize private Stage execution context: %w", err)
	}
	return contextPath, nil
}

func materializeProjectMemoryContext(snapshot dagrun.ProjectMemorySnapshot) string {
	if snapshot.ProjectID == "" || len(snapshot.Entries) == 0 {
		return ""
	}
	var content strings.Builder
	content.WriteString("\n## Frozen Project Memory (read-only)\n\n")
	content.WriteString("This Project Memory is limited to the frozen user, workspace, and project scope. It is not Personal Memory and grants no write capability.\n")
	fmt.Fprintf(&content, "\n- Project: %s\n", snapshot.ProjectID)
	if snapshot.SnapshotID != "" {
		fmt.Fprintf(&content, "- Snapshot: %s\n", snapshot.SnapshotID)
	}
	if snapshot.SHA256 != "" {
		fmt.Fprintf(&content, "- Digest: %s\n", snapshot.SHA256)
	}
	for _, entry := range snapshot.Entries {
		fmt.Fprintf(&content, "\n- %s\n", strings.TrimSpace(entry.Title))
		if body := strings.TrimSpace(entry.Content); body != "" {
			fmt.Fprintf(&content, "  %s\n", body)
		}
	}
	return content.String()
}

func materializePersonalMemoryContext(snapshot dagrun.PersonalMemorySnapshot) string {
	if !snapshot.WorkflowLearningPaused && (snapshot.Paused || snapshot.Profile == nil && len(snapshot.Entries) == 0) {
		return ""
	}
	var content strings.Builder
	content.WriteString("\n## Frozen Personal Memory (read-only)\n\n")
	content.WriteString("This Personal Memory was frozen at Task Preflight and is read-only private context. It does not grant any Memory write capability, replace frozen Stage requirements, or authorize tools and actions.\n")
	if snapshot.WorkflowLearningPaused {
		content.WriteString("\n- Workflow learning: disabled. Do not create memory-contribution.json.\n")
	}
	writeSnapshotMetadata(&content, snapshot.SnapshotID, snapshot.SHA256, snapshot.RecallEventID)
	writeFrozenAgentProfile(&content, snapshot.Profile)
	writeFrozenMemoryEntries(&content, snapshot.Entries)
	return content.String()
}

func writeSnapshotMetadata(content *strings.Builder, snapshotID, sha, recallID string) {
	if snapshotID != "" {
		fmt.Fprintf(content, "\n- Snapshot: %s\n", snapshotID)
	}
	if sha != "" {
		fmt.Fprintf(content, "- Digest: %s\n", sha)
	}
	if recallID != "" {
		fmt.Fprintf(content, "- Recall event: %s\n", recallID)
	}
}

func writeFrozenAgentProfile(content *strings.Builder, profile *dagrun.PersonalAgentProfileSnapshot) {
	if profile == nil {
		return
	}
	content.WriteString("\n### Frozen Agent Profile\n\n")
	if profile.Name != "" {
		fmt.Fprintf(content, "- Name: %s\n", profile.Name)
	}
	if profile.Role != "" {
		fmt.Fprintf(content, "- Role: %s\n", profile.Role)
	}
	if instructions := strings.TrimSpace(profile.BehaviorInstructions); instructions != "" {
		fmt.Fprintf(content, "\nBehavior instructions:\n\n%s\n", instructions)
	}
	if len(profile.LongTermGoals) == 0 {
		return
	}
	content.WriteString("\nLong-term goals:\n")
	for _, goal := range profile.LongTermGoals {
		if goal = strings.TrimSpace(goal); goal != "" {
			fmt.Fprintf(content, "- %s\n", goal)
		}
	}
}

func writeFrozenMemoryEntries(content *strings.Builder, entries []dagrun.PersonalMemoryEntrySnapshot) {
	if len(entries) == 0 {
		return
	}
	content.WriteString("\n### Frozen Memory Entries\n")
	for _, entry := range entries {
		label := strings.TrimSpace(entry.Category)
		if label == "" {
			label = strings.TrimSpace(entry.Layer)
		}
		fmt.Fprintf(content, "\n- [%s] %s\n", label, strings.TrimSpace(entry.Title))
		if value := strings.TrimSpace(entry.Content); value != "" {
			fmt.Fprintf(content, "  %s\n", value)
		}
		if reason := strings.TrimSpace(entry.Reason); reason != "" {
			fmt.Fprintf(content, "  Recall reason: %s\n", reason)
		}
	}
}

func replacePrivateStageContext(filename string, content []byte) error {
	temporary, err := os.CreateTemp(filepath.Dir(filename), ".fusion-stage-context-*")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	defer func() { _ = os.Remove(temporaryName) }()
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryName, filename)
}

func composerUserText(request dagrun.StageRequest, text string) string {
	if request.SessionMessageID != "" && request.ComposerUserText != "" {
		return request.ComposerUserText
	}
	return text
}
