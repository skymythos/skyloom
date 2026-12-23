package codemode

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed runtime.mjs
var runtimeSource string

// Runner 使用固定 Node 命令和宿主预算，不继承生成代码指定的环境或命令行。
type Runner struct {
	Budget Budget
}

func (r Runner) Execute(ctx context.Context, request Request, tools Tools) (result Result, err error) {
	budget := r.Budget
	if budget == (Budget{}) {
		budget = DefaultBudget()
	}
	if err = validate(request, tools, budget); err != nil {
		return Result{}, err
	}
	ctx, span := startProgram(ctx, request)
	defer func() { endProgram(span, result, err) }()
	return r.execute(ctx, request, tools, budget)
}

func (r Runner) execute(ctx context.Context, request Request, tools Tools, budget Budget) (Result, error) {
	result := Result{Status: "failed", SourceCode: request.Code, SourceDigest: Digest(request.Code), StartedAt: time.Now().UTC()}
	runCtx, cancel := context.WithTimeout(ctx, budget.Timeout)
	defer cancel()
	if runCtx.Err() != nil {
		return canceled(result, runCtx), nil
	}
	dir, err := os.MkdirTemp("", "fusion-diagnostic-code-*")
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err = os.WriteFile(filepath.Join(dir, "bootstrap.mjs"), []byte(runtimeSource), 0600); err != nil {
		return Result{}, err
	}
	pipes, err := openPipes()
	if err != nil {
		return Result{}, err
	}
	defer pipes.close()
	command := r.command(runCtx, dir, pipes)
	input, err := startup(request, tools, budget)
	if err != nil {
		return Result{}, err
	}
	command.Stdin = input
	if err = command.Start(); err != nil {
		return Result{}, err
	}
	return collectProcess(ctx, runCtx, cancel, command, pipes, result, tools, budget), nil
}

func collectProcess(ctx, runCtx context.Context, cancel context.CancelFunc, command *exec.Cmd, pipes *processPipes, result Result, tools Tools, budget Budget) Result {
	pipes.closeChildEnds()
	stop := context.AfterFunc(runCtx, func() { pipes.closeHostEnds() })
	calls := make(chan bridgeResult, 1)
	go func() { calls <- serveQueries(runCtx, pipes.requests, pipes.responses, tools, budget) }()
	terminal, readErr := readTerminal(pipes.terminal, budget)
	waitErr := command.Wait()
	// 正常退出先停止取消收尾，让查询读取器接收子进程的 EOF 后再关宿主句柄。
	stop()
	runErr := runCtx.Err()
	cancel()
	bridge := <-calls
	pipes.closeHostEnds()
	result.Calls = bridge.calls
	result.FinishedAt = time.Now().UTC()
	if ctx.Err() != nil {
		return canceled(result, ctx)
	}
	if runErr == context.DeadlineExceeded {
		result.Status, result.ErrorCode = "canceled", "timeout"
		return result
	}
	if readErr != nil {
		result.ErrorCode = "protocol_failed"
		return result
	}
	result.RuntimeVersion = terminal.RuntimeVersion
	result.CompiledCode, result.CompiledDigest = terminal.CompiledCode, Digest(terminal.CompiledCode)
	if bridge.code != "" {
		result.ErrorCode = bridge.code
		return result
	}
	return finish(result, terminal, waitErr, budget)
}

var (
	nodeBinaryMu    sync.Mutex
	nodeBinaryCache = map[string]string{}
)

func resolveNodeBinary(ctx context.Context) string {
	lookedUp, err := exec.LookPath("node")
	if err != nil {
		return "node"
	}
	cacheKey := os.Getenv("PATH") + "\x00" + lookedUp
	nodeBinaryMu.Lock()
	if cached, ok := nodeBinaryCache[cacheKey]; ok {
		nodeBinaryMu.Unlock()
		return cached
	}
	nodeBinaryMu.Unlock()

	resolved := resolveNodeBinaryFrom(ctx, lookedUp)
	nodeBinaryMu.Lock()
	nodeBinaryCache[cacheKey] = resolved
	nodeBinaryMu.Unlock()
	return resolved
}

func resolveNodeBinaryFrom(ctx context.Context, lookedUp string) string {
	lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	// #nosec G204 -- lookedUp 来自宿主 PATH 的 exec.LookPath，仅解析 shim 到真实 Node 可执行文件路径。
	out, err := exec.CommandContext(lookupCtx, lookedUp, "-p", "process.execPath").Output()
	if err != nil {
		return lookedUp
	}
	resolved := strings.TrimSpace(string(out))
	if resolved == "" || !filepath.IsAbs(resolved) {
		return lookedUp
	}
	info, statErr := os.Stat(resolved)
	if statErr != nil || info.IsDir() {
		return lookedUp
	}
	return resolved
}

func (r Runner) command(ctx context.Context, dir string, pipes *processPipes) *exec.Cmd {
	// #nosec G204 -- resolveNodeBinary 返回宿主 PATH 中验证过的真实 Node 路径，参数与工作环境固定受限。
	command := exec.CommandContext(ctx, resolveNodeBinary(ctx), "--permission", "--disable-proto=throw",
		"--disallow-code-generation-from-strings", "--no-addons", "--disable-sigusr1",
		"--max-old-space-size=64", "--allow-fs-read=./bootstrap.mjs", "bootstrap.mjs")
	command.Dir, command.Env = dir, []string{"LANG=C.UTF-8", "TZ=UTC", "NODE_NO_WARNINGS=1"}
	command.Stdout, command.Stderr = io.Discard, io.Discard
	command.ExtraFiles = []*os.File{pipes.childRequests, pipes.childResponses, pipes.childTerminal}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = time.Second
	return command
}

func startup(request Request, tools Tools, budget Budget) (io.Reader, error) {
	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, name)
	}
	sort.Strings(names)
	encoded, err := json.Marshal(struct {
		Code           string          `json:"code"`
		Input          json.RawMessage `json:"input"`
		Tools          []string        `json:"tools"`
		MaxCalls       int             `json:"maxCalls"`
		MaxInputBytes  int             `json:"maxInputBytes"`
		MaxOutputBytes int             `json:"maxOutputBytes"`
	}{request.Code, request.Input, names, budget.MaxCalls, budget.MaxInputBytes, budget.MaxOutputBytes})
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(append(encoded, '\n')), nil
}

func canceled(result Result, ctx context.Context) Result {
	result.Status, result.ErrorCode = "canceled", "canceled"
	if ctx.Err() == context.DeadlineExceeded {
		result.ErrorCode = "timeout"
	}
	result.FinishedAt = time.Now().UTC()
	return result
}

func finish(result Result, terminal terminalResult, waitErr error, budget Budget) Result {
	if terminal.Status == "completed" && waitErr == nil && json.Valid(terminal.Result) && len(terminal.Result) <= budget.MaxResultBytes {
		result.Status, result.Value = "completed", terminal.Result
		return result
	}
	result.ErrorCode = publicError(terminal.ErrorCode)
	if len(terminal.Result) > budget.MaxResultBytes {
		result.ErrorCode = "output_limit"
	}
	return result
}
