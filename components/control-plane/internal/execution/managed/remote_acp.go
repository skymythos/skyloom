package managed

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	acp "github.com/coder/acp-go-sdk"
)

const (
	defaultShimBinary        = "/app/fusion-acp-stdio-shim"
	maxShimScanBytes         = 4 * 1024 * 1024
	sandboxConfigBaseDir     = "/tmp/fusion-runtime"
	acpInitRequestID         = 1
	acpSessionNewRequestID   = 2
	acpPromptRequestID       = 3
	acpSessionLoadRequestID  = 4
	defaultKeepAliveInterval = 45 * time.Second
	defaultKeepAliveTTL      = 3 * time.Minute
)

// RemoteACPOptions supplies the runtime handles required to execute one ACP node inside E2B.
type RemoteACPOptions struct {
	Client               *e2bclient.Client
	Target               e2bclient.EnvdTarget
	BlobSink             transcriptstore.BlobSink
	IndexStore           transcriptstore.IndexStore
	Live                 *LiveHub
	WorkspaceID          string
	RunID                string
	Node                 NodeSpec
	Attempt              int
	WriterEpoch          uint64
	SandboxID            string
	ShimBinary           string
	ExistingPID          uint32
	ExistingCursorSeq    uint64
	StartSegIndex        int
	NextSeq              func() uint64
	ACPSessionID         string
	OnPID                func(uint32)
	OnSession            func(string)
	OnCursor             func(uint64)
	ModelProxy           *ModelProxy
	MCPBridge            *MCPBridge
	domain               Domain
	approvalGrant        toolApprovalGrant
	confirmApproval      func() (bool, error)
	SecretVault          SandboxPlaceholderVault
	EgressProxyURL       string
	OnUsage              func(ModelUsage)
	Sanitize             transcriptstore.SanitizerFunc
	Git                  *GitSpec
	GitAuthHeader        string
	StrictMCPAuthHeaders bool
}

type shimOutbound struct {
	FrameID uint64 `json:"frame_id,omitempty"`
	Stream  string `json:"stream,omitempty"`
	Line    string `json:"line,omitempty"`
	Control string `json:"control,omitempty"`
	Error   string `json:"error,omitempty"`
}

// RunACPNode starts or reconnects /app/fusion-acp-stdio-shim over E2B envd, drives the ACP turn,
// mirrors events into LiveHub, and seals compressed .journal.zst segments into S3 + Postgres.
func RunACPNode(ctx context.Context, opts RemoteACPOptions) (outRes NodeResult, outErr error) {
	if opts.Client == nil || opts.BlobSink == nil || opts.IndexStore == nil {
		return NodeResult{}, fmt.Errorf("%w: client, blobSink, and indexStore are required", ErrInvalidSpec)
	}
	mcpToken, revokeLeases, err := setupNodeLeases(&opts)
	if err != nil {
		return NodeResult{}, err
	}
	defer func() {
		usage := revokeLeases()
		outRes.Usage.InputTokens += usage.InputTokens
		outRes.Usage.OutputTokens += usage.OutputTokens
		outRes.Usage.CacheReadTokens += usage.CacheReadTokens
		outRes.Usage.CacheWriteTokens += usage.CacheWriteTokens
		cleanupNodeConfigIfNeeded(ctx, opts)
	}()

	writer, err := newNodeTranscriptWriter(opts)
	if err != nil {
		return NodeResult{}, err
	}
	defer func() { _ = writer.Close(context.WithoutCancel(ctx)) }()

	resume, err := recoverACPTranscript(ctx, opts)
	if err != nil {
		return NodeResult{}, err
	}
	if resume.done {
		return resume.result(opts), resume.err
	}
	conn, reconnected, mcpServers, err := openOrAttachShimConn(ctx, opts, resume.frameID)
	if err != nil {
		return NodeResult{}, err
	}
	defer func() { _ = conn.Close() }()
	reportPIDIfPresent(opts.OnPID, conn.PID())

	res, completed, driveErr := driveACPConversation(ctx, conn, writer, opts, resume, reconnected, mcpServers)
	flushErr := writer.Close(ctx)
	out, finalErr := finalizeACPOutcome(ctx, opts, conn, res, completed, driveErr, flushErr)
	markWaitingIfMCPParked(opts, mcpToken, &out, finalErr)
	return out, finalErr
}

