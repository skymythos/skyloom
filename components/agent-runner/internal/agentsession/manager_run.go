package agentsession

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type nativeRunState struct {
	input                   agentbotv1.RunRequest
	conversation            *conversation
	turn                    *turn
	runtime                 *runtime
	conversationKey         string
	firstNativeSession      bool
	initialExternalSequence uint64
	resetRuntime            *runtime
	secrets                 []string
	subscriptionEnv         []string
	releaseSubscription     func()
	activityLease           *runActivityLease
}

func shouldBypassTurnReplay(input agentbotv1.RunRequest, snapshot turn, status string) bool {
	if input.ThreadPassResume != nil && (status == "ambiguous" || (snapshot.ExternalEvents && status != "completed")) {
		return true
	}
	return input.MemberResume != nil && status != "completed"
}

func (m *Manager) replayExistingTurn(ctx context.Context, input agentbotv1.RunRequest, publish func(agentbotv1.Event) error) (bool, error) {
	m.mu.Lock()
	old, err := m.lookupTurnLocked(ctx, turnKey(input.WorkspaceID, input.ConversationID, input.TurnID, input.MemberID))
	if err != nil {
		m.mu.Unlock()
		return false, &requestError{requestUnavailable, "turn history unavailable"}
	}
	if old == nil {
		m.mu.Unlock()
		return false, nil
	}
	snapshot := *old
	events := append([]agentbotv1.Event(nil), old.Events...)
	status := old.Status
	m.mu.Unlock()
	if status == "running" || status == "permission" {
		return true, &requestError{requestConflict, "turn already active"}
	}
	if shouldBypassTurnReplay(input, snapshot, status) {
		return false, nil
	}
	if snapshot.ExternalEvents {
		if err := m.loadExternalTurnEvents(ctx, &snapshot); err != nil {
			return true, &requestError{requestUnavailable, "turn history unavailable"}
		}
		events = snapshot.Events
	}
	for _, event := range events {
		if err := publish(event); err != nil {
			return true, err
		}
	}
	return true, nil
}

func (m *Manager) applyResumeRunStateLocked(c *conversation, previousTurn *turn, input agentbotv1.RunRequest) ([]agentbotv1.Event, uint64, error) {
	if input.ThreadPassResume != nil {
		return m.applyThreadPassResumeLocked(c, previousTurn, input.ThreadPassResume)
	}
	if input.MemberResume != nil {
		if c.NativeSessionID != "" && c.NativeSessionID != input.MemberResume.NativeSessionID {
			return nil, 0, &requestError{requestConflict, "member native session mismatch"}
		}
		c.NativeSessionID = input.MemberResume.NativeSessionID
	}
	return nil, 0, nil
}

func (m *Manager) applyThreadPassResumeLocked(c *conversation, previousTurn *turn, resume *agentbotv1.ThreadPassResume) ([]agentbotv1.Event, uint64, error) {
	if c.NativeSessionID != "" && c.NativeSessionID != resume.NativeSessionID {
		return nil, 0, &requestError{requestConflict, "thread pass native session mismatch"}
	}
	c.NativeSessionID = resume.NativeSessionID
	if previousTurn != nil && previousTurn.Status == "ambiguous" && !previousTurn.ExternalEvents {
		resumedEvents := trimAmbiguousRecoveryEvents(previousTurn.Events, resume.AfterNativeSequence)
		if err := m.rewriteTurnEventsLocked(previousTurn, resumedEvents); err != nil {
			return nil, 0, &requestError{requestStorage, "session storage unavailable"}
		}
		return resumedEvents, resume.AfterNativeSequence, nil
	}
	return nil, resume.AfterNativeSequence, nil
}

