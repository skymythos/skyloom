package agentsession

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

var _ sandboxdiagnostic.Executor = (*Manager)(nil)

// Diagnose 在权威解析的目标目录运行独立只读 Agent，不读取或保存父原生会话。
// 旧代次、无目录及无兼容执行器均在启动前失败；取消与返回前回收进程及临时 home。
func (m *Manager) Diagnose(ctx context.Context, request sandboxdiagnostic.Request) (report sandboxdiagnostic.Report, err error) {
	ctx, finishSpan := startDiagnosticSpan(ctx, request)
	defer func() { finishSpan(report.Status, err) }()
	report = sandboxdiagnostic.Report{DelegationID: request.DelegationID, ContextID: request.ContextID, Target: request.Target, Status: "failed"}
	input, cwd, err := m.prepareDiagnostic(ctx, request)
	if err != nil {
		return report, err
	}
	ctx, finishAttempt, err := m.beginSidecarAttempt(ctx, input.WorkspaceID, input.ConversationID)
	if err != nil {
		return report, err
	}
	var cleanupFailure error
	defer func() { finishAttempt(cleanupFailure) }()
	servers, closeCodeMode, err := m.prepareDiagnosticCodeMode(ctx, request, input, cwd)
	if err != nil {
		return report, err
	}
	defer closeCodeMode()
	if len(servers) > 0 {
		input.Prompt = strings.Replace(input.Prompt, "诊断参考 JSON：", redactDiagnosticText(diagnosticCodePrompt(request.Queries, request.Methods...), diagnosticSecrets(request))+"\n\n诊断参考 JSON：", 1)
	}
	if err := m.reserveDiagnostic(ctx); err != nil {
		return report, err
	}
	rt, root, err := m.startEphemeral(ctx, input, cwd, servers...)
	if err != nil {
		return report, diagnosticFailure(ctx, "diagnostic native session unavailable")
	}
	defer func() {
		killProcessGroup(rt.command)
		<-rt.exited
		m.releaseSidecar(rt.command)
		if cleanupErr := m.removeSidecarRoot(root); cleanupErr != nil {
			cleanupFailure = errors.New("diagnostic temporary home cleanup failed")
			err = errors.Join(err, cleanupFailure)
		}
		if err != nil {
			report.Status = "failed"
			if ctx.Err() != nil {
				report.Status = "canceled"
			}
		}
	}()
	if m.cfg.Activity != nil {
		defer m.cfg.Activity.Begin()()
	}
	text, err := m.runDiagnostic(ctx, rt, input, diagnosticSecrets(request))
	if err != nil {
		return report, err
	}
	report.Status, report.Text = "completed", text
	report.Limitations = []string{"仅通过本次授权的只读工具取证；未执行修复、重试或再次委托。"}
	if len(servers) > 0 {
		report.Limitations = append(report.Limitations, diagnosticCodeScope(request)...)
	} else {
		report.Limitations = append(report.Limitations, "未通过控制面查询验证资源调度、租约或外部服务状态；相关结论应视为未知。")
	}
	return report, nil
}

func (m *Manager) prepareDiagnostic(ctx context.Context, request sandboxdiagnostic.Request) (agentbotv1.SidecarRunRequest, string, error) {
	var input agentbotv1.SidecarRunRequest
	if err := ctx.Err(); err != nil {
		return input, "", err
	}
	if request.Target.Generation != m.cfg.Generation || !m.diagnosticOwnerMatches(request.Target) {
		return input, "", errors.New("diagnostic target identity or generation mismatch")
	}
	model, err := validateDiagnosticInput(request)
	if err != nil {
		return input, "", err
	}
	prompt, err := diagnosticPrompt(request)
	if err != nil {
		return input, "", err
	}
	runtimeID, err := m.diagnosticRuntime(model)
	if err != nil {
		return input, "", err
	}
	cwd, err := m.diagnosticDirectory(ctx, request.Target)
	if err != nil {
		return input, "", err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return input, "", errors.New("diagnostic session identity unavailable")
	}
	// 临时目录使用独立随机身份，不能与同目标的普通侧聊或并发诊断重叠。
	input = agentbotv1.SidecarRunRequest{WorkspaceID: request.Target.WorkspaceID, ConversationID: "diagnostic-" + request.Target.Kind + "-" + request.Target.ID,
		RequestID: hex.EncodeToString(nonce[:]), RuntimeID: runtimeID, RuntimeGeneration: request.Target.Generation, Model: model, Prompt: redactDiagnosticText(prompt, diagnosticSecrets(request))}
	return input, cwd, nil
}

func (m *Manager) diagnosticOwnerMatches(target sandboxdiagnostic.Target) bool {
	switch target.Kind {
	case "development", "project":
		return target.OwnerID == m.cfg.OwnerID
	case "task", "automation":
		// Task/Run 的归属由专属 resolver 核对，不能把会话 Manager 的存储命名误作用户身份。
		return true
	default:
		return false
	}
}

func validateDiagnosticInput(request sandboxdiagnostic.Request) (agentbotv1.Model, error) {
	if request.Model == nil || strings.TrimSpace(request.UserID) == "" || strings.TrimSpace(request.Question) == "" || len(request.Question) > 64<<10 {
		return agentbotv1.Model{}, errors.New("diagnostic model, caller and question required")
	}
	model := diagnosticModel(*request.Model)
	if err := validateModel(model); err != nil {
		return agentbotv1.Model{}, errors.New("invalid diagnostic model")
	}
	return model, nil
}