func reportPIDIfPresent(cb func(uint32), pid uint32) {
	if cb != nil && pid > 0 {
		cb(pid)
	}
}

func finalizeACPOutcome(
	ctx context.Context,
	opts RemoteACPOptions,
	conn *e2bclient.ACPStdioConn,
	res NodeResult,
	completed bool,
	driveErr, flushErr error,
) (NodeResult, error) {
	if driveErr != nil {
		return res, driveErr
	}
	if flushErr != nil {
		return res, flushErr
	}
	if completed {
		_ = opts.Client.SendProcessSignal(context.WithoutCancel(ctx), opts.Target, selectorForConn(conn, opts), e2bclient.SignalSIGTERM)
		if res.State == "" {
			res.State = string(StateCompleted)
		}
		return res, nil
	}
	_ = conn.Close()
	endEvt, waitErr := conn.Wait()
	if waitErr != nil {
		return res, waitErr
	}
	if endEvt != nil && endEvt.ExitCode != 0 {
		res.State = string(StateFailed)
		res.Error = fmt.Sprintf("acp shim exited with code %d: %s", endEvt.ExitCode, sanitizeNodeOutputText(opts.Sanitize, endEvt.Error))
		return res, errors.New(res.Error)
	}
	if len(opts.Node.CommandOverride) == 0 || endEvt == nil {
		return res, errors.New("ACP stream ended without a terminal response")
	}
	res.State = string(StateCompleted)
	return res, nil
}

func newNodeTranscriptWriter(opts RemoteACPOptions) (*transcriptstore.StreamWriter, error) {
	return transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
		Key: transcriptstore.CorrelationKey{
			WorkspaceID: opts.WorkspaceID,
			RunID:       opts.RunID,
			NodeID:      opts.Node.ID,
			Attempt:     opts.Attempt,
			WriterEpoch: opts.WriterEpoch,
		},
		BlobSink:          opts.BlobSink,
		IndexStore:        opts.IndexStore,
		StartSeq:          opts.ExistingCursorSeq,
		StartSegIndex:     opts.StartSegIndex,
		AllowMonotonicSeq: true,
	})
}