func (m *Manager) prepareNativeRun(ctx context.Context, input agentbotv1.RunRequest, workingDirectory string, requestedBoundary time.Time, generation uint64) (*nativeRunState, error) {
	conversationKey := key(input.WorkspaceID, input.ConversationID, input.MemberID)
	m.mu.Lock()
	defer m.mu.Unlock()
	c, created, resetRuntime, err := m.prepareConversationLocked(ctx, input, workingDirectory, requestedBoundary, generation, conversationKey)
	if err != nil {
		return nil, err
	}
	tk := turnKey(input.WorkspaceID, input.ConversationID, input.TurnID, input.MemberID)
	previousTurn := m.state.Turns[tk]
	resumedEvents, initialExternalSeq, err := m.applyResumeRunStateLocked(c, previousTurn, input)
	if err != nil {
		return nil, err
	}
	firstNativeSession := c.NativeSessionID == ""
	t := &turn{
		MemberID: input.MemberID, WorkspaceID: input.WorkspaceID, ConversationID: input.ConversationID,
		TurnID: input.TurnID, Status: "running", UpdatedUnix: time.Now().UnixNano(),
		ExternalEvents: m.cfg.NativeEventHistory != nil && conversationJournalEnabled(ctx) && input.MemberID == "",
		Events:         resumedEvents,
	}
	m.state.Turns[tk] = t
	if err := m.persistLocked(ctx); err != nil {
		if previousTurn != nil {
			m.state.Turns[tk] = previousTurn
		} else {
			delete(m.state.Turns, tk)
		}
		if created {
			delete(m.state.Conversations, conversationKey)
		}
		return nil, &requestError{requestStorage, "session storage unavailable"}
	}
	rt := m.live[conversationKey]
	if rt != nil {
		rt.busy = true
	}
	return &nativeRunState{input: input, conversation: c, turn: t, runtime: rt, conversationKey: conversationKey,
		firstNativeSession: firstNativeSession, initialExternalSequence: initialExternalSeq, resetRuntime: resetRuntime, secrets: requestSecrets(input)}, nil
}

func (m *Manager) prepareConversationLocked(ctx context.Context, input agentbotv1.RunRequest, workingDirectory string, requestedBoundary time.Time, generation uint64, conversationKey string) (*conversation, bool, *runtime, error) {
	c, err := m.lookupConversationLocked(ctx, conversationKey)
	if err != nil {
		return nil, false, nil, &requestError{requestUnavailable, "conversation history unavailable"}
	}
	if c != nil && c.RuntimeID != input.RuntimeID {
		return nil, false, nil, &requestError{requestConflict, "conversation runtime conflict"}
	}
	created := c == nil
	if created {
		c, err = m.createRunConversationLocked(input, workingDirectory, generation, conversationKey)
		if err != nil {
			return nil, false, nil, err
		}
	}
	resetRuntime, err := m.updateRunConversationLocked(c, input, workingDirectory, requestedBoundary, conversationKey, created)
	if err != nil {
		return nil, created, nil, err
	}
	if err = m.validateConversationRoot(c); err != nil {
		return nil, created, nil, &requestError{requestConflict, "unsafe session root"}
	}
	c.Generation = generation
	return c, created, resetRuntime, nil
}

func (m *Manager) createRunConversationLocked(input agentbotv1.RunRequest, workingDirectory string, generation uint64, conversationKey string) (*conversation, error) {
	relative := filepath.Join("sessions", input.WorkspaceID, input.ConversationID)
	root, err := os.OpenRoot(m.cfg.Root)
	if err != nil {
		return nil, &requestError{requestUnavailable, "prepare session"}
	}
	defer func() { _ = root.Close() }()
	for _, dir := range []struct {
		path string
		mode os.FileMode
	}{{relative, 0750}, {memberHome(relative, input.MemberID), 0700}, {filepath.Join(relative, "inputs"), 0750},
		{filepath.Join(relative, "repositories"), 0750}, {filepath.Join(relative, "artifacts"), 0750}} {
		if err = root.MkdirAll(dir.path, dir.mode); err != nil {
			return nil, &requestError{requestUnavailable, "prepare session"}
		}
	}
	for _, check := range []string{"sessions", filepath.Join("sessions", input.WorkspaceID), relative, filepath.Join(relative, ".agent-home"),
		filepath.Join(relative, "inputs"), filepath.Join(relative, "repositories"), filepath.Join(relative, "artifacts")} {
		info, inspectErr := root.Lstat(check)
		if inspectErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return nil, &requestError{requestConflict, "unsafe session root"}
		}
	}
	c := &conversation{MemberID: input.MemberID, WorkspaceID: input.WorkspaceID, ConversationID: input.ConversationID,
		RuntimeID: input.RuntimeID, Home: filepath.Join(m.cfg.Root, memberHome(relative, input.MemberID)),
		WorkingDirectory: workingDirectory, Generation: generation, ContextBoundary: input.ContextBoundary}
	m.state.Conversations[conversationKey] = c
	return c, nil
}

