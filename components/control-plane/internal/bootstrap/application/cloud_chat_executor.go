package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

const (
	cloudChatNodeID       = "chat-turn"
	cloudChatPollInterval = 250 * time.Millisecond
)

func openConversationBlobSink(lookup func(string) (string, bool)) (transcriptstore.BlobSink, error) {
	get := func(name string) string {
		value, _ := lookup(name)
		return strings.TrimSpace(value)
	}
	useMemory, s3Cfg := loadManagedTranscriptS3Config(get)
	if useMemory {
		return transcriptstore.NewMemoryBlobSink(), nil
	}
	if strings.TrimSpace(s3Cfg.Endpoint) == "" || strings.TrimSpace(s3Cfg.Bucket) == "" {
		return nil, nil
	}
	s3Cfg.Prefix = firstNonEmptyValue(get("FUSION_CONVERSATION_S3_PREFIX"), "conversation-blobs")
	return transcriptstore.NewS3BlobSink(s3Cfg)
}

type managedCloudChatExecutor struct {
	runtime         *managedE2BRuntime
	identities      *identity.Service
	environments    *environmentconfig.Service
	runtimeSettings workspaceagent.TurnTimeoutProvider

	mu             sync.Mutex
	warmSandboxIDs map[string]string
}

func newManagedCloudChatExecutor(
	rt *managedE2BRuntime,
	identities *identity.Service,
	environments *environmentconfig.Service,
	runtimeSettings workspaceagent.TurnTimeoutProvider,
) *managedCloudChatExecutor {
	if rt == nil || rt.orch == nil {
		return nil
	}
	return &managedCloudChatExecutor{
		runtime:         rt,
		identities:      identities,
		environments:    environments,
		runtimeSettings: runtimeSettings,
		warmSandboxIDs:  make(map[string]string),
	}
}

func (e *managedCloudChatExecutor) resolveRunTimeout(ctx context.Context) time.Duration {
	if e != nil && e.runtimeSettings != nil {
		if timeout, err := e.runtimeSettings.EffectiveTurnTimeout(ctx); err == nil && timeout > 0 {
			return timeout
		}
	}
	return workspaceagent.DefaultAssistantTurnTimeout
}

func (e *managedCloudChatExecutor) ExecuteCloudTurn(
	ctx context.Context,
	req workspaceagent.CloudTurnRequest,
) (workspaceagent.CloudTurnResult, error) {
	if e == nil || e.runtime == nil || e.runtime.orch == nil {
		return workspaceagent.CloudTurnResult{}, errors.New("managed E2B cloud chat executor is unavailable")
	}
	runTimeout := e.resolveRunTimeout(ctx)
	spec := e.buildRunSpec(ctx, req, runTimeout)
	liveCh, detach := e.runtime.orch.Live().Subscribe(ctx, spec.WorkspaceID, spec.RunID, 0)
	defer detach()

	if _, err := e.runtime.orch.SubmitRun(ctx, spec); err != nil {
		return workspaceagent.CloudTurnResult{}, fmt.Errorf("submit cloud chat turn run: %w", err)
	}
	done := make(chan struct{})
	go safego.Run("application.forward_cloud_chat_events", func() { forwardCloudChatLiveEvents(ctx, liveCh, req.OnEvent, done) })
	defer func() {
		detach()
		<-done
	}()

	rec, err := e.waitCloudTurnTerminal(ctx, spec.WorkspaceID, spec.RunID, runTimeout)
	if err != nil {
		return workspaceagent.CloudTurnResult{}, err
	}
	if rec.SandboxID != "" {
		e.rememberWarmSandbox(req.Conversation.UserID, req.Conversation.WorkspaceID, rec.SandboxID)
	}
	if rec.State != managed.StateCompleted {
		msg := strings.TrimSpace(rec.ErrorMessage)
		if msg == "" {
			msg = "cloud chat turn ended in state " + string(rec.State)
		}
		return workspaceagent.CloudTurnResult{SandboxID: rec.SandboxID}, errors.New(msg)
	}
	reply := extractCloudTurnReply(rec)
	return workspaceagent.CloudTurnResult{ReplyText: reply, SandboxID: rec.SandboxID}, nil
}