func tryReconnectShimConn(ctx context.Context, opts RemoteACPOptions, lastFrameID uint64) (*e2bclient.ACPStdioConn, error) {
	conn, err := opts.Client.ReconnectACPStdioConn(ctx, opts.Target, e2bclient.ProcessSelector{PID: opts.ExistingPID})
	if err != nil {
		return nil, err
	}
	if len(opts.Node.CommandOverride) != 0 {
		return conn, nil
	}
	replayCmd, _ := json.Marshal(map[string]any{"_shim_op": "replay", "last_frame_id": lastFrameID})
	if _, err := conn.Write(append(replayCmd, '\n')); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func prepareShimProcessRequest(ctx context.Context, opts RemoteACPOptions) (e2bclient.StartProcessRequest, []map[string]any, error) {
	envs := make(map[string]string, len(opts.Node.Env)+6)
	maps.Copy(envs, opts.Node.Env)
	runtimeID := firstNonEmpty(opts.Node.RuntimeID, opts.Node.Model.RuntimeID)
	if err := stageModelConfig(ctx, opts, runtimeID, envs); err != nil {
		return e2bclient.StartProcessRequest{}, nil, err
	}
	if err := stageVaultPlaceholders(ctx, opts, envs); err != nil {
		return e2bclient.StartProcessRequest{}, nil, err
	}
	mcpServers, err := stageNodeMaterialization(ctx, opts, nodeConfigDir(opts), envs)
	if err != nil {
		return e2bclient.StartProcessRequest{}, nil, err
	}
	stageGitCLIEnv(opts.Git, opts.GitAuthHeader, opts.Node.Materialize, envs)
	applyDeepSeekForwardEnv(runtimeID, opts, envs)
	cmd, args, err := resolveShimCommand(opts, runtimeID)
	if err != nil {
		return e2bclient.StartProcessRequest{}, nil, err
	}
	processCwd := firstNonEmpty(opts.Node.WorkDir, "/workspace/repo")
	if len(opts.Node.CommandOverride) == 0 {
		// acp-stdio-shim ensures --workdir exists before starting the child runtime;
		// leaving envd Cwd unset prevents ENOENT on fresh SandboxSet emptyDir mounts.
		processCwd = ""
	}
	return e2bclient.StartProcessRequest{
		Tag: tagForOpts(opts),
		Process: e2bclient.ProcessConfig{
			Cmd:  cmd,
			Args: args,
			Cwd:  processCwd,
			Envs: envs,
		},
	}, mcpServers, nil
}

func resolveShimCommand(opts RemoteACPOptions, runtimeID string) (string, []string, error) {
	if len(opts.Node.CommandOverride) > 0 {
		return opts.Node.CommandOverride[0], opts.Node.CommandOverride[1:], nil
	}
	def, ok := agentruntime.Get(runtimeID)
	if !ok {
		return "", nil, fmt.Errorf("%w: unknown agent runtime %q", ErrInvalidSpec, runtimeID)
	}
	shimBin := firstNonEmpty(opts.ShimBinary, defaultShimBinary)
	workDir := firstNonEmpty(opts.Node.WorkDir, "/workspace/repo")
	return shimBin, []string{"--runtime", def.RuntimeID, "--workdir", workDir}, nil
}

func driveACPConversation(ctx context.Context, conn *e2bclient.ACPStdioConn, writer *transcriptstore.StreamWriter, opts RemoteACPOptions, resume *acpTranscript, reconnected bool, mcpServers []map[string]any) (NodeResult, bool, error) {
	res := resume.result(opts)
	seq := opts.ExistingCursorSeq
	if !reconnected {
		res.ACPSessionID = ""
	}
	if !reconnected && len(opts.Node.CommandOverride) == 0 {
		var err error
		seq, err = recordPromptEvent(ctx, writer, opts, seq)
		if err != nil {
			return res, false, err
		}
		if err := sendJSONLine(conn, map[string]any{
			"jsonrpc": "2.0", "id": acpInitRequestID, "method": "initialize",
			"params": managedACPInitialize(),
		}); err != nil {
			return res, false, err
		}
	}
	return scanAndDriveConn(ctx, conn, writer, opts, res, resume, reconnected, seq, mcpServers)
}

func scanAndDriveConn(ctx context.Context, conn *e2bclient.ACPStdioConn, writer *transcriptstore.StreamWriter, opts RemoteACPOptions, res NodeResult, resume *acpTranscript, reconnected bool, seq uint64, mcpServers []map[string]any) (NodeResult, bool, error) {
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64*1024), maxShimScanBytes)
	stage := initACPStage(reconnected, res.ACPSessionID)
	replay := pendingShimReplay{pending: reconnected && len(opts.Node.CommandOverride) == 0}
	pidSent := false
	for scanner.Scan() {
		if !pidSent && conn.PID() > 0 {
			pidSent = true
			reportPIDIfPresent(opts.OnPID, conn.PID())
		}
		frames, err := replay.accept(unwrapShimLine(scanner.Text()))
		if err != nil {
			res.OutputText = sanitizeNodeOutputText(opts.Sanitize, resume.output.String())
			return res, false, err
		}
		for _, frame := range frames {
			var done bool
			res, stage, seq, done, err = processOneShimLine(ctx, conn, writer, opts, frame, res, stage, seq, &resume.frameID, &resume.output, mcpServers)
			if err != nil || done {
				res.OutputText = sanitizeNodeOutputText(opts.Sanitize, resume.output.String())
				return res, done, err
			}
		}
	}
	res.OutputText = sanitizeNodeOutputText(opts.Sanitize, resume.output.String())
	return res, false, scanner.Err()
}