func (m *Manager) updateRunConversationLocked(c *conversation, input agentbotv1.RunRequest, workingDirectory string, requestedBoundary time.Time, conversationKey string, created bool) (*runtime, error) {
	if c.WorkingDirectory == "" {
		// 旧元数据没有 Project 绑定，升级后仍使用原独立目录。
		c.WorkingDirectory = filepath.Join(m.cfg.Root, "sessions", input.WorkspaceID, input.ConversationID)
	}
	if c.WorkingDirectory != workingDirectory {
		return nil, &requestError{requestConflict, "conversation workspace conflict"}
	}
	if created {
		return nil, nil
	}
	resetRuntime, err := m.advanceRunBoundaryLocked(c, input.ContextBoundary, requestedBoundary, conversationKey)
	if err != nil {
		return nil, err
	}
	return m.resetFailedProtocolMismatchLocked(c, input.Model.Protocol, conversationKey, resetRuntime), nil
}

func (m *Manager) resetFailedProtocolMismatchLocked(c *conversation, protocol, conversationKey string, resetRuntime *runtime) *runtime {
	if c.ModelProtocol == "" || c.ModelProtocol == protocol || !m.onlyFailedConversationTurnsLocked(c) {
		return resetRuntime
	}
	c.NativeSessionID, c.ModelID, c.ModelFingerprint, c.ModelProtocol = "", "", "", ""
	if resetRuntime == nil {
		resetRuntime = m.live[conversationKey]
		delete(m.live, conversationKey)
	}
	return resetRuntime
}

func (m *Manager) onlyFailedConversationTurnsLocked(c *conversation) bool {
	sawFailed := false
	for _, t := range m.state.Turns {
		if t.WorkspaceID != c.WorkspaceID || t.ConversationID != c.ConversationID || t.MemberID != c.MemberID {
			continue
		}
		if t.Status != "failed" && t.Status != "canceled" {
			return false
		}
		sawFailed = true
	}
	return sawFailed
}

func (m *Manager) advanceRunBoundaryLocked(c *conversation, boundary string, requestedBoundary time.Time, conversationKey string) (*runtime, error) {
	if c.ContextBoundary != "" && boundary == "" {
		return nil, &requestError{requestConflict, "context boundary rollback"}
	}
	if boundary == c.ContextBoundary {
		return nil, nil
	}
	var stored time.Time
	var err error
	if c.ContextBoundary != "" {
		stored, err = time.Parse(time.RFC3339Nano, c.ContextBoundary)
	}
	if err != nil || !requestedBoundary.After(stored) {
		return nil, &requestError{requestConflict, "context boundary rollback"}
	}
	c.ContextBoundary = boundary
	c.NativeSessionID, c.ModelID, c.ModelFingerprint, c.ModelProtocol = "", "", "", ""
	resetRuntime := m.live[conversationKey]
	delete(m.live, conversationKey)
	return resetRuntime, nil
}

func (m *Manager) stopResetRuntime(rt *runtime) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	killProcessGroup(rt.command)
	rt.mu.Unlock()
}

func (m *Manager) nativeTurnEmitter(state *nativeRunState, publish func(agentbotv1.Event) error, deliveryErr *error) func(agentbotv1.Event) error {
	// 按 Turn 保序发送，慢消费者不能占用 Manager 的全局状态锁。
	var emitMu sync.Mutex
	externalSequence := state.initialExternalSequence
	return func(event agentbotv1.Event) error {
		emitMu.Lock()
		defer emitMu.Unlock()
		event = sanitizeEvent(event, state.secrets)
		if state.turn.ExternalEvents {
			event.Sequence = externalSequence + 1
			if err := publish(event); err != nil {
				*deliveryErr = err
				return err
			}
			externalSequence++
			return nil
		}
		m.mu.Lock()
		terminal := event.Kind == "completed" || event.Kind == "failed"
		if len(state.turn.Events) >= maxEventsPerTurn || (!terminal && len(state.turn.Events) >= maxEventsPerTurn-1) {
			m.mu.Unlock()
			return errors.New("turn event limit exceeded")
		}
		event.Sequence = uint64(len(state.turn.Events) + 1)
		m.mu.Unlock()
		if err := m.appendTurnEvent(state.turn, event); err != nil {
			return err
		}
		m.mu.Lock()
		state.turn.Events = append(state.turn.Events, event)
		m.mu.Unlock()
		if err := publish(event); err != nil {
			*deliveryErr = err
			return err
		}
		return nil
	}
}

