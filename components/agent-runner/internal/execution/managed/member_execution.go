package managed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

// MemberExecutionEngine reuses the AgentBot session owner. Its ledger contains
// only routing identifiers and sanitized output; secrets live for one invocation.
// Legacy Supervisor executions remain readable across upgrades.
type MemberExecutionEngine struct {
	conversations *conversations.Store
	legacy        *supervisorManagedEngine
	sessions      NativeSession
	generation    uint64
	progress      memberProgressSink
	mu            sync.Mutex
	active        map[string]context.CancelFunc
	waitingInput  map[string]bool
	closing       bool
	wg            sync.WaitGroup
	closed        chan struct{}
}

type memberProgressSink interface {
	AppendMemberMCPProgress(context.Context, string, string, string, string, agentbotv1.Event, []agentbotv1.MCPToolIdentity) error
}

// NewMemberExecutionEngine 绑定原生会话能力与既有执行账本的读取入口。
func NewMemberExecutionEngine(legacy *supervisorManagedEngine, sessions NativeSession, generation uint64) *MemberExecutionEngine {
	return &MemberExecutionEngine{
		legacy:       legacy,
		sessions:     sessions,
		generation:   generation,
		active:       map[string]context.CancelFunc{},
		waitingInput: map[string]bool{},
	}
}

// Close 先封住准入，再取消并等待执行清理；并发关闭等待同一次回收。
func (e *MemberExecutionEngine) Close() {
	e.mu.Lock()
	if e.closed != nil {
		done := e.closed
		e.mu.Unlock()
		<-done
		return
	}
	e.closed = make(chan struct{})
	e.closing = true
	for _, cancel := range e.active {
		cancel()
	}
	e.mu.Unlock()
	e.wg.Wait()
	e.legacy.Close()
	close(e.closed)
}
func (e *MemberExecutionEngine) Active() bool {
	e.mu.Lock()
	activeCount := 0
	for id := range e.active {
		if !e.waitingInput[id] {
			activeCount++
		}
	}
	e.mu.Unlock()
	return activeCount > 0 || e.legacy.Active()
}

func (e *MemberExecutionEngine) Start(ctx context.Context, request managedrole.StartRequest, workspace string) (managedrole.Execution, error) {
	e.mu.Lock()
	if e.closed != nil {
		e.mu.Unlock()
		return managedrole.Execution{}, errors.New("member execution engine is closing")
	}
	if request.RuntimeID == "" {
		// 关闭须等旧执行完成启动登记；启动过程不占全局锁。
		e.wg.Add(1)
		e.mu.Unlock()
		defer e.wg.Done()
		return e.legacy.Start(ctx, request, workspace)
	}
	defer e.mu.Unlock()
	if err := validateManagedMemberStart(request); err != nil {
		return managedrole.Execution{}, err
	}
	id := managedExecutionID(request.InvocationID)
	reqDigest := memberRequestDigest(request)
	if record, resumePending, cancelRequested, err := e.readLedger(ctx, request.WorkspaceID, request.ConversationID, id); err == nil {
		return e.resumeOrInspectExisting(ctx, record, resumePending, cancelRequested, reqDigest, request, workspace, id)
	} else if !errors.Is(err, os.ErrNotExist) {
		return managedrole.Execution{}, err
	}
	record := newMemberLedgerRecord(request, id, reqDigest)
	if err := e.saveLedger(ctx, record); err != nil {
		return managedrole.Execution{}, err
	}
	e.launchMemberGoroutine(ctx, request, workspace, id, nil)
	return record.Result, nil
}

func validateManagedMemberStart(request managedrole.StartRequest) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if len(request.Capabilities.LocalMCP) != 0 {
		return errors.New("member requires supported remote capabilities")
	}
	return nil
}

func matchesMemberStartScope(record memberExecutionRecord, request managedrole.StartRequest, reqDigest string) bool {
	if record.WorkspaceID != request.WorkspaceID || record.ConversationID != request.ConversationID || record.SessionID != request.SessionID {
		return false
	}
	return record.RequestDigest == "" || record.RequestDigest == reqDigest
}