func (e *managedCloudChatExecutor) buildRunSpec(ctx context.Context, req workspaceagent.CloudTurnRequest, runTimeout time.Duration) managed.RunSpec {
	runtimeID := strings.TrimSpace(req.Prepared.RuntimeID)
	if runtimeID == "" {
		runtimeID = strings.TrimSpace(req.Conversation.RuntimeID)
	}
	if runtimeID == "" {
		runtimeID = "claude"
	}
	var principal identity.Principal
	if e.identities != nil {
		principal, _ = e.identities.ResolveActivePrincipal(ctx, req.Conversation.UserID)
	}
	selectedEnvID := ""
	if req.Turn.MCPSelection != nil {
		selectedEnvID = strings.TrimSpace(req.Turn.MCPSelection.EnvironmentID)
	}
	plainEnv, vaultSecrets := e.resolveWorkspaceVaultBindings(ctx, principal, req.Conversation.WorkspaceID, selectedEnvID)
	envMap := map[string]string{"FUSION_RUNNER_STATELESS_CLOUD": "true"}
	maps.Copy(envMap, plainEnv)
	runID := "skybot-turn-" + req.Turn.ID
	var materialize *managed.NodeMaterializationSpec
	if specs := integrations.CloudTurnMCPServerSpecs(ctx, e.environments, principal, req.Conversation.WorkspaceID, runID, req.Turn.MCPSelection, workspaceagent.HasIMOriginInstruction(req.Turn.Instructions)); len(specs) > 0 {
		materialize = &managed.NodeMaterializationSpec{MCPServers: specs}
	}
	return managed.RunSpec{
		WorkspaceID: req.Conversation.WorkspaceID, RunID: runID, Domain: managed.DomainTask,
		ActorUserID: strings.TrimSpace(req.Conversation.UserID), ClusterID: e.runtime.cfg.taskClusterID, TemplateKey: e.runtime.cfg.taskTemplateID,
		InitialSandboxID: e.lookupWarmSandbox(req.Conversation.UserID, req.Conversation.WorkspaceID), RetainSandboxOnExit: true,
		WorkspaceScope: &workspacesync.TenantScope{OrgID: "default", WorkspaceID: req.Conversation.WorkspaceID, UserID: req.Conversation.UserID},
		TimeoutSeconds: int(runTimeout / time.Second),
		Nodes: []managed.NodeSpec{{
			ID: cloudChatNodeID, Name: "SkyBot Turn", Prompt: composeCloudTurnPrompt(req), WorkDir: "/workspace",
			RuntimeID: runtimeID, Env: envMap, VaultSecrets: vaultSecrets, Materialize: materialize,
			Model: managed.ModelSpec{
				RuntimeID: runtimeID, ModelID: req.Prepared.Model.ModelID, BaseURL: req.Prepared.Model.BaseURL,
				Protocol: req.Prepared.Model.Protocol, APIKeyEnv: "FUSION_MODEL_API_KEY", APIKey: req.Prepared.Model.APIKey,
				RuntimeCapabilities: req.Prepared.Model.ToRuntime(), Instructions: req.Prepared.Context,
			},
		}},
	}
}

func (e *managedCloudChatExecutor) resolveWorkspaceVaultBindings(ctx context.Context, principal identity.Principal, workspaceID, selectedEnvID string) (map[string]string, []managed.VaultSecretBinding) {
	if e.environments == nil || principal.SubjectID == "" || strings.TrimSpace(selectedEnvID) == "" {
		return nil, nil
	}
	envs, err := e.environments.ListEnvironments(ctx, principal, workspaceID)
	if err != nil {
		return nil, nil
	}
	for _, env := range envs {
		if env.ID == selectedEnvID {
			return e.collectEnvVaultBindings(ctx, principal, env.ID)
		}
	}
	return nil, nil
}