func (m *Manager) executeNativeRun(ctx context.Context, state *nativeRunState, admit func() (agentbotv1.RunRequest, error), emit func(agentbotv1.Event) error) error {
	defer func() {
		if state.releaseSubscription != nil {
			state.releaseSubscription()
		}
	}()
	ready, err := m.acquireNativeRuntime(ctx, state, admit, emit)
	if err != nil || !ready {
		return err
	}
	defer func() {
		m.mu.Lock()
		if state.runtime != nil {
			state.runtime.busy = false
		}
		m.mu.Unlock()
	}()
	if !m.restartStaleRuntime(ctx, state, emit) {
		return nil
	}
	// CLI 租约仅属于本轮。原生 ACP 进程会被复用，因此本轮结束必须销毁其环境。
	if len(state.input.LarkCLI) > 0 || state.releaseSubscription != nil {
		defer m.retireTurnRuntime(state)
	}
	m.runNativePrompt(ctx, state, emit)
	return nil
}

func (m *Manager) acquireNativeRuntime(ctx context.Context, state *nativeRunState, admit func() (agentbotv1.RunRequest, error), emit func(agentbotv1.Event) error) (bool, error) {
	if state.runtime != nil {
		if err := m.refreshAdmittedRequest(ctx, state, admit, false); err != nil {
			return false, err
		}
		return true, nil
	}
	if err := m.ensureLiveCapacity(ctx, state.conversationKey, state.input.TurnID); err != nil {
		m.markCapacityWaitFailure(ctx, state.turn)
		return false, err
	}
	if err := m.refreshAdmittedRequest(ctx, state, admit, true); err != nil {
		return false, err
	}
	rt, err := m.start(ctx, state.conversation, state.input, state.subscriptionEnv)
	if err != nil {
		m.mu.Lock()
		m.starting--
		m.mu.Unlock()
		m.finish(ctx, state.turn, "failed", emit, startupFailureEvent("session_start", err, state.input))
		return false, nil
	}
	m.mu.Lock()
	m.starting--
	rt.busy = true
	m.live[state.conversationKey] = rt
	delete(m.startingRuntimes, rt)
	m.mu.Unlock()
	state.runtime = rt
	return true, nil
}

func (m *Manager) refreshAdmittedRequest(ctx context.Context, state *nativeRunState, admit func() (agentbotv1.RunRequest, error), reserved bool) error {
	if admit != nil {
		fresh, err := admit()
		if err == nil && (state.input.Model.SubscriptionRevision != "" || fresh.Model.SubscriptionRevision != "") &&
			(!fresh.Model.Equal(state.input.Model) || fresh.RuntimeID != state.input.RuntimeID || fresh.WorkspaceID != state.input.WorkspaceID ||
				fresh.ConversationID != state.input.ConversationID || fresh.TurnID != state.input.TurnID) {
			err = &requestError{requestConflict, "subscription selection changed before admission"}
		}
		if err != nil {
			m.abortNativeAdmission(ctx, state.turn, state.runtime, reserved)
			return err
		}
		state.input = fresh
		state.secrets = requestSecrets(fresh)
	}
	if state.input.Model.SubscriptionRevision == "" {
		return nil
	}
	if err := m.validateSubscriptionInput(state.input); err != nil {
		m.abortNativeAdmission(ctx, state.turn, state.runtime, reserved)
		return err
	}
	if state.input.Model.ProviderID == agentbotv1.OpenAISubscriptionProvider {
		baseURL, apiKey, release, err := m.cfg.SubscriptionModelRoute(ctx, state.input)
		if err != nil {
			m.abortNativeAdmission(ctx, state.turn, state.runtime, reserved)
			return &requestError{requestConflict, "Sandbox subscription is unavailable"}
		}
		state.input.Model.BaseURL = baseURL
		state.input.Model.APIKey = apiKey
		state.secrets = requestSecrets(state.input)
		state.releaseSubscription = release
		return nil
	}
	env, release, err := m.cfg.SubscriptionEnvironment(ctx, state.input)
	if err != nil {
		m.abortNativeAdmission(ctx, state.turn, state.runtime, reserved)
		return &requestError{requestConflict, "Sandbox subscription is unavailable"}
	}
	state.subscriptionEnv, state.releaseSubscription = env, release
	return nil
}

func (m *Manager) markCapacityWaitFailure(ctx context.Context, t *turn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t.Status = "failed"
	if ctx.Err() != nil {
		t.Status = "canceled"
	}
	t.UpdatedUnix = time.Now().UnixNano()
	_ = m.persistLocked(context.WithoutCancel(ctx))
}