func processOneShimLine(
	ctx context.Context,
	conn io.Writer,
	writer *transcriptstore.StreamWriter,
	opts RemoteACPOptions,
	frame shimOutbound,
	res NodeResult,
	stage acpDriveStage,
	seq uint64,
	lastFrameID *uint64,
	outputs *acpOutputBuffer,
	mcpServers []map[string]any,
) (NodeResult, acpDriveStage, uint64, bool, error) {
	if frame.Control != "" || frame.Line == "" || (frame.FrameID != 0 && frame.FrameID <= *lastFrameID) {
		return res, stage, seq, false, nil
	}
	*lastFrameID = max(*lastFrameID, frame.FrameID)
	seq = nextLineSeq(opts.NextSeq, seq)
	if err := recordLineEvent(ctx, writer, opts, seq, frame); err != nil {
		return res, stage, seq, false, err
	}
	if frame.Stream != "stdout" {
		return res, stage, seq, false, nil
	}
	nextRes, nextStage, err := handleACPLine(conn, opts, frame.Line, res, stage, outputs, mcpServers)
	return nextRes, nextStage, seq, nextStage == acpStageDone && err == nil, err
}

func nextLineSeq(fn func() uint64, cur uint64) uint64 {
	if fn != nil {
		return fn()
	}
	return cur + 1
}

type acpDriveStage uint8

const (
	acpStageAwaitInit acpDriveStage = iota
	acpStageAwaitLoad
	acpStageAwaitSession
	acpStageAwaitPrompt
	acpStageDone
)

func initACPStage(reconnected bool, existingSession string) acpDriveStage {
	if reconnected && existingSession != "" {
		return acpStageAwaitPrompt
	}
	return acpStageAwaitInit
}

func recordPromptEvent(ctx context.Context, writer *transcriptstore.StreamWriter, opts RemoteACPOptions, seq uint64) (uint64, error) {
	if strings.TrimSpace(opts.Node.Prompt) == "" {
		return seq, nil
	}
	nextSeq := nextLineSeq(opts.NextSeq, seq)
	payload, err := json.Marshal(PromptRecordPayload{
		Prompt:    opts.Node.Prompt,
		SessionID: opts.ACPSessionID,
	})
	if err != nil {
		return seq, err
	}
	if err := publishTranscriptRecord(ctx, writer, opts, nextSeq, "stdin", PromptEventKind, payload); err != nil {
		return seq, err
	}
	return nextSeq, nil
}

func recordLineEvent(ctx context.Context, writer *transcriptstore.StreamWriter, opts RemoteACPOptions, seq uint64, frame shimOutbound) error {
	payload, _ := json.Marshal(acpTranscriptFrame{Line: frame.Line, ShimFrameID: frame.FrameID})
	return publishTranscriptRecord(ctx, writer, opts, seq, frame.Stream, "acp.frame", payload)
}

func publishTranscriptRecord(ctx context.Context, writer *transcriptstore.StreamWriter, opts RemoteACPOptions, seq uint64, stream, kind string, payload []byte) error {
	rec := transcriptstore.EventRecord{
		Seq:        seq,
		ObservedAt: time.Now().UTC(),
		Stream:     stream,
		Kind:       kind,
		Payload:    payload,
	}
	sanitized, err := applyTranscriptSanitizer(opts.Sanitize, rec)
	if err != nil {
		return err
	}
	if _, err := writer.Append(ctx, sanitized); err != nil {
		return err
	}
	if opts.OnCursor != nil {
		opts.OnCursor(seq)
	}
	opts.Live.Publish(LiveEvent{
		WorkspaceID: opts.WorkspaceID,
		RunID:       opts.RunID,
		NodeID:      opts.Node.ID,
		Attempt:     opts.Attempt,
		Seq:         seq,
		Stream:      stream,
		Kind:        sanitized.Kind,
		Payload:     sanitized.Payload,
		Timestamp:   sanitized.ObservedAt,
	})
	return nil
}