func (e *managedCloudChatExecutor) collectEnvVaultBindings(ctx context.Context, principal identity.Principal, envID string) (map[string]string, []managed.VaultSecretBinding) {
	vars, err := e.environments.ListVariables(ctx, principal, envID)
	if err != nil || len(vars) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(vars))
	for _, v := range vars {
		keys = append(keys, v.Key)
	}
	envPlain, envVault, _, err := e.environments.ResolveEnvironmentValuesWithVault(ctx, principal, envID, keys)
	if err != nil {
		return nil, nil
	}
	bindings := make([]managed.VaultSecretBinding, 0, len(envVault))
	for _, vb := range envVault {
		bindings = append(bindings, managed.VaultSecretBinding{
			EnvName: vb.Key, EntryID: vb.EntryID, OrgID: vb.Scope.OrgID, WorkspaceID: vb.Scope.WorkspaceID,
			OwnerID: vb.Scope.OwnerID, Purpose: vb.Scope.Purpose, AllowedHosts: vb.AllowedHosts,
		})
	}
	return envPlain, bindings
}

func (e *managedCloudChatExecutor) waitCloudTurnTerminal(ctx context.Context, workspaceID, runID string, runTimeout time.Duration) (managed.RunRecord, error) {
	ticker := time.NewTicker(cloudChatPollInterval)
	defer ticker.Stop()
	if runTimeout <= 0 {
		runTimeout = workspaceagent.DefaultAssistantTurnTimeout
	}
	deadline := time.Now().Add(runTimeout)
	for {
		rec, err := e.runtime.orch.GetRun(ctx, workspaceID, runID)
		if err == nil && rec.State.Terminal() {
			return rec, nil
		}
		if time.Now().After(deadline) {
			_, _ = e.runtime.orch.CancelRun(context.WithoutCancel(ctx), workspaceID, runID, "cloud chat turn timeout")
			return managed.RunRecord{}, errors.New("cloud chat turn timed out")
		}
		select {
		case <-ctx.Done():
			_, _ = e.runtime.orch.CancelRun(context.WithoutCancel(ctx), workspaceID, runID, "canceled by user")
			return managed.RunRecord{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (e *managedCloudChatExecutor) lookupWarmSandbox(userID, workspaceID string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.warmSandboxIDs[userID+"\x00"+workspaceID]
}

func (e *managedCloudChatExecutor) rememberWarmSandbox(userID, workspaceID, sandboxID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.warmSandboxIDs[userID+"\x00"+workspaceID] = sandboxID
}

func composeCloudTurnPrompt(req workspaceagent.CloudTurnRequest) string {
	var parts []string
	if ctxText := strings.TrimSpace(req.Prepared.Context); ctxText != "" {
		parts = append(parts, ctxText)
	}
	if hist := strings.TrimSpace(req.Prepared.InitialContext); hist != "" {
		parts = append(parts, hist)
	}
	if memberCtx := strings.TrimSpace(req.MemberContext); memberCtx != "" && !strings.Contains(req.Prepared.Context, memberCtx) && !strings.Contains(req.Prepared.InitialContext, memberCtx) {
		parts = append(parts, memberCtx)
	}
	userPrompt := strings.TrimSpace(req.Prepared.Prompt)
	if userPrompt == "" {
		userPrompt = strings.TrimSpace(req.Message.Text)
	}
	parts = append(parts, userPrompt)
	return strings.Join(parts, "\n\n")
}

func forwardCloudChatLiveEvents(
	ctx context.Context,
	ch <-chan managed.LiveEvent,
	emit func(context.Context, workspaceagent.EventType, json.RawMessage),
	done chan<- struct{},
) {
	defer close(done)
	for ev := range ch {
		if ev.Kind == "run.terminal" || emit == nil || len(ev.Payload) == 0 {
			continue
		}
		data, err := json.Marshal(map[string]any{
			"kind":    ev.Kind,
			"stream":  ev.Stream,
			"payload": string(ev.Payload),
		})
		if err == nil {
			emit(ctx, workspaceagent.EventToolActivity, data)
		}
	}
}

func extractCloudTurnReply(rec managed.RunRecord) string {
	if node, ok := rec.Result.Nodes[cloudChatNodeID]; ok && strings.TrimSpace(node.OutputText) != "" {
		return strings.TrimSpace(node.OutputText)
	}
	for _, node := range rec.Result.Nodes {
		if strings.TrimSpace(node.OutputText) != "" {
			return strings.TrimSpace(node.OutputText)
		}
	}
	return ""
}