func (m *Manager) restartStaleRuntime(ctx context.Context, state *nativeRunState, emit func(agentbotv1.Event) error) bool {
	rt := state.runtime
	exited := false
	select {
	case <-rt.exited:
		exited = true
	default:
	}
	if !exited && rt.connectionFingerprint == runConnectionFingerprint(m.native, state.input) {
		return true
	}
	rt.mu.Lock()
	killProcessGroup(rt.command)
	rt.mu.Unlock()
	m.mu.Lock()
	delete(m.live, state.conversationKey)
	m.starting++
	m.mu.Unlock()
	restarted, err := m.start(ctx, state.conversation, state.input, state.subscriptionEnv)
	if err != nil {
		m.mu.Lock()
		m.starting--
		m.mu.Unlock()
		m.finish(ctx, state.turn, "failed", emit, startupFailureEvent("session_reload", err, state.input))
		return false
	}
	m.mu.Lock()
	m.starting--
	restarted.busy = true
	m.live[state.conversationKey] = restarted
	delete(m.startingRuntimes, restarted)
	m.mu.Unlock()
	state.runtime = restarted
	return true
}

// retireTurnRuntime 在 Turn 结束后撤掉带租约的进程；下轮可用原生 LoadSession 恢复对话。
func (m *Manager) retireTurnRuntime(state *nativeRunState) {
	rt := state.runtime
	rt.mu.Lock()
	killProcessGroup(rt.command)
	rt.mu.Unlock()
	if state.releaseSubscription != nil {
		// Release the native profile only after the client has exited.
		<-rt.exited
	}
	m.mu.Lock()
	if m.live[state.conversationKey] == rt {
		delete(m.live, state.conversationKey)
	}
	m.mu.Unlock()
}

func (m *Manager) runNativePrompt(ctx context.Context, state *nativeRunState, emit func(agentbotv1.Event) error) {
	rt := state.runtime
	rt.mu.Lock()
	defer rt.mu.Unlock()
	at := &activeTurn{ctx: ctx, id: state.input.TurnID, conversationID: state.input.ConversationID, actionMode: state.input.ActionMode, workMode: state.input.WorkMode, projectCoordinator: state.input.ProjectCoordinator,
		workDir: state.conversation.WorkingDirectory, userPrompt: state.input.Prompt, model: state.input.Model, smartApprovalModel: state.input.SmartApprovalModel,
		emit: emit, permissions: map[string]*permissionWait{}, approvedGrants: newApprovedGrantStates(state.input.ApprovedToolGrants), activityLease: state.activityLease,
		secrets: state.secrets, mcpServers: trustedMCPServers(state.input.MCPServers), readOnlyMCP: readOnlyMCPTools(state.input.MCPServers), mcpToolPolicies: mcpToolPolicies(state.input.MCPServers)}
	emit = at.emitEvent
	rt.activeMu.Lock()
	rt.current = at
	rt.activeMu.Unlock()
	defer func() {
		rt.activeMu.Lock()
		rt.current = nil
		rt.activeMu.Unlock()
		m.mu.Lock()
		rt.lastUsed = time.Now()
		m.mu.Unlock()
	}()
	if !m.configureNativeTurn(ctx, state, at, emit) {
		return
	}
	m.completeNativePrompt(ctx, state, at, emit)
}

func (m *Manager) configureNativeTurn(ctx context.Context, state *nativeRunState, at *activeTurn, emit func(agentbotv1.Event) error) bool {
	rt, input := state.runtime, state.input
	if err := m.selectModel(ctx, rt, state.conversation, input); err != nil {
		m.finish(ctx, state.turn, "failed", emit, agentbotv1.Event{Kind: "failed", ErrorCode: "model_switch_unsupported", Text: "The ACP runtime did not accept the selected model"})
		return false
	}
	if err := m.selectActionMode(ctx, rt, input.ActionMode); err != nil {
		m.finish(ctx, state.turn, "failed", emit, agentbotv1.Event{Kind: "failed", ErrorCode: "action_mode_unsupported", Text: "The ACP runtime did not accept the requested approval mode"})
		return false
	}
	if err := m.selectWorkMode(ctx, rt, input.WorkMode); err != nil {
		m.finish(ctx, state.turn, "failed", emit, agentbotv1.Event{Kind: "failed", ErrorCode: "work_mode_unsupported", Text: "The ACP runtime did not accept the requested work mode"})
		return false
	}
	if err := m.selectThinking(ctx, rt, input.Thinking); err != nil {
		m.finish(ctx, state.turn, "failed", emit, agentbotv1.Event{Kind: "failed", ErrorCode: "thinking_unsupported", Text: "The ACP runtime did not accept the selected thinking depth"})
		return false
	}
	if err := emit(agentbotv1.Event{Kind: "session", NativeSessionID: rt.sessionID, Status: "running"}); err != nil {
		return false
	}
	at.mu.Lock()
	at.sessionEmitted = true
	at.mu.Unlock()
	return emit(agentbotv1.Event{Kind: "configuration", Configuration: workModeConfiguration(rt)}) == nil
}