func (e *MemberExecutionEngine) resumeOrInspectExisting(ctx context.Context, record memberExecutionRecord, resumePending, cancelRequested bool, reqDigest string, request managedrole.StartRequest, workspace, id string) (managedrole.Execution, error) {
	if !matchesMemberStartScope(record, request, reqDigest) {
		return managedrole.Execution{}, errors.New("member execution conflict")
	}
	if e.active[id] != nil || cancelRequested || !resumePending || e.conversations == nil {
		return e.current(record)
	}
	resumed, ok, err := e.conversations.ConsumeMemberInvocationResume(ctx, request.WorkspaceID, request.ConversationID, request.InvocationID, reqDigest)
	if err != nil {
		return managedrole.Execution{}, err
	}
	if ok {
		delete(e.waitingInput, id)
		e.launchMemberGoroutine(ctx, request, workspace, id, &agentbotv1.MemberResume{NativeSessionID: resumed.NativeSessionID})
		return managedrole.Execution{ExecutionID: id, State: managedrole.StateWorking}, nil
	}
	return e.current(record)
}

func (e *MemberExecutionEngine) launchMemberGoroutine(ctx context.Context, request managedrole.StartRequest, workspace, id string, resume *agentbotv1.MemberResume) {
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	e.active[id] = cancel
	e.wg.Go(func() {
		defer cancel()
		result, nativeSessionID := e.runWithResume(runCtx, request, workspace, id, resume)
		e.finishMemberGoroutine(context.WithoutCancel(runCtx), request, id, result, nativeSessionID)
	})
}

func (e *MemberExecutionEngine) finishMemberGoroutine(ctx context.Context, request managedrole.StartRequest, id string, result managedrole.Execution, nativeSessionID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	closing := e.closing
	delete(e.active, id)
	delete(e.waitingInput, id)
	if e.interruptClosingMember(ctx, closing, request, id, result, nativeSessionID) {
		return
	}
	record, _, _, err := e.readLedger(ctx, request.WorkspaceID, request.ConversationID, id)
	if err != nil {
		return
	}
	if nativeSessionID != "" {
		record.NativeSessionID = nativeSessionID
	}
	record.ResumePending = false
	record.Result = result
	_ = e.saveLedger(ctx, record)
}

func (e *MemberExecutionEngine) interruptClosingMember(ctx context.Context, closing bool, request managedrole.StartRequest, id string, result managedrole.Execution, nativeSessionID string) bool {
	if !closing || result.State == managedrole.StateCompleted || !e.usesSQLiteLedger(ctx, request.WorkspaceID, request.ConversationID) {
		return false
	}
	inv, found, _ := e.conversations.MemberInvocationByExecution(ctx, request.WorkspaceID, request.ConversationID, id)
	if !found || inv.CancelRequested || (inv.NativeSessionID == "" && nativeSessionID == "") {
		return false
	}
	// 停机时若有原生会话检查点，标记 resume_pending 等新进程续接，不覆写成取消终态。
	if nativeSessionID != "" && inv.NativeSessionID == "" {
		inv.NativeSessionID = nativeSessionID
		_ = e.conversations.SaveMemberInvocation(ctx, inv)
	}
	_ = e.conversations.MarkMemberInvocationInterrupted(ctx, id)
	return true
}

func (e *MemberExecutionEngine) Get(ctx context.Context, request managedrole.GetRequest) (managedrole.Execution, error) {
	e.mu.Lock()
	record, resumePending, cancelRequested, err := e.readLedger(ctx, request.WorkspaceID, request.ConversationID, request.ExecutionID)
	if errors.Is(err, os.ErrNotExist) {
		e.mu.Unlock()
		return e.legacy.Get(ctx, request)
	}
	defer e.mu.Unlock()
	if err != nil {
		return managedrole.Execution{}, err
	}
	if record.WorkspaceID != request.WorkspaceID || record.ConversationID != request.ConversationID {
		return managedrole.Execution{}, errors.New("member execution scope mismatch")
	}
	record.ResumePending = resumePending
	record.CancelRequested = cancelRequested
	return e.current(record)
}
func (e *MemberExecutionEngine) run(ctx context.Context, request managedrole.StartRequest, workspace, id string) managedrole.Execution {
	result, _ := e.runWithResume(ctx, request, workspace, id, nil)
	return result
}

