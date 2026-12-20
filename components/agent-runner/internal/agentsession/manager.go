package agentsession

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	secretredact "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/redact"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/smartapproval"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	projectapi "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

const maxEventsPerTurn = 4096
const maxMetadataBytes = 16 << 20
const maxRetainedTurnLogs = 512
const maxStartupDiagnosticBytes = 2048

type startupError struct {
	stage, detail string
}

func (e *startupError) Error() string { return "ACP startup failed during " + e.stage }

type boundedDiagnostic struct {
	mu     sync.Mutex
	buffer bytes.Buffer
	cut    bool
}

func (b *boundedDiagnostic) Write(value []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	written := len(value)
	if remaining := maxStartupDiagnosticBytes - b.buffer.Len(); remaining > 0 {
		if len(value) > remaining {
			b.cut = true
			value = value[:remaining]
		}
		_, _ = b.buffer.Write(value)
	} else if len(value) > 0 {
		b.cut = true
	}
	return written, nil
}

func (b *boundedDiagnostic) snapshot() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String(), b.cut
}

type Config struct {
	NativeFactory port.Factory
	// NativeEventHistory 读取统一会话日志中的原生帧；仅显式标记的 Conversation 执行使用。
	NativeEventHistory func(context.Context, string, string, string) ([]agentbotv1.Event, error)

	// LocalCLIEnvironment 仅由个人机器 Host 装配，逐次验证本机 profile/项目后提供登录环境。
	// 云端不配置此端口；LocalCLI 请求不能绕过平台 Gateway 凭据校验。
	LocalCLIEnvironment func(context.Context, agentbotv1.RunRequest) ([]string, error)
	// SubscriptionEnvironment is set only in the owner's development Sandbox.
	// It verifies the stored Conversation and holds the selected login until
	// the native process exits.
	SubscriptionEnvironment func(context.Context, agentbotv1.RunRequest) ([]string, func(), error)
	// SubscriptionModelRoute issues a per-turn loopback Responses endpoint and
	// ephemeral token for the owner's OpenAI subscription.
	SubscriptionModelRoute  func(context.Context, agentbotv1.RunRequest) (string, string, func(), error)
	SubscriptionWorkingDir  string
	QwenSubscriptionCommand []string
	Questions               QuestionStore
	QuestionTimeout         time.Duration

	NativeCommands        map[string]string
	CodexModelCatalogPath string
	Root, OwnerID         string
	Generation            uint64
	Commands              map[string][]string
	MaxLiveSessions       int
	MaxSidecarSessions    int
	Activity              interface{ Begin() func() }
	// AuthorizeConversation 在运行预留之后、任何文件副作用前核对持久会话归属与删除状态。
	AuthorizeConversation func(ctx context.Context, workspaceID, conversationID string) error
	// ResolveWorkingDirectory returns the already-authorized shared Project
	// directory for a conversation. An empty result preserves the legacy
	// conversation directory. Native session state stays under Root.
	ResolveWorkingDirectory func(ctx context.Context, workspaceID, conversationID string) (string, error)
	ResolveThreadWorkspace  func(ctx context.Context, workspaceID, conversationID string) (string, error)
	// ResolveDiagnosticDirectory 由组合根核对目标归属、代次及执行身份后返回真实目录；失败拒绝诊断。
	ResolveDiagnosticDirectory func(context.Context, sandboxdiagnostic.Target) (string, error)
	// DiagnosticRuntimeID 优先使用当前执行器；未安装或协议不兼容时只选择已配置的兼容执行器。
	DiagnosticRuntimeID string
	// DisableDiagnosticCodeMode 允许宿主显式关闭诊断代码能力，原生只读诊断仍然可用。
	DisableDiagnosticCodeMode bool
}

type Manager struct {
	sidecarCleanupMu       sync.Mutex
	metadataArchive        *sql.DB
	native                 port.Driver
	reviewer               *smartapproval.Reviewer
	cfg                    Config
	mu                     sync.Mutex
	state                  diskState
	live                   map[string]*runtime
	startingRuntimes       map[*runtime]struct{}
	sidecars               map[*exec.Cmd]struct{}
	sidecarAttempts        map[*sidecarAttempt]struct{}
	stoppingSidecars       map[string]int
	locks                  map[string]chan struct{}
	starting               int
	capacityWaiters        []*capacityWaiter
	sidecarStarting        int
	closed                 bool
	conversationRuns       map[string]int
	conversationAttempts   map[*conversationRun]struct{}
	quiescingConversations map[string]bool
}