func (m *Manager) completeNativePrompt(ctx context.Context, state *nativeRunState, at *activeTurn, emit func(agentbotv1.Event) error) {
	rt := state.runtime
	prompt := state.input.Prompt
	if state.firstNativeSession && state.input.InitialContext != "" {
		prompt = state.input.InitialContext + "\n\n" + prompt
	}
	if state.input.Context != "" {
		prompt = state.input.Context + "\n\n" + prompt
	}
	if state.input.Model.SubscriptionRevision != "" {
		prompt = subscriptionWorkspacePrompt(state.conversation.WorkingDirectory, prompt)
	}
	if threadPassesEnabled(state.input) {
		m.completeThreadPrompt(ctx, state, at, prompt, emit)
		return
	}
	result, err := rt.session.Prompt(ctx, prompt)
	if err != nil {
		m.failNativePrompt(ctx, state, err, emit)
		return
	}
	if result.Failure != nil {
		m.finish(ctx, state.turn, "failed", emit, *result.Failure)
		return
	}
	if !result.Completed {
		code := "stop_reason"
		if result.Cancelled {
			code = "cancelled"
		}
		m.finish(ctx, state.turn, "failed", emit, agentbotv1.Event{Kind: "failed", ErrorCode: code, Status: string(result.Status), Text: "The native ACP turn stopped before completing"})
		return
	}
	completed := agentbotv1.Event{Kind: "completed", Status: string(result.Status)}
	if result.HasUsage {
		completed.InputTokens = result.InputTokens
		completed.OutputTokens = result.OutputTokens
	}
	m.finish(ctx, state.turn, "completed", emit, completed)
}

func subscriptionWorkspacePrompt(workingDirectory, prompt string) string {
	return "本轮会话工作目录为 " + workingDirectory + "。请在该目录下访问 inputs/、repositories/ 和 artifacts/，并对这些文件使用绝对路径；禁止在会话根目录直接新建裸文件或裸目录，所有新生成的交付文件必须写入 artifacts/ 下（用户指定 outputs/xxx 等相对子路径时写入 artifacts/outputs/xxx）。\n\n" + prompt
}

func (m *Manager) failNativePrompt(ctx context.Context, state *nativeRunState, cause error, emit func(agentbotv1.Event) error) {
	rt := state.runtime
	killTimer := time.AfterFunc(100*time.Millisecond, func() { killProcessGroup(rt.command) })
	cancelCtx, cancelTurn := context.WithTimeout(context.WithoutCancel(ctx), 75*time.Millisecond)
	_ = rt.session.Cancel(cancelCtx)
	cancelTurn()
	code, text := classifyPromptFailure(ctx, cause)
	<-rt.exited
	killTimer.Stop()
	m.mu.Lock()
	delete(m.live, state.conversationKey)
	m.mu.Unlock()
	m.finish(ctx, state.turn, "failed", emit, agentbotv1.Event{Kind: "failed", ErrorCode: code, Text: text})
}

func classifyPromptFailure(ctx context.Context, err error) (code, text string) {
	if ctx.Err() != nil {
		return "cancelled", "The native ACP turn was cancelled"
	}
	if err == nil {
		return "runtime_failed", "The native ACP turn did not complete"
	}
	detail := err.Error()
	switch {
	case strings.Contains(detail, "PI_PERMISSION_DENIED"):
		return "permission_denied", "Tool permission request was denied"
	case strings.Contains(detail, "PI_PROVIDER_FAILURE"):
		return "provider_error", "Model provider request failed"
	case strings.Contains(detail, "PI_EVENT_DELIVERY_FAILED"):
		return "runtime_failed", "Agent runtime event delivery failed"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "runtime_failed", "Agent runtime process exited before completing"
	default:
		return "runtime_failed", "The native ACP turn did not complete"
	}
}