func (e *MemberExecutionEngine) runWithResume(ctx context.Context, request managedrole.StartRequest, workspace, id string, resume *agentbotv1.MemberResume) (managedrole.Execution, string) {
	failed := managedrole.Execution{ExecutionID: id, State: managedrole.StateFailed, ErrorCode: "member_execution_failed"}
	if err := e.prepareWorkspace(request, workspace); err != nil {
		failed.ErrorCode = "member_workspace_invalid"
		return failed, ""
	}
	home := filepath.Join(workspace, ".agent-home", "members-memory", request.SessionID)
	root := filepath.Join(workspace, ".fusion", "member-capabilities-memory", request.SessionID)
	if err := e.legacy.materializeMemberSkills(ctx, root, home, request); err != nil {
		slog.Warn("member capability materialization failed", "workspace", request.WorkspaceID, "conversation", request.ConversationID, "turn", request.TurnID, "member", request.SessionID, "error", err)
		failed.ErrorCode = "member_capability_failed"
		return failed, ""
	}
	projectContext, err := e.memberProjectContext(ctx, request)
	if err != nil {
		failed.ErrorCode = "member_project_context_unavailable"
		return failed, ""
	}
	proxyCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	addresses, wait, err := e.legacy.startMCPProxies(proxyCtx, request)
	defer func() { cancel(); wait() }()
	if err != nil {
		slog.Warn("member capability proxies failed to start", "workspace", request.WorkspaceID, "conversation", request.ConversationID, "turn", request.TurnID, "member", request.SessionID, "error", err)
		failed.ErrorCode = "member_capability_failed"
		return failed, ""
	}
	input, err := e.buildMemberRunRequest(request, home, id, projectContext, addresses, resume)
	if err != nil {
		failed.ErrorCode = "member_capability_failed"
		return failed, ""
	}
	reqCtx, stop := context.WithCancel(ctx)
	defer stop()
	mcpIdentities := memberMCPIdentities(request)
	writer := e.newMemberEventSink(context.WithoutCancel(ctx), request, id, failed, stop, mcpIdentities)
	runErr := e.sessions.Run(reqCtx, e.legacy.ownerID, e.generation, input, writer.consume)
	if progressErr := writer.flushProgress(); progressErr != nil {
		slog.Warn("协作成员运行进度持久化失败，业务执行继续", "workspace", request.WorkspaceID, "conversation", request.ConversationID, "turn", request.TurnID, "member", request.SessionID, "pendingEvents", len(writer.pendingProgress), "error", progressErr)
	}
	if runErr != nil {
		return memberResultForContext(ctx, failed), writer.nativeSessionID
	}
	writer.result = memberResultForContext(ctx, writer.result)
	return writer.result, writer.nativeSessionID
}