type diskState struct {
	Conversations map[string]*conversation `json:"conversations"`
	Turns         map[string]*turn         `json:"turns"`
}
type conversation struct {
	MemberID                                                                                                   string
	WorkspaceID, ConversationID, RuntimeID, NativeSessionID, Home, WorkingDirectory, ModelID, ModelFingerprint string
	ModelProtocol                                                                                              string
	ContextBoundary                                                                                            string
	Generation                                                                                                 uint64
}
type turn struct {
	MemberID                                    string
	WorkspaceID, ConversationID, TurnID, Status string
	ExternalEvents                              bool               `json:"externalEvents,omitempty"`
	Events                                      []agentbotv1.Event `json:"-"`
	UpdatedUnix                                 int64              `json:"updatedUnix"`
}
type runtime struct {
	session                                          port.Session
	reviewer                                         *smartapproval.Reviewer
	approvalCache                                    *smartapproval.SessionCache
	questions                                        QuestionStore
	questionTimeout                                  time.Duration
	questionNamespace                                string
	workspaceID, conversationID, memberID, runtimeID string

	mu sync.Mutex

	activeMu  sync.Mutex
	command   *exec.Cmd
	sessionID string

	current               *activeTurn
	connectionFingerprint string
	exited                chan struct{}
	lastUsed              time.Time
	busy                  bool
}
type activeTurn struct {
	ctx          context.Context
	toolStatuses map[string]string

	streamMu                                 sync.Mutex
	streamErr                                error
	streamPatterns                           []string
	streamPatternsReady                      bool
	mu                                       sync.Mutex
	id, conversationID, actionMode, workMode string
	workDir, userPrompt                      string
	model                                    agentbotv1.Model
	smartApprovalModel                       *agentbotv1.Model
	projectCoordinator                       bool
	emit                                     func(agentbotv1.Event) error
	permissions                              map[string]*permissionWait
	nextPermission                           uint64
	approvedGrants                           []approvedGrantState
	waitingPermissions                       int
	activityLease                            *runActivityLease
	message                                  strings.Builder
	content                                  chatcontent.Composer
	captureCompletedContent                  bool
	pendingMessage                           string
	secrets                                  []string
	mcpServers                               []agentbotv1.MCPToolIdentity
	readOnlyMCP                              map[string]map[string]bool
	mcpToolPolicies                          map[string]port.MCPServerToolPolicy
	sessionEmitted                           bool
	// 仅当前 Thread pass 在内存中保留原始控制文本，不进入事件、快照或持久化。
	threadControlText *strings.Builder
}
type permissionWait struct {
	options     map[string]string
	allowAlways bool
	result      chan string
}

type approvedGrantState struct {
	grant    agentbotv1.ApprovedToolGrant
	consumed bool
}

type runActivityLease struct {
	mu      sync.Mutex
	begin   func() func()
	release func()
	paused  bool
	closed  bool
}

func newRunActivityLease(activity interface{ Begin() func() }) *runActivityLease {
	if activity == nil {
		return nil
	}
	return &runActivityLease{
		begin:   activity.Begin,
		release: activity.Begin(),
	}
}

func (l *runActivityLease) Pause() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.paused || l.release == nil {
		return
	}
	release := l.release
	l.release = nil
	l.paused = true
	release()
}

func (l *runActivityLease) Resume() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || !l.paused {
		return
	}
	l.release = l.begin()
	l.paused = false
}

func (l *runActivityLease) Close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	release := l.release
	l.release = nil
	l.closed = true
	l.mu.Unlock()
	if release != nil {
		release()
	}
}

// New preserves the process-owned startup used by long-lived session managers.
func New(cfg Config) (*Manager, error) { return NewContext(context.Background(), cfg) }

// NewContext lets short-lived configuration probes cancel metadata startup.
func NewContext(ctx context.Context, cfg Config) (*Manager, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var err error
	cfg, err = prepareManagerConfig(cfg)
	if err != nil {
		return nil, err
	}
	if cfg.NativeFactory == nil {
		return nil, errors.New("native Agent driver factory is required")
	}
	nativeDriver, err := cfg.NativeFactory(cfg.CodexModelCatalogPath)
	if err != nil {
		return nil, fmt.Errorf("load bundled Codex models: %w", err)
	}
	m := &Manager{cfg: cfg, native: nativeDriver, reviewer: smartapproval.NewReviewerFromEnv(), live: map[string]*runtime{}, sidecars: map[*exec.Cmd]struct{}{}, locks: map[string]chan struct{}{}, state: diskState{Conversations: map[string]*conversation{}, Turns: map[string]*turn{}}}
	if err := m.prepareGitCredentialHelper(); err != nil {
		return nil, fmt.Errorf("prepare Git credential helper: %w", err)
	}
	if err := m.restoreMetadata(); err != nil {
		return nil, err
	}
	archive, err := openMetadataArchive(ctx, cfg.Root)
	if err != nil {
		return nil, err
	}
	m.metadataArchive = archive
	m.pruneTurnLogsLocked(ctx)
	if err := m.persistLocked(ctx); err != nil {
		return nil, errors.Join(err, archive.Close())
	}
	return m, nil
}

func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for a := range m.sidecarAttempts {
		a.cancel()
	}
	for attempt := range m.conversationAttempts {
		attempt.cancel()
	}
	for native := range m.startingRuntimes {
		killProcessGroup(native.command)
	}
	for _, r := range m.live {
		killProcessGroup(r.command)
	}
	for command := range m.sidecars {
		killProcessGroup(command)
	}
	m.live = map[string]*runtime{}
	m.sidecars = map[*exec.Cmd]struct{}{}
	if m.metadataArchive != nil {
		return m.metadataArchive.Close()
	}
	return nil
}

// Active reports real native Turn work. Idle reusable ACP child processes do
// not keep the development environment active.
func (m *Manager) Active() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.starting > 0 || m.sidecarStarting > 0 || len(m.startingRuntimes) > 0 {
		return true
	}
	for _, runtime := range m.live {
		if runtime.busy && !runtime.waitingForPermission() {
			return true
		}
	}
	return len(m.sidecars) > 0
}

func (rt *runtime) waitingForPermission() bool {
	if rt == nil {
		return false
	}
	rt.activeMu.Lock()
	at := rt.current
	rt.activeMu.Unlock()
	if at == nil {
		return false
	}
	return at.isWaitingPermission()
}