func diagnosticModel(model sandboxdiagnostic.Model) agentbotv1.Model {
	return agentbotv1.Model{Protocol: model.Protocol, BaseURL: model.BaseURL, APIKey: model.APIKey,
		ModelID: model.ModelID, ProviderID: model.ProviderID, Capabilities: modelv1.Capabilities{ContextWindowTokens: model.ContextWindowTokens, MaxOutputTokens: model.MaxOutputTokens}}
}

func (m *Manager) diagnosticRuntime(model agentbotv1.Model) (string, error) {
	compatible := func(id string) bool {
		argv := m.cfg.Commands[id]
		if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
			return false
		}
		if _, err := exec.LookPath(argv[0]); err != nil {
			return false
		}
		return m.native.SupportsReadOnlyDiagnostic(id, model.Protocol, argv, m.cfg.NativeCommands[id])
	}
	if compatible(m.cfg.DiagnosticRuntimeID) {
		return m.cfg.DiagnosticRuntimeID, nil
	}
	for _, runtime := range agentruntime.Catalog() {
		if compatible(runtime.RuntimeID) {
			return runtime.RuntimeID, nil
		}
	}
	for _, runtime := range agentruntime.All() {
		if compatible(runtime.RuntimeID) {
			return runtime.RuntimeID, nil
		}
	}
	return "", errors.New("compatible diagnostic runtime unavailable")
}

func (m *Manager) diagnosticDirectory(ctx context.Context, target sandboxdiagnostic.Target) (string, error) {
	if m.cfg.ResolveDiagnosticDirectory == nil {
		return "", errors.New("diagnostic directory resolver unavailable")
	}
	cwd, err := m.cfg.ResolveDiagnosticDirectory(ctx, target)
	if err != nil {
		// resolver 的存储错误可能带原始凭据或路径，只保留取消与安全的失败分类。
		return "", diagnosticFailure(ctx, "diagnostic target directory unavailable")
	}
	if !filepath.IsAbs(cwd) || filepath.Clean(cwd) != cwd {
		return "", errors.New("invalid diagnostic target directory")
	}
	info, err := os.Lstat(cwd)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("diagnostic target directory unavailable")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return cwd, nil
}

func (m *Manager) reserveDiagnostic(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("agent session manager is closed")
	}
	if len(m.sidecars)+m.sidecarStarting >= m.cfg.MaxSidecarSessions {
		return errors.New("diagnostic session capacity unavailable")
	}
	m.sidecarStarting++
	return nil
}

func diagnosticFailure(ctx context.Context, message string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.New(message)
}

func (m *Manager) selectDiagnosticConfiguration(ctx context.Context, rt *runtime, input agentbotv1.SidecarRunRequest) error {
	if err := rt.session.SelectModel(ctx, input.Model.ModelID, true); err != nil {
		return diagnosticFailure(ctx, "diagnostic frozen model unavailable")
	}
	if err := m.selectActionMode(ctx, rt, "confirm_each"); err != nil {
		return diagnosticFailure(ctx, "diagnostic read-only mode unavailable")
	}
	if agentruntime.SupportsWorkMode(input.RuntimeID, "plan") && m.selectWorkMode(ctx, rt, "plan") != nil {
		return diagnosticFailure(ctx, "diagnostic read-only mode unavailable")
	}
	return nil
}

func (m *Manager) runDiagnostic(ctx context.Context, rt *runtime, input agentbotv1.SidecarRunRequest, secrets []string) (string, error) {
	secrets = append(secrets, "Bearer "+input.Model.APIKey)
	active := &activeTurn{ctx: ctx, id: input.RequestID, actionMode: "deny", workMode: "plan", sessionEmitted: true, secrets: secrets}
	active.emit = func(event agentbotv1.Event) error {
		if event.Kind == "message" && active.message.Len()+len(event.Text) > 256<<10 {
			return errors.New("diagnostic report exceeds limit")
		}
		return nil
	}
	rt.activeMu.Lock()
	rt.current = active
	rt.activeMu.Unlock()
	defer func() { rt.activeMu.Lock(); rt.current = nil; rt.activeMu.Unlock() }()
	if err := m.selectDiagnosticConfiguration(ctx, rt, input); err != nil {
		return "", err
	}
	result, err := rt.session.Prompt(ctx, input.Prompt)
	if err != nil || ctx.Err() != nil || result.Cancelled {
		cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 75*time.Millisecond)
		_ = rt.session.Cancel(cancelCtx)
		cancel()
		return "", diagnosticFailure(ctx, "diagnostic native turn did not complete")
	}
	if result.Failure != nil || !result.Completed {
		return "", errors.New("diagnostic native turn did not complete")
	}
	if err := active.emitEvent(agentbotv1.Event{Kind: "completed"}); err != nil {
		return "", errors.New("diagnostic report unavailable")
	}
	active.mu.Lock()
	defer active.mu.Unlock()
	return redactDiagnosticText(active.message.String(), secrets), nil
}