func (e *MemberExecutionEngine) buildMemberRunRequest(request managedrole.StartRequest, home, id, projectContext string, addresses map[string]string, resume *agentbotv1.MemberResume) (agentbotv1.RunRequest, error) {
	servers := make([]agentbotv1.MCPServer, 0, len(request.Capabilities.RemoteMCP)+2)
	if request.Coordinator != nil {
		servers = append(servers, request.Coordinator.Server)
	}
	if request.MemberTools != nil {
		servers = append(servers, request.MemberTools.Server)
	}
	for _, server := range request.Capabilities.RemoteMCP {
		servers = append(servers, agentbotv1.MCPServer{Name: server.ServerName, CapabilityID: server.ID, CapabilityName: server.ServerName, ReleaseVersion: server.Version, URL: addresses[server.ID]})
	}
	stdio, err := managedStdioServers(request)
	if err != nil {
		return agentbotv1.RunRequest{}, err
	}
	servers = append(servers, stdio...)
	input := agentbotv1.RunRequest{
		RuntimeGeneration: e.generation,
		WorkspaceID:       request.WorkspaceID,
		ConversationID:    request.ConversationID,
		MemberID:          request.SessionID,
		TurnID:            id,
		RuntimeID:         request.RuntimeID,
		ActionMode:        request.ActionMode,
		TimeoutSeconds:    0,
		Prompt:            request.Instruction,
		Context:           request.RolePrompt + memberInstructionContext(request.InstructionContext) + projectContext,
		InitialContext:    request.MemoryText(),
		MCPServers:        servers,
		GitCredentials:    append([]agentbotv1.GitCredential(nil), request.GitCredentials...),
		LarkCLI:           append([]agentbotv1.LarkCLIConnection(nil), request.LarkCLI...),
		Model: agentbotv1.Model{
			Protocol:     request.Model.Protocol,
			BaseURL:      request.Model.BaseURL,
			APIKey:       request.Model.APIKey,
			ModelID:      request.Model.ModelID,
			Capabilities: request.Model.Clone(),
			ProviderID:   request.Model.ProviderID,
			Identity:     fmt.Sprintf("%s/%d/%d/%s/%s/%s", request.Model.GatewayID, request.Model.GatewayRevision, request.Model.CredentialRevision, request.Model.ProviderID, request.Model.Protocol, request.Model.ModelID),
		},
	}
	if request.LocalCLI != nil {
		local := *request.LocalCLI
		input.LocalCLI, input.Model = &local, agentbotv1.Model{}
		// 本机保留自己的登录目录；角色发布 Skill 仍在独立目录，由本轮上下文明确引用。
		if len(request.Capabilities.Skills) > 0 {
			definition, _ := agentruntime.Get(request.RuntimeID)
			skillDir := filepath.Join(definition.NativeHome(home), "skills")
			input.Context += "\n本次角色已授权的 Skill 文件位于：" + skillDir
		}
	}
	applyMemberResumeInput(&input, request.Instruction, resume)
	return input, nil
}

func (e *MemberExecutionEngine) newMemberEventSink(baseCtx context.Context, request managedrole.StartRequest, id string, failed managedrole.Execution, stop context.CancelFunc, mcpIdentities []agentbotv1.MCPToolIdentity) *memberEventSink {
	return &memberEventSink{
		result: failed, cancel: stop,
		stateChanged: func(result managedrole.Execution, nativeSessionID string) error {
			e.mu.Lock()
			defer e.mu.Unlock()
			if result.State == managedrole.StateInputRequired {
				e.waitingInput[id] = true
			} else if e.waitingInput != nil {
				delete(e.waitingInput, id)
			}
			record, _, _, err := e.readLedger(baseCtx, request.WorkspaceID, request.ConversationID, id)
			if err != nil {
				return err
			}
			if nativeSessionID != "" {
				record.NativeSessionID = nativeSessionID
			}
			// completed/failed 仍需等 Run 及代理关闭后才发布终态。
			if result.State != managedrole.StateWorking && result.State != managedrole.StateInputRequired {
				if nativeSessionID != "" {
					return e.saveLedger(baseCtx, record)
				}
				return nil
			}
			record.Result = result
			return e.saveLedger(baseCtx, record)
		},
		progress: func(event agentbotv1.Event) error {
			if e.progress == nil {
				return nil
			}
			progressCtx, cancel := context.WithTimeout(baseCtx, 100*time.Millisecond)
			defer cancel()
			return e.progress.AppendMemberMCPProgress(progressCtx, request.WorkspaceID, request.ConversationID, request.TurnID, request.SessionID, event, mcpIdentities)
		},
	}
}

func (e *MemberExecutionEngine) prepareWorkspace(request managedrole.StartRequest, workspace string) error {
	relative := filepath.Join("sessions", request.WorkspaceID, request.ConversationID)
	if workspace != filepath.Join(e.legacy.workspaceRoot, relative) {
		return errors.New("member workspace mismatch")
	}
	root, err := os.OpenRoot(e.legacy.workspaceRoot)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	suffixes := []string{filepath.Join(".fusion", "member-capabilities-memory", request.SessionID)}
	for _, definition := range agentruntime.All() {
		suffixes = append(suffixes, filepath.Join(".agent-home", "members-memory", request.SessionID, definition.Home, "skills"))
	}
	return ensureSafeMemberDirs(root, relative, suffixes)
}

