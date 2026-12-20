package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

const diagnosticExecuteTool = "diagnostic_execute__v1"

var diagnosticCodeLimitations = []string{
	"执行代码与终态分别等待控制面持久受理确认；执行成功不等于经验学习有效或公开发布。",
	"执行记录持久受理不代表经验学习已经验证，也不自动发布源码或形成公开方法。",
}

type diagnosticCodeInput struct {
	MethodID string         `json:"methodId,omitempty" jsonschema:"选择本次可用的固定诊断方法；与 code 互斥"`
	Code     string         `json:"code,omitempty" jsonschema:"TypeScript ESM，导出 default async function(input, diagnostic)"`
	Input    map[string]any `json:"input" jsonschema:"传给程序的 JSON object"`
}

type diagnosticCodeReceipt struct {
	ExecutionID    string   `json:"executionId,omitempty"`
	Collected      bool     `json:"collected"`
	MethodID       string   `json:"methodId,omitempty"`
	MethodRevision string   `json:"methodRevision,omitempty"`
	Status         string   `json:"status"`
	Result         any      `json:"result,omitempty"`
	ErrorCode      string   `json:"errorCode,omitempty"`
	SourceDigest   string   `json:"sourceDigest,omitempty"`
	CompiledDigest string   `json:"compiledDigest,omitempty"`
	Limitations    []string `json:"limitations"`
}

type diagnosticCodeExecutor struct {
	ctx         context.Context
	gate        chan struct{}
	attempts    int
	execute     func(context.Context, codemode.Request, *diagnosticFixedMethod) (string, codemode.Result, error)
	methods     map[string]*diagnosticFixedMethod
	redact      []string
	limitations []string
}

func (e *diagnosticCodeExecutor) call(ctx context.Context, input diagnosticCodeInput) diagnosticCodeReceipt {
	result := diagnosticCodeReceipt{Status: "failed", Limitations: e.limitations}
	select {
	case e.gate <- struct{}{}:
		defer func() { <-e.gate }()
	case <-ctx.Done():
		result.ErrorCode = "canceled"
		return result
	case <-e.ctx.Done():
		result.ErrorCode = "canceled"
		return result
	}
	if ctx.Err() != nil || e.ctx.Err() != nil {
		result.ErrorCode = "canceled"
		return result
	}
	if e.attempts >= 3 {
		result.ErrorCode = "execution_limit"
		return result
	}
	e.attempts++
	if input.Input == nil {
		result.ErrorCode = "invalid_request"
		return result
	}
	raw, err := json.Marshal(input.Input)
	if err != nil {
		result.ErrorCode = "invalid_request"
		return result
	}
	request, method, err := e.program(input, raw)
	if err != nil {
		result.ErrorCode = "invalid_request"
		return result
	}
	callCtx, cancel := diagnosticExecutionContext(ctx, e.ctx)
	defer cancel()
	return e.run(callCtx, request, method)
}

func diagnosticExecutionContext(ctx, session context.Context) (context.Context, context.CancelFunc) {
	callCtx, cancel := context.WithCancel(diagnosticExecutionParent(ctx, session))
	stop := context.AfterFunc(session, cancel)
	return callCtx, func() { stop(); cancel() }
}

func (e *diagnosticCodeExecutor) run(ctx context.Context, request codemode.Request, method *diagnosticFixedMethod) diagnosticCodeReceipt {
	id, execution, err := e.execute(ctx, request, method)
	result := diagnosticCodeReceipt{ExecutionID: id, Collected: execution.Collected, Status: execution.Status, ErrorCode: execution.ErrorCode,
		SourceDigest: execution.SourceDigest, CompiledDigest: execution.CompiledDigest, Limitations: e.limitations}
	if method != nil {
		result.MethodID, result.MethodRevision = method.script.ID, method.script.Revision
	}
	if ctx.Err() != nil || e.ctx.Err() != nil {
		result.Status, result.ErrorCode = "canceled", "canceled"
		return result
	}
	if err != nil {
		result.Status, result.ErrorCode = "failed", "execution_failed"
		if errors.Is(err, codemode.ErrAcknowledgmentPending) {
			result.ErrorCode = "collection_unavailable"
		}
		return result
	}
	var value any
	if len(execution.Value) > 0 && json.Unmarshal(execution.Value, &value) == nil {
		result.Result = redactDiagnosticValue(value, e.redact)
	}
	return result
}