func decodeACPRPC(line string) (acpRPCMsg, bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "{") {
		return acpRPCMsg{}, false
	}
	var rpc acpRPCMsg
	if err := json.Unmarshal([]byte(trimmed), &rpc); err != nil {
		return acpRPCMsg{}, false
	}
	return rpc, rpc.JSONRPC == "2.0"
}

func handleACPLine(conn io.Writer, opts RemoteACPOptions, line string, res NodeResult, stage acpDriveStage, outputs *acpOutputBuffer, mcpServers []map[string]any) (NodeResult, acpDriveStage, error) {
	rpc, ok := decodeACPRPC(line)
	if !ok {
		if len(opts.Node.CommandOverride) != 0 {
			outputs.WriteRaw(line)
			outputs.WriteRaw("\n")
		}
		return res, stage, nil
	}
	if rpc.Error != nil {
		return handleACPRPCError(conn, opts, rpc, res, stage, mcpServers)
	}
	if rpc.Method == "session/update" {
		appendACPText(outputs, rpc.Params, res.ACPSessionID)
	}
	if rpc.Method == "session/request_input" {
		res.State = string(StateWaiting)
		return res, acpStageDone, nil
	}
	if rpc.Method == "session/request_permission" {
		return handleACPPermissionRequest(conn, opts, rpc, res, stage)
	}
	return advanceACPStage(conn, opts, string(rpc.ID), rpc.Result, res, stage, mcpServers)
}

func handleACPRPCError(conn io.Writer, opts RemoteACPOptions, rpc acpRPCMsg, res NodeResult, stage acpDriveStage, mcpServers []map[string]any) (NodeResult, acpDriveStage, error) {
	id := strings.Trim(string(rpc.ID), " \"")
	if id != "" && id != "null" && id != fmt.Sprint(stage.requestID()) {
		return res, stage, nil
	}
	if stage == acpStageAwaitLoad {
		// session/load 失败时平滑降级为 session/new，避免旧会话过期或不可加载导致整次 Run 失败。
		return res, acpStageAwaitSession, sendACPSessionNew(conn, opts, mcpServers)
	}
	return res, acpStageDone, fmt.Errorf("ACP %s rejected (%d): %s", stage.method(), rpc.Error.Code, sanitizeNodeOutputText(opts.Sanitize, rpc.Error.Message))
}

func advanceACPStage(conn io.Writer, opts RemoteACPOptions, rawID string, result json.RawMessage, res NodeResult, stage acpDriveStage, mcpServers []map[string]any) (NodeResult, acpDriveStage, error) {
	idStr := strings.Trim(rawID, " \"")
	switch {
	case stage == acpStageAwaitInit && idStr == fmt.Sprintf("%d", acpInitRequestID):
		return advanceAfterACPInit(conn, opts, result, res, mcpServers)
	case stage == acpStageAwaitLoad && idStr == fmt.Sprint(acpSessionLoadRequestID):
		return sendACPPromptForSession(conn, opts, acp.SessionId(strings.TrimSpace(opts.ACPSessionID)), res)
	case stage == acpStageAwaitSession && idStr == fmt.Sprint(acpSessionNewRequestID):
		return startACPPrompt(conn, opts, result, res)
	case stage == acpStageAwaitPrompt && idStr == fmt.Sprintf("%d", acpPromptRequestID):
		return res, acpStageDone, acpPromptOutcome(result)
	default:
		return res, stage, nil
	}
}