func (at *activeTurn) isWaitingPermission() bool {
	if at == nil {
		return false
	}
	at.mu.Lock()
	waiting := at.waitingPermissions > 0
	at.mu.Unlock()
	return waiting
}
func (m *Manager) statePath() string {
	return filepath.Join(m.cfg.Root, ".agent-sessions", "metadata.json")
}
func (m *Manager) turnEventPath(t *turn) string {
	sum := sha256.Sum256([]byte(turnKey(t.WorkspaceID, t.ConversationID, t.TurnID, t.MemberID)))
	return filepath.Join(m.cfg.Root, ".agent-sessions", "turn-"+hex.EncodeToString(sum[:])+".ndjson")
}
func (m *Manager) appendTurnEvent(t *turn, event agentbotv1.Event) error {
	if t.ExternalEvents {
		return nil
	}
	encoded, err := json.Marshal(event)
	if err != nil || len(encoded) > 256<<10 {
		return errors.New("Turn event is too large")
	}
	file, err := os.OpenFile(m.turnEventPath(t), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err = file.Write(append(encoded, '\n')); err != nil {
		return err
	}
	return file.Sync()
}

func trimAmbiguousRecoveryEvents(events []agentbotv1.Event, afterSequence uint64) []agentbotv1.Event {
	trimmed := append([]agentbotv1.Event(nil), events...)
	for len(trimmed) > 0 && trimmed[len(trimmed)-1].Kind == "failed" && trimmed[len(trimmed)-1].ErrorCode == "ambiguous_recovery" {
		trimmed = trimmed[:len(trimmed)-1]
	}
	if afterSequence > 0 && uint64(len(trimmed)) > afterSequence {
		trimmed = trimmed[:afterSequence]
	}
	return trimmed
}

func (m *Manager) rewriteTurnEventsLocked(t *turn, events []agentbotv1.Event) error {
	if t.ExternalEvents {
		return nil
	}
	path := m.turnEventPath(t)
	tmp := path + ".new"
	var buf bytes.Buffer
	for _, ev := range events {
		encoded, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		buf.Write(encoded)
		buf.WriteByte('\n')
	}
	if err := os.WriteFile(tmp, buf.Bytes(), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
func (m *Manager) loadTurnEvents(t *turn) error {
	if t.ExternalEvents {
		return m.loadExternalTurnEvents(context.Background(), t)
	}
	file, err := os.Open(m.turnEventPath(t))
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 256<<10)
	for scanner.Scan() {
		if len(t.Events) >= maxEventsPerTurn {
			return errors.New("too many Turn events")
		}
		var event agentbotv1.Event
		if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Sequence != uint64(len(t.Events)+1) {
			return errors.New("invalid Turn event log")
		}
		t.Events = append(t.Events, event)
	}
	return scanner.Err()
}
func (m *Manager) pruneTurnLogsLocked(ctx context.Context) {
	var completed []*turn
	for _, t := range m.state.Turns {
		if t.Status == "completed" || t.Status == "failed" || t.Status == "ambiguous" {
			completed = append(completed, t)
		}
	}
	sort.Slice(completed, func(i, j int) bool { return completed[i].UpdatedUnix > completed[j].UpdatedUnix })
	changed := false
	for _, t := range completed[min(len(completed), maxRetainedTurnLogs):] {
		_ = os.Remove(m.turnEventPath(t))
		t.Events = []agentbotv1.Event{{Sequence: 1, Kind: "failed", ErrorCode: "replay_expired", Text: "Completed Turn event history has expired"}}
		t.Status = "pruned"
		changed = true
	}
	if changed {
		_ = m.persistLocked(ctx)
	}
}
func (m *Manager) persistLocked(ctx context.Context) error {
	if err := m.compactMetadataLocked(ctx); err != nil {
		return err
	}
	b, e := json.Marshal(m.state)
	if e != nil {
		return e
	}
	if len(b) > maxMetadataBytes {
		return errors.New("agent session metadata limit exceeded")
	}
	p := m.statePath()
	tmp := p + ".new"
	if e = os.WriteFile(tmp, b, 0600); e != nil {
		return e
	}
	f, e := os.OpenFile(tmp, os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		_ = f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(tmp, p); e != nil {
		return e
	}
	dir, e := os.Open(filepath.Dir(p))
	if e != nil {
		return e
	}
	defer dir.Close()
	return dir.Sync()
}
func key(ws, conv string, member ...string) string {
	k := ws + "\x00" + conv
	if len(member) > 0 && member[0] != "" {
		k += "\x00member:" + member[0]
	}
	return k
}
func turnKey(ws, conv, id string, member ...string) string {
	return key(ws, conv, member...) + "\x00" + id
}
func memberHome(relative, member string) string {
	if member != "" {
		return filepath.Join(relative, ".agent-home", "members-memory", member)
	}
	return filepath.Join(relative, ".agent-home")
}
func validID(s string) bool {
	if s == "" || len(s) > 200 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// Run 执行或重放一个原生 Turn；调用方身份与运行代次在进入状态机前校验。
func (m *Manager) Run(ctx context.Context, owner string, generation uint64, in agentbotv1.RunRequest, publish func(agentbotv1.Event) error) error {
	return m.runTurn(ctx, owner, generation, in, nil, publish)
}

// RunWithAdmission 取得原生容量后、启动进程前调用 admit；失败不会启动本轮原生执行。
func (m *Manager) RunWithAdmission(ctx context.Context, owner string, generation uint64, in agentbotv1.RunRequest, admit func() (agentbotv1.RunRequest, error), publish func(agentbotv1.Event) error) error {
	if admit == nil {
		return errors.New("turn admission required")
	}
	return m.runTurn(ctx, owner, generation, in, admit, publish)
}

func (m *Manager) runTurn(ctx context.Context, owner string, generation uint64, input agentbotv1.RunRequest, admit func() (agentbotv1.RunRequest, error), publish func(agentbotv1.Event) error) (runErr error) {
	input, requestedBoundary, err := m.validateRunInput(owner, generation, input, publish)
	if err != nil {
		return err
	}
	// 队列等待也消耗本轮期限，不能在真正启动进程时重新计时。
	ctx, cancel := runTurnDeadline(ctx, input.TimeoutSeconds)
	defer cancel()
	ctx, workingDirectory, releaseRun, err := m.reserveRunWorkspace(ctx, input)
	if err != nil {
		return err
	}
	defer releaseRun()
	conversationLock := m.conversationLock(key(input.WorkspaceID, input.ConversationID, input.MemberID))
	// 会话排队必须响应本轮取消，否则已取消请求仍会阻止工作目录清理。
	select {
	case conversationLock <- struct{}{}:
		defer func() { <-conversationLock }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	replayed, err := m.replayExistingTurn(ctx, input, publish)
	if replayed || err != nil {
		return err
	}
	activityLease := newRunActivityLease(m.cfg.Activity)
	if activityLease != nil {
		defer activityLease.Close()
	}
	state, err := m.prepareNativeRun(ctx, input, workingDirectory, requestedBoundary, generation)
	if err != nil {
		return err
	}
	state.activityLease = activityLease
	m.stopResetRuntime(state.resetRuntime)
	var deliveryErr error
	defer func() {
		if runErr == nil {
			runErr = deliveryErr
		}
	}()
	emit := m.nativeTurnEmitter(state, publish, &deliveryErr)
	return m.executeNativeRun(ctx, state, admit, emit)
}

func (m *Manager) abortNativeAdmission(ctx context.Context, t *turn, rt *runtime, reserved bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if reserved {
		m.starting--
	}
	if rt != nil {
		rt.busy = false
	}
	t.Status = "failed"
	if ctx.Err() != nil {
		t.Status = "canceled"
	}
	t.UpdatedUnix = time.Now().UnixNano()
	_ = m.persistLocked(context.WithoutCancel(ctx))
}

func validateModel(model agentbotv1.Model) error {
	if model.SubscriptionRevision != "" {
		return errors.New("account subscription is only available to personal Sandbox Chat")
	}
	if model.ContextWindowTokens < 0 || model.ContextWindowTokens > 1<<31-1 || model.MaxOutputTokens < 0 || model.MaxOutputTokens > 1<<31-1 {
		return errors.New("invalid model capacity")
	}
	parsed, err := url.Parse(model.BaseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return errors.New("invalid model base URL")
	}
	if len(model.APIKey) < 4 || len(model.APIKey) > 16<<10 || strings.TrimSpace(model.ModelID) == "" || len(model.ModelID) > 512 || strings.ContainsAny(model.ModelID, "\x00\r\n") {
		return errors.New("invalid model credentials or ID")
	}
	if len(model.Identity) > 2048 || strings.ContainsAny(model.Identity, "\x00\r\n") {
		return errors.New("invalid model identity")
	}
	return nil
}

func (m *Manager) validateConversationRoot(c *conversation) error {
	relative := filepath.Join("sessions", c.WorkspaceID, c.ConversationID)
	expected := filepath.Join(m.cfg.Root, memberHome(relative, c.MemberID))
	if c.Home != expected {
		return errors.New("session home mismatch")
	}
	if !filepath.IsAbs(c.WorkingDirectory) || filepath.Clean(c.WorkingDirectory) != c.WorkingDirectory {
		return errors.New("invalid working directory")
	}
	working, err := os.Lstat(c.WorkingDirectory)
	if err != nil || !working.IsDir() || working.Mode()&os.ModeSymlink != 0 {
		return errors.New("unsafe working directory")
	}
	root, err := os.OpenRoot(m.cfg.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	if c.MemberID != "" {
		if !validID(c.MemberID) {
			return errors.New("invalid member")
		}
		for _, path := range []string{filepath.Join(relative, ".agent-home", "members-memory"), memberHome(relative, c.MemberID)} {
			info, err := root.Lstat(path)
			if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return errors.New("unsafe member home")
			}
		}
	}
	for _, check := range []string{"sessions", filepath.Join("sessions", c.WorkspaceID), relative, filepath.Join(relative, ".agent-home"), filepath.Join(relative, "inputs"), filepath.Join(relative, "repositories"), filepath.Join(relative, "artifacts")} {
		info, err := root.Lstat(check)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("unsafe session directory")
		}
	}
	return nil
}

func (m *Manager) workingDirectory(ctx context.Context, workspaceID, conversationID string) (string, error) {
	directory := filepath.Join(m.cfg.Root, "sessions", workspaceID, conversationID)
	legacy := true
	if m.cfg.ResolveWorkingDirectory != nil {
		resolved, err := m.cfg.ResolveWorkingDirectory(ctx, workspaceID, conversationID)
		if err != nil {
			return "", err
		}
		if resolved != "" {
			directory = resolved
			legacy = false
		}
	}
	directory = filepath.Clean(directory)
	if !filepath.IsAbs(directory) {
		return "", errors.New("working directory must be absolute")
	}
	if legacy {
		root, err := os.OpenRoot(m.cfg.Root)
		if err != nil {
			return "", err
		}
		createErr := root.MkdirAll(filepath.Join("sessions", workspaceID, conversationID), 0750)
		closeErr := root.Close()
		if createErr != nil {
			return "", createErr
		}
		if closeErr != nil {
			return "", closeErr
		}
	}
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("working directory is unavailable")
	}
	return directory, nil
}

func (m *Manager) conversationLock(key string) chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	lock := m.locks[key]
	if lock == nil {
		lock = make(chan struct{}, 1)
		m.locks[key] = lock
	}
	return lock
}

type capacityWaiter struct{ key, turnID string }

// ensureLiveCapacity 在原生进程容量上按到达顺序等待；等待可由本轮 context 取消。
func (m *Manager) ensureLiveCapacity(ctx context.Context, exclude, turnID string) error {
	waiter := &capacityWaiter{key: exclude, turnID: turnID}
	m.mu.Lock()
	m.capacityWaiters = append(m.capacityWaiters, waiter)
	m.mu.Unlock()
	defer m.removeCapacityWaiter(waiter)
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		candidate, acquired, err := m.tryReserveCapacity(waiter)
		if err != nil || acquired {
			if candidate != nil {
				candidate.mu.Lock()
				killProcessGroup(candidate.command)
				candidate.mu.Unlock()
			}
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (m *Manager) tryReserveCapacity(waiter *capacityWaiter) (*runtime, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, false, errors.New("native Agent session manager closed")
	}
	if len(m.capacityWaiters) == 0 || m.capacityWaiters[0] != waiter {
		return nil, false, nil
	}
	if len(m.live)+m.starting < m.cfg.MaxLiveSessions {
		m.starting++
		return nil, true, nil
	}
	candidateKey, candidate := m.idleCapacityCandidateLocked(waiter.key)
	if candidate == nil {
		return nil, false, nil
	}
	delete(m.live, candidateKey)
	m.starting++
	return candidate, true, nil
}

func (m *Manager) idleCapacityCandidateLocked(exclude string) (string, *runtime) {
	var candidateKey string
	var candidate *runtime
	for key, value := range m.live {
		if key == exclude || value.busy {
			continue
		}
		if candidate == nil || value.lastUsed.Before(candidate.lastUsed) {
			candidateKey, candidate = key, value
		}
	}
	return candidateKey, candidate
}

func (m *Manager) removeCapacityWaiter(waiter *capacityWaiter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for index, current := range m.capacityWaiters {
		if current == waiter {
			m.capacityWaiters = append(m.capacityWaiters[:index], m.capacityWaiters[index+1:]...)
			return
		}
	}
}

// ProjectCapacity 返回原生会话池与指定项目 Thread 的当前占用事实。
func (m *Manager) ProjectCapacity(_ context.Context, workspace string, threads, queuedTurnIDs []string) projectapi.ProjectCapacity {
	set := capacityIDSet(threads)
	queued := capacityIDSet(queuedTurnIDs)
	m.mu.Lock()
	defer m.mu.Unlock()
	value := projectapi.ProjectCapacity{Known: true, Limit: m.cfg.MaxLiveSessions,
		Live: len(m.live), Starting: m.starting, Waiting: len(m.capacityWaiters),
		ProjectQueued: len(queued), Source: "native_agent_session_manager", ObservedAt: time.Now().UTC()}
	m.countLiveProjectCapacityLocked(&value, workspace, set)
	m.countQueuedProjectCapacityLocked(&value, workspace, set, queued)
	value.Available = max(0, value.Limit-value.Busy-value.Starting)
	return value
}

func capacityIDSet(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

func (m *Manager) countLiveProjectCapacityLocked(value *projectapi.ProjectCapacity, workspace string, threads map[string]bool) {
	for _, rt := range m.live {
		if !rt.busy {
			continue
		}
		value.Busy++
		if rt.workspaceID == workspace && threads[rt.conversationID] {
			value.ProjectBusy++
		}
	}
}

func (m *Manager) countQueuedProjectCapacityLocked(value *projectapi.ProjectCapacity, workspace string, threads, queued map[string]bool) {
	for _, waiter := range m.capacityWaiters {
		if waiter.turnID != "" && queued[waiter.turnID] {
			continue
		}
		if !capacityWaiterBelongsToProject(waiter.key, workspace, threads) {
			continue
		}
		value.ProjectQueued++
		if waiter.turnID != "" {
			queued[waiter.turnID] = true
		}
	}
}

func capacityWaiterBelongsToProject(waiterKey, workspace string, threads map[string]bool) bool {
	for thread := range threads {
		prefix := key(workspace, thread)
		if waiterKey == prefix || strings.HasPrefix(waiterKey, prefix+"\x00member:") {
			return true
		}
	}
	return false
}

func (m *Manager) finish(ctx context.Context, t *turn, status string, emit func(agentbotv1.Event) error, ev agentbotv1.Event) {
	_ = emit(ev)
	m.mu.Lock()
	t.Status = status
	t.UpdatedUnix = time.Now().UnixNano()
	_ = m.persistLocked(ctx)
	m.pruneTurnLogsLocked(ctx)
	m.mu.Unlock()
}
func (m *Manager) start(ctx context.Context, c *conversation, in agentbotv1.RunRequest, subscriptionEnv []string) (*runtime, error) {
	if err := m.prepareHome(c, in); err != nil {
		return nil, startupFailure("prepare", err, "", false, in, nil)
	}
	argv := m.cfg.Commands[in.RuntimeID]
	if in.Model.SubscriptionRevision != "" && in.RuntimeID == agentbotv1.QwenSubscriptionProvider && len(m.cfg.QwenSubscriptionCommand) > 0 {
		argv = m.cfg.QwenSubscriptionCommand
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Dir = c.WorkingDirectory
	workDir := c.WorkingDirectory
	var stderr boundedDiagnostic
	cmd.Stderr = &stderr
	if in.Model.SubscriptionRevision != "" && in.RuntimeID == agentbotv1.QwenSubscriptionProvider {
		workDir = m.cfg.SubscriptionWorkingDir
		if err := configureSubscriptionCommand(cmd, c, workDir, in); err != nil {
			return nil, startupFailure("prepare", err, "", false, in, nil)
		}
	}
	env, err := m.nativeRunEnvironment(ctx, c.Home, in, subscriptionEnv)
	if err != nil {
		return nil, startupFailure("prepare", err, "", false, in, nil)
	}
	cmd.Env = env
	rt := &runtime{reviewer: m.reviewer, approvalCache: smartapproval.NewSessionCache(), questions: m.cfg.Questions, questionTimeout: m.cfg.QuestionTimeout, questionNamespace: newQuestionNamespace(), workspaceID: in.WorkspaceID, conversationID: in.ConversationID, memberID: in.MemberID, connectionFingerprint: runConnectionFingerprint(m.native, in), exited: make(chan struct{}), lastUsed: time.Now(), runtimeID: in.RuntimeID}
	nativeID := c.NativeSessionID
	session, err := m.native.Open(ctx, port.Open{RuntimeID: in.RuntimeID, Home: c.Home, ProjectCoordinator: in.ProjectCoordinator, Command: cmd, WorkDir: workDir, Model: in.Model, LocalCLI: in.LocalCLI != nil, NativeID: nativeID, MCPServers: in.MCPServers, Questions: m.cfg.Questions != nil, Start: func(cmd *exec.Cmd) error {
		return m.startNativeCommand(rt, cmd)
	}}, rt.observer())
	if err != nil {
		return nil, m.nativeOpenFailure(ctx, rt, err, &stderr, in, env)
	}
	rt.session = session
	rt.sessionID = session.ID()
	stage, err := m.persistStartedSession(ctx, c, nativeID, rt.sessionID)
	if err != nil {
		return nil, startupFailureWithDiagnostic(stage, errors.Join(err, m.stopFailedNative(ctx, rt)), &stderr, in, env)
	}
	return rt, nil
}

func (m *Manager) nativeRunEnvironment(ctx context.Context, home string, in agentbotv1.RunRequest, subscriptionEnv []string) ([]string, error) {
	var env []string
	switch {
	case in.LocalCLI != nil:
		var err error
		env, err = m.cfg.LocalCLIEnvironment(ctx, in)
		if err != nil {
			return nil, err
		}
	case in.Model.SubscriptionRevision != "" && in.RuntimeID == agentbotv1.QwenSubscriptionProvider:
		env = m.subscriptionProcessEnvironment(home, subscriptionEnv, in.GitCredentials)
	default:
		env = m.nativeProcessEnvironment(home, in.RuntimeID, in.Model, in.GitCredentials)
	}
	if len(in.LarkCLI) > 0 {
		encoded, err := json.Marshal(in.LarkCLI)
		if err != nil {
			return nil, err
		}
		env = append(env, "FUSION_LARK_CLI_CONNECTIONS="+string(encoded))
	}
	return env, nil
}

func (m *Manager) nativeOpenFailure(ctx context.Context, rt *runtime, err error, stderr *boundedDiagnostic, in agentbotv1.RunRequest, env []string) error {
	stage := "command"
	if failure, ok := errors.AsType[*port.StartupError](err); ok {
		stage = failure.Stage
	}
	stopErr := m.stopFailedNative(ctx, rt)
	if in.Model.SubscriptionRevision != "" {
		// Provider or credential errors can embed private native diagnostics.
		return startupFailure(stage, errors.New("sandbox subscription session could not start"), "", false, in, nil)
	}
	return startupFailureWithDiagnostic(stage, errors.Join(err, stopErr), stderr, in, env)
}

func (m *Manager) persistStartedSession(ctx context.Context, c *conversation, previousID, sessionID string) (string, error) {
	stage := "load"
	if previousID == "" {
		stage = "new"
		m.mu.Lock()
		c.NativeSessionID = sessionID
		persistErr := m.persistLocked(ctx)
		m.mu.Unlock()
		if persistErr != nil {
			return stage, persistErr
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return stage, m.persistLocked(ctx)
}

// nativeProcessEnvironment supplies only the runtime-specific authentication
// mechanism selected by the frozen model. It deliberately removes inherited
// proxy variables because Agent sessions now reach the configured gateway
// directly rather than through the legacy Control Plane egress proxy.
func (m *Manager) nativeProcessEnvironment(home, runtimeID string, model agentbotv1.Model, gitCredentials []agentbotv1.GitCredential) []string {
	managed := map[string]struct{}{"HOME": {}, "NO_BROWSER": {}, "FUSION_LARK_CLI_CONNECTIONS": {}, runnerv1.RunnerModelAPIKeyEnv: {}}
	proxyVariables := map[string]struct{}{
		"http_proxy": {}, "https_proxy": {}, "all_proxy": {}, "no_proxy": {}, "ftp_proxy": {},
	}
	env := make([]string, 0, len(os.Environ())+8)
	for _, value := range os.Environ() {
		name, _, _ := strings.Cut(value, "=")
		upperName := strings.ToUpper(name)
		if _, exists := managed[name]; exists || harness.ManagedEnvironmentVariable(name) {
			continue
		}
		if strings.HasPrefix(upperName, "GIT_") || strings.HasPrefix(upperName, "FUSION_GIT_") || strings.HasPrefix(upperName, "FUSION_AGENT_GIT_") || strings.Contains(upperName, "ASKPASS") || agentbotv1.IsManagedGitCLIEnvVar(name) {
			continue
		}
		if _, exists := proxyVariables[strings.ToLower(name)]; exists {
			continue
		}
		env = append(env, value)
	}
	env = append(env, agentruntime.HomeEnvironment(home)...)
	env = m.appendGitEnvironment(append(env, "NO_BROWSER=1"), gitCredentials)
	return append(env, m.native.Environment(home, runtimeID, model, m.cfg.NativeCommands, m.modelQuestionInstructions())...)
}

func (m *Manager) appendGitEnvironment(env []string, gitCredentials []agentbotv1.GitCredential) []string {
	env = append(env,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=fusion-bot", "GIT_AUTHOR_EMAIL=no-reply@skymythos.ai",
		"GIT_COMMITTER_NAME=fusion-bot", "GIT_COMMITTER_EMAIL=no-reply@skymythos.ai",
	)
	encoded, _ := json.Marshal(gitCredentials)
	if gitCredentials == nil {
		encoded = []byte("[]")
	}
	env = append(env,
		gitCredentialHelperEnvironment+"="+m.gitCredentialHelperPath(),
		gitCredentialEnvironment+"="+string(encoded),
		"GIT_CONFIG_PARAMETERS="+gitConfigParameters(
			"credential.helper=",
			"credential.helper=!python3 \"$"+gitCredentialHelperEnvironment+"\"",
			"credential.useHttpPath=true",
		),
	)
	return appendGitCLIEnvironment(env, gitCredentials)
}

func appendGitCLIEnvironment(env []string, gitCredentials []agentbotv1.GitCredential) []string {
	cliEnv := agentbotv1.GitCLIEnvFromCredentials(gitCredentials)
	if len(cliEnv) == 0 {
		return env
	}
	keys := make([]string, 0, len(cliEnv))
	for k := range cliEnv {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		env = append(env, k+"="+cliEnv[k])
	}
	return env
}

// 原生 Adapter 要求显式配置的 home 已存在；新会话与恢复会话均在启动前准备。
func prepareNativeConfigDirectories(home string) error {
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range agentruntime.NativeDirectories() {
		if err := root.Mkdir(name, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("unsafe native configuration directory")
		}
	}
	return systemskills.PrepareHome(home)
}

var credentialDiagnosticPattern = regexp.MustCompile(`(?i)(authorization|api[_-]?key|token|secret|password|credential)([[:space:]]*[:=][[:space:]]*)((?:bearer[[:space:]]+)?[^[:space:],;]+)`)
var urlUserInfoDiagnosticPattern = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/@[:space:]]+@`)

func startupFailureWithDiagnostic(stage string, cause error, stderr *boundedDiagnostic, in agentbotv1.RunRequest, env []string) error {
	value, truncated := stderr.snapshot()
	return startupFailure(stage, cause, value, truncated, in, env)
}

func startupFailure(stage string, cause error, stderr string, stderrTruncated bool, in agentbotv1.RunRequest, env []string) error {
	parts := make([]string, 0, 2)
	if cause != nil {
		parts = append(parts, cause.Error())
	}
	if value := strings.TrimSpace(stderr); value != "" {
		parts = append(parts, value)
	}
	secrets := startupDiagnosticSecrets(in, env)
	detail := strings.Join(parts, ": ")
	if stderrTruncated {
		detail = trimTruncatedSecretPrefix(detail, secrets)
	}
	detail = redact(detail, secrets)
	detail = credentialDiagnosticPattern.ReplaceAllString(detail, "$1$2[REDACTED]")
	detail = urlUserInfoDiagnosticPattern.ReplaceAllString(detail, "$1[REDACTED]@")
	detail = strings.Map(func(character rune) rune {
		if character == '\n' || character == '\r' || character == '\t' || character >= 0x20 {
			return character
		}
		return -1
	}, detail)
	if len(detail) > maxStartupDiagnosticBytes {
		detail = detail[:maxStartupDiagnosticBytes]
	}
	return &startupError{stage: stage, detail: strings.TrimSpace(detail)}
}

func trimTruncatedSecretPrefix(value string, secrets []string) string {
	cut := len(value)
	for _, secret := range secrets {
		candidates := []string{secret}
		if encoded, err := json.Marshal(secret); err == nil && len(encoded) >= 2 {
			candidates = append(candidates, string(encoded[1:len(encoded)-1]))
		}
		for _, candidate := range candidates {
			limit := len(candidate) - 1
			if limit > len(value) {
				limit = len(value)
			}
			for length := limit; length > 0; length-- {
				if strings.HasSuffix(value[:cut], candidate[:length]) {
					cut -= length
					break
				}
			}
		}
	}
	return value[:cut]
}

func startupDiagnosticSecrets(in agentbotv1.RunRequest, env []string) []string {
	secrets := append([]string(nil), requestSecrets(in)...)
	for _, entry := range env {
		name, value, found := strings.Cut(entry, "=")
		upper := strings.ToUpper(name)
		if found && len(value) >= 4 && (strings.Contains(upper, "KEY") || strings.Contains(upper, "TOKEN") || strings.Contains(upper, "SECRET") || strings.Contains(upper, "PASS") || strings.Contains(upper, "CREDENTIAL") || strings.Contains(upper, "AUTH") || strings.Contains(upper, "COOKIE") || strings.Contains(upper, "DATABASE_URL") || strings.Contains(upper, "DSN")) {
			secrets = append(secrets, value)
		}
	}
	return secrets
}

func startupFailureEvent(prefix string, err error, in agentbotv1.RunRequest) agentbotv1.Event {
	stage, detail := "command", ""
	var startup *startupError
	if errors.As(err, &startup) {
		stage, detail = startup.stage, startup.detail
	}
	data, _ := json.Marshal(struct {
		Stage  string `json:"stage"`
		Detail string `json:"detail,omitempty"`
	}{Stage: stage, Detail: detail})
	return sanitizeEvent(agentbotv1.Event{Kind: "failed", ErrorCode: prefix + "_" + stage + "_failed", Text: "ACP session startup failed during " + stage, Data: data}, requestSecrets(in))
}

func killProcessGroup(command *exec.Cmd) {
	if command != nil && command.Process != nil {
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		_ = command.Process.Kill()
	}
}

func fingerprint(model agentbotv1.Model) string {
	identity := model.Identity
	if identity == "" {
		identity = model.BaseURL
	}
	sum := sha256.Sum256([]byte(model.Protocol + "\x00" + identity + "\x00" + model.ProviderID + "\x00" + model.ModelID))
	return hex.EncodeToString(sum[:])
}

func requestSecrets(in agentbotv1.RunRequest) []string {
	return secretredact.RequestSecrets(in)
}
func redact(value string, secrets []string) string {
	for _, secret := range secrets {
		value = strings.ReplaceAll(value, secret, "[REDACTED]")
		if encoded, err := json.Marshal(secret); err == nil && len(encoded) >= 2 {
			value = strings.ReplaceAll(value, string(encoded[1:len(encoded)-1]), "[REDACTED]")
		}
	}
	return value
}
func sanitizeEvent(event agentbotv1.Event, secrets []string) agentbotv1.Event {
	event.Text = redact(event.Text, secrets)
	event.Title = redact(event.Title, secrets)
	if event.MCP != nil {
		identity := *event.MCP
		identity.ID, identity.Name = redact(identity.ID, secrets), redact(identity.Name, secrets)
		identity.ReleaseVersion = redact(identity.ReleaseVersion, secrets)
		identity.Server, identity.Tool = redact(identity.Server, secrets), redact(identity.Tool, secrets)
		event.MCP = &identity
	}
	if len(event.Data) > 0 {
		event.Data = json.RawMessage(redact(string(event.Data), secrets))
	}
	if event.Permission != nil {
		perm := *event.Permission
		perm.Title = redact(perm.Title, secrets)
		perm.ToolName = redact(perm.ToolName, secrets)
		perm.Input = redact(perm.Input, secrets)
		perm.Reason = redact(perm.Reason, secrets)
		if len(perm.Options) > 0 {
			perm.Options = append([]agentbotv1.PermissionOption(nil), perm.Options...)
			for i := range perm.Options {
				perm.Options[i].Name = redact(perm.Options[i].Name, secrets)
			}
		}
		event.Permission = &perm
	}
	return event
}
func (m *Manager) selectModel(ctx context.Context, rt *runtime, c *conversation, in agentbotv1.RunRequest) error {
	if in.LocalCLI != nil && in.LocalCLI.ModelID == "" {
		return nil
	}
	fp := fingerprint(in.Model)
	m.mu.Lock()
	current := c.ModelFingerprint
	m.mu.Unlock()
	if current == fp && in.Model.SubscriptionRevision == "" {
		return nil
	}
	if err := rt.session.SelectModel(ctx, in.Model.ModelID, current == ""); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c.ModelID = in.Model.ModelID
	c.ModelFingerprint = fp
	c.ModelProtocol = in.Model.Protocol
	return m.persistLocked(ctx)
}
func (m *Manager) selectActionMode(ctx context.Context, rt *runtime, value string) error {
	return rt.session.SelectActionMode(ctx, value)
}
func (m *Manager) selectWorkMode(ctx context.Context, rt *runtime, value string) error {
	return rt.session.SelectWorkMode(ctx, value)
}
func workModeConfiguration(rt *runtime) *agentbotv1.SessionConfiguration {
	return rt.session.Configuration()
}

// Permission 在同一活跃 Turn 中完成审批；旧代次和错误身份不会触达等待者。
func (m *Manager) Permission(ctx context.Context, owner string, g uint64, in agentbotv1.PermissionResponse) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if owner != m.cfg.OwnerID || g != m.cfg.Generation {
		return &requestError{requestForbidden, "forbidden"}
	}
	if in.RuntimeGeneration != g {
		return &requestError{requestInvalid, "invalid request"}
	}
	m.mu.Lock()
	rt := m.live[key(in.WorkspaceID, in.ConversationID, in.MemberID)]
	m.mu.Unlock()
	if rt == nil {
		return &requestError{requestConflict, "unknown permission"}
	}
	rt.activeMu.Lock()
	defer rt.activeMu.Unlock()
	at := rt.current
	if at == nil || at.id != in.TurnID {
		return &requestError{requestConflict, "unknown permission"}
	}
	at.mu.Lock()
	pw := at.permissions[in.RequestID]
	if pw == nil {
		at.mu.Unlock()
		return &requestError{requestConflict, "unknown permission"}
	}
	kind, ok := pw.options[in.OptionID]
	if !ok || (kind == "allow_always" && !pw.allowAlways) {
		at.mu.Unlock()
		return &requestError{requestConflict, "invalid permission option"}
	}
	select {
	case pw.result <- in.OptionID:
		delete(at.permissions, in.RequestID)
		at.mu.Unlock()
		_ = at.emitEvent(agentbotv1.Event{Kind: "permission_resolved", Status: "selected", Permission: &agentbotv1.Permission{ID: in.RequestID}})
		return nil
	default:
		at.mu.Unlock()
		return &requestError{requestConflict, "permission already resolved"}
	}
}

type requestFailure uint8

const (
	requestForbidden requestFailure = iota
	requestInvalid
	requestConflict
	requestUnavailable
	requestStorage
)

type requestError struct {
	kind    requestFailure
	message string
}

func (e *requestError) Error() string { return e.message }