func redactDiagnosticValue(value any, secrets []string) any {
	return redactDiagnosticBoundedValue(value, secrets, false)
}

func redactDiagnosticBoundedValue(value any, secrets []string, truncated bool) any {
	switch v := value.(type) {
	case string:
		if truncated {
			v = trimTruncatedSecretPrefix(v, secrets)
		}
		return redact(v, secrets)
	case []any:
		for i, item := range v {
			v[i] = redactDiagnosticBoundedValue(item, secrets, truncated)
		}
	case map[string]any:
		if v["truncated"] == true {
			truncated = true
		}
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[redact(key, secrets)] = redactDiagnosticBoundedValue(item, secrets, truncated && diagnosticContentField(key))
		}
		return out
	}
	return value
}

func diagnosticContentField(key string) bool {
	switch key {
	case "text", "content", "message", "body", "data", "items", "lines", "stdout", "stderr":
		return true
	default:
		return false
	}
}

func (m *Manager) prepareDiagnosticCodeMode(ctx context.Context, request sandboxdiagnostic.Request, input native.SidecarRunRequest, cwd string) ([]native.MCPServer, func(), error) {
	if m.cfg.DisableDiagnosticCodeMode {
		return nil, func() {}, nil
	}
	journal, err := codemode.NewJournal(filepath.Join(m.cfg.Root, "diagnostic-executions"))
	if err != nil {
		return nil, nil, errors.New("diagnostic code journal unavailable")
	}
	if err := journal.Prune(time.Now().Add(-7 * 24 * time.Hour)); err != nil {
		_ = journal.Close()
		return nil, nil, errors.New("diagnostic code journal retention unavailable")
	}
	journal.RequireACK = true
	secrets := diagnosticSecrets(request)
	journal.Redact = func(text string) string { return redactDiagnosticText(text, secrets) }
	tools, closeTools, err := diagnosticCodeTools(ctx, request, cwd, append(append([]string{}, secrets...), cwd, m.cfg.Root))
	if err != nil {
		_ = journal.Close()
		return nil, nil, errors.New("diagnostic file queries unavailable")
	}
	methods, err := prepareDiagnosticMethods(request.Methods, tools, secrets)
	if err != nil {
		closeTools()
		_ = journal.Close()
		return nil, nil, err
	}
	executor := &diagnosticCodeExecutor{ctx: ctx, gate: make(chan struct{}, 1), methods: methods, redact: append(secrets, cwd, m.cfg.Root), limitations: diagnosticCodeScope(request),
		execute: func(callCtx context.Context, program codemode.Request, method *diagnosticFixedMethod) (string, codemode.Result, error) {
			boundTools := tools
			if method != nil {
				boundTools = method.tools
			}
			return journal.Execute(callCtx, diagnosticCodeMethodIdentity(request, input.RequestID, method, boundTools), codemode.Runner{}, program, boundTools)
		}}
	server, closeServer, err := startDiagnosticCodeMCP(ctx, executor)
	if err != nil {
		closeTools()
		_ = journal.Close()
		return nil, nil, errors.New("diagnostic code tool unavailable")
	}
	var once sync.Once
	cleanup := func() { once.Do(func() { closeServer(); closeTools(); _ = journal.Close() }) }
	return []native.MCPServer{server}, cleanup, nil
}

func diagnosticCodeMethodIdentity(request sandboxdiagnostic.Request, sessionID string, method *diagnosticFixedMethod, tools codemode.Tools) string {
	identity := diagnosticArtifactIdentity{
		DelegationID: request.DelegationID, ContextID: request.ContextID, UserID: request.UserID,
		SessionID: sessionID, Target: request.Target, Origin: request.Origin,
		InputSchema: json.RawMessage(`{"type":"object"}`), RequiredTools: append([]string{}, slices.Sorted(maps.Keys(tools))...),
	}
	if method != nil {
		identity.InputSchema = method.script.InputSchema
		identity.RequiredTools = append([]string{}, method.script.RequiredTools...)
		identity.MethodID, identity.MethodRevision, identity.MethodSourceDigest = method.script.ID, method.script.Revision, method.script.SourceDigest
	}
	raw, _ := json.Marshal(identity)
	return string(raw)
}