func advanceAfterACPInit(conn io.Writer, opts RemoteACPOptions, result json.RawMessage, res NodeResult, mcpServers []map[string]any) (NodeResult, acpDriveStage, error) {
	var response acp.InitializeResponse
	if err := json.Unmarshal(result, &response); err != nil || response.ProtocolVersion != 1 {
		return res, acpStageDone, errors.New("invalid ACP initialize result")
	}
	if strings.TrimSpace(opts.ACPSessionID) != "" && response.AgentCapabilities.LoadSession {
		return res, acpStageAwaitLoad, sendACPSessionLoad(conn, opts, mcpServers)
	}
	return res, acpStageAwaitSession, sendACPSessionNew(conn, opts, mcpServers)
}

func sendACPSessionLoad(conn io.Writer, opts RemoteACPOptions, mcpServers []map[string]any) error {
	if mcpServers == nil {
		mcpServers = []map[string]any{}
	}
	return sendJSONLine(conn, map[string]any{
		"jsonrpc": "2.0",
		"id":      acpSessionLoadRequestID,
		"method":  "session/load",
		"params": map[string]any{
			"sessionId":  strings.TrimSpace(opts.ACPSessionID),
			"cwd":        firstNonEmpty(opts.Node.WorkDir, "/workspace/repo"),
			"mcpServers": mcpServers,
		},
	})
}

func sendACPSessionNew(conn io.Writer, opts RemoteACPOptions, mcpServers []map[string]any) error {
	if mcpServers == nil {
		mcpServers = []map[string]any{}
	}
	return sendJSONLine(conn, map[string]any{
		"jsonrpc": "2.0",
		"id":      acpSessionNewRequestID,
		"method":  "session/new",
		"params": map[string]any{
			"cwd":        firstNonEmpty(opts.Node.WorkDir, "/workspace/repo"),
			"mcpServers": mcpServers,
		},
	})
}

func startACPPrompt(conn io.Writer, opts RemoteACPOptions, result json.RawMessage, res NodeResult) (NodeResult, acpDriveStage, error) {
	var session acp.NewSessionResponse
	if err := json.Unmarshal(result, &session); err != nil || session.SessionId == "" {
		return res, acpStageDone, errors.New("invalid ACP session/new result")
	}
	return sendACPPromptForSession(conn, opts, session.SessionId, res)
}

func sendACPPromptForSession(conn io.Writer, opts RemoteACPOptions, sessionID acp.SessionId, res NodeResult) (NodeResult, acpDriveStage, error) {
	res.ACPSessionID = string(sessionID)
	err := sendJSONLine(conn, map[string]any{
		"jsonrpc": "2.0", "id": acpPromptRequestID, "method": "session/prompt",
		"params": acp.PromptRequest{SessionId: sessionID, Prompt: []acp.ContentBlock{acp.TextBlock(opts.Node.Prompt)}},
	})
	if err == nil && opts.OnSession != nil {
		opts.OnSession(res.ACPSessionID)
	}
	return res, acpStageAwaitPrompt, err
}

func sendJSONLine(w io.Writer, msg any) error {
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	_, err = w.Write(append(raw, '\n'))
	return err
}

func unwrapShimLine(raw string) shimOutbound {
	var frame shimOutbound
	if err := json.Unmarshal([]byte(raw), &frame); err != nil || (frame.FrameID == 0 && frame.Control == "") {
		return shimOutbound{Stream: "stdout", Line: raw}
	}
	if frame.Stream == "" {
		frame.Stream = "stdout"
	}
	return frame
}

func selectorForConn(conn *e2bclient.ACPStdioConn, opts RemoteACPOptions) e2bclient.ProcessSelector {
	if conn != nil && conn.PID() > 0 {
		return e2bclient.ProcessSelector{PID: conn.PID()}
	}
	return e2bclient.ProcessSelector{Tag: tagForOpts(opts)}
}

func tagForOpts(opts RemoteACPOptions) string {
	return fmt.Sprintf("%s-%s-%d", opts.RunID, opts.Node.ID, opts.Attempt)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