func ensureSafeMemberDirs(root *os.Root, relative string, suffixes []string) error {
	for _, suffix := range suffixes {
		path := ""
		for component := range strings.SplitSeq(filepath.Join(relative, suffix), string(filepath.Separator)) {
			path = filepath.Join(path, component)
			if err := root.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			info, err := root.Lstat(path)
			if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return errors.New("unsafe member directory")
			}
		}
	}
	return nil
}

func (e *MemberExecutionEngine) Cancel(ctx context.Context, request managedrole.GetRequest) error {
	e.mu.Lock()
	record, _, _, err := e.readLedger(ctx, request.WorkspaceID, request.ConversationID, request.ExecutionID)
	if errors.Is(err, os.ErrNotExist) && e.legacy != nil {
		e.mu.Unlock()
		return e.legacy.Cancel(ctx, request)
	}
	defer e.mu.Unlock()
	if err != nil {
		return err
	}
	if record.WorkspaceID != request.WorkspaceID || record.ConversationID != request.ConversationID {
		return errors.New("member execution scope mismatch")
	}
	cancel := e.active[request.ExecutionID]
	if e.usesSQLiteLedger(ctx, record.WorkspaceID, record.ConversationID) {
		if _, _, cancelErr := e.conversations.CancelMemberInvocation(ctx, request.WorkspaceID, request.ConversationID, request.ExecutionID, cancel == nil); cancelErr != nil {
			return cancelErr
		}
	}
	if cancel != nil {
		cancel()
	}
	return nil
}

// Fingerprint only non-secret execution semantics. Model credentials and
// download leases may rotate during transport retries and are never persisted.
func memberRequestDigest(request managedrole.StartRequest) string {
	raw, _ := json.Marshal(struct{ Agent, Workspace, Conversation, Session, Turn, Release, Digest, Runtime, Instruction, Role, Mode, Model, Protocol, Gateway string }{request.AgentID, request.WorkspaceID, request.ConversationID, request.SessionID, request.TurnID, request.ReleaseID, request.ReleaseDigest, request.RuntimeID, request.Instruction, request.RolePrompt, request.ActionMode, request.Model.ModelID, request.Model.Protocol, request.Model.GatewayID})
	// Preserve the historical digest for an empty context so an in-flight
	// execution created before this field can still be recovered after upgrade.
	if request.InstructionContext != "" {
		raw = append(append(raw, 0), request.InstructionContext...)
	}
	if request.MemoryContext != nil {
		raw = append(append(raw, 0), request.MemoryContext.Identity()...)
	}
	if request.LocalCLI != nil {
		local, _ := json.Marshal(request.LocalCLI)
		raw = append(append(raw, 0), local...)
	}
	if request.Coordinator != nil {
		raw = append(append(raw, 0), request.Coordinator.RootID...)
	}
	if request.MemberTools != nil {
		raw = append(append(raw, 0), ("member:" + request.MemberTools.RootID)...)
	}
	for _, connection := range request.LarkCLI {
		raw = append(append(raw, 0), ("lark-cli:" + connection.ID + ":" + connection.Provider)...)
	}
	if request.ProfileDigest != "" {
		raw = append(append(raw, 0), request.ProfileDigest...)
	}
	if request.CapabilitySnapshotDigest != "" {
		raw = append(append(raw, 0), request.CapabilitySnapshotDigest...)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func memberInstructionContext(value string) string {
	if value == "" {
		return ""
	}
	return "\n\n" + value
}

// NativeSession 是成员执行所消费的原生会话能力；身份、代次与事件合同由会话所有者校验。
type NativeSession interface {
	Run(context.Context, string, uint64, agentbotv1.RunRequest, func(agentbotv1.Event) error) error
}

// ConfigureConversations 绑定真实会话与进度；Runner 不再持有记忆存储或提炼器。
func (e *MemberExecutionEngine) ConfigureConversations(store *conversations.Store) {
	e.conversations = store
	e.progress = store
}
