package agentsession

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

const maxThreadPasses = 3

const threadLoopInstructions = `Thread 自检合同：交付前对照当前目标、授权与验收要求检查真实产物和验证结果。仍有可在现有授权内自主完成的验证或纠错时选择 continue；目标已经完成才选择 complete；需要人决定、补充输入或新增授权时选择 blocked，并在 Summary 中写明问题。不得盲目重放失败或结果未知的副作用，不得扩大权限、重建任务来重置预算。complete 仅表示本次 Thread 执行自检完成，不代表主 Agent 验收、合入或发布。完整分析与证据留在当前 Thread；最终回答以独立的“## Summary”段落开头，用 1～3 个简短要点写结论、验证边界及阻塞，总计不超过 400 个字符，需要展开时另起“## Details”。在回答末尾额外输出唯一、独立且不在代码块内的控制段，段落只能包含如下三种值之一，之后不得有其他内容：
## Task status
continue
（或 complete、blocked；不要输出本行说明）。缺失或畸形的控制段不会触发自动继续。本次执行最多 3 个 pass，共用当前 Turn 的原有超时、模型、审批与权限，即使环境重启从检查点恢复也不会重置或超出 3 个 pass 预算。`

const threadLoopInstructionsWithWait = threadLoopInstructions + `
若已委派成员且只需等待异步回执完成，在末尾输出：
## Task status
wait_members
（无待等成员时禁止输出 wait_members；系统会在成员回执就绪后自动续跑当前 Thread）。`

func threadWaitEnabled(input native.RunRequest, cfg Config) bool {
	return input.MemberWaitEnabled && cfg.PrepareThreadMemberWait != nil
}

func threadPassesEnabled(input native.RunRequest) bool {
	return input.ThreadExecution && input.MemberID == "" && !input.ProjectCoordinator && input.WorkMode != "plan"
}

// completeThreadPrompt 只在同一原生 Session 内响应明确的 continue；异常从不重试。
// 例如 continue → complete 执行两次 Prompt，仅发一次终态；第三次仍 continue 则失败，
// 不重建 root，也不重置 ctx、审批或模型。每次原始 Usage 单独留存，不能假设可相加。
func (m *Manager) completeThreadPrompt(ctx context.Context, state *nativeRunState, at *activeTurn, prompt string, emit func(native.Event) error) {
	at.mu.Lock()
	at.threadControlText = new(strings.Builder)
	at.mu.Unlock()
	defer func() {
		at.mu.Lock()
		at.threadControlText = nil
		at.mu.Unlock()
	}()
	startPass := 1
	if state.input.ThreadPassResume != nil {
		startPass = state.input.ThreadPassResume.StartPass
		if err := emit(native.Event{Kind: "message", Text: "\n\n"}); err != nil {
			return
		}
		prompt = threadPassResumePrompt(startPass, maxThreadPasses, prompt)
	} else {
		instructions := threadLoopInstructions
		if threadWaitEnabled(state.input, m.cfg) {
			instructions = threadLoopInstructionsWithWait
		}
		prompt += "\n\n" + instructions
	}
	for pass := startPass; pass <= maxThreadPasses; pass++ {
		if ctx.Err() != nil {
			m.finishThreadIncomplete(ctx, state, emit, "cancelled", "Thread 执行已取消或超时，未自动继续。")
			return
		}
		result, err := state.runtime.session.Prompt(ctx, systemskills.CodeDeliveryInstructions+"\n\n"+prompt)
		if err != nil {
			m.failNativePrompt(ctx, state, err, emit)
			return
		}
		taskStatus := resolvedThreadTaskStatus(ctx, at, result, threadWaitEnabled(state.input, m.cfg))
		// 边界先冲刷展示正文；控制状态独立解析当前 pass 原文，避免脱敏改写语义。
		if err := emit(threadPassEvent(pass, state.runtime.sessionID, taskStatus, result)); err != nil {
			return
		}
		if !m.continueThreadPass(ctx, state, at, result, pass, emit) {
			return
		}
		// 旧正文仍在持久 message 事件中；最终交付快照只取最后一个 pass，避免
		// 第一次的未完成 Summary 冒充最后交付。其余 activeTurn 状态保持不变。
		at.mu.Lock()
		at.message.Reset()
		at.content = chatcontent.Composer{}
		at.threadControlText.Reset()
		at.mu.Unlock()
		if err := emit(native.Event{Kind: "message", Text: "\n\n"}); err != nil {
			return
		}
		prompt = fmt.Sprintf("继续当前 Thread 的第 %d/%d 个 pass：你刚才明确选择 continue。根据现有执行证据完成剩余验证或纠错；不要重放已完成或结果未知的副作用。沿用原目标、权限、审批和模型；需要人决定时 blocked。再次按自检合同输出 Summary/Details 与最终 Task status 控制段。", pass+1, maxThreadPasses)
	}
}

func threadPassResumePrompt(pass, maxPasses int, originalPrompt string) string {
	return fmt.Sprintf(
		"恢复执行当前 Thread 的第 %d/%d 个 pass：上一次执行在第 %d 个 pass 结束选择 continue 后因运行环境重启而中断，现已恢复同一原生会话。继续前必须先通过只读检查（例如 `git status`、`git diff`、检查磁盘文件与已有构建/测试产物）核实当前工作区真实状态，确认上一轮已完成的修改与验证结果后再继续剩余工作；严禁盲目重放结果未知的非幂等外部副作用。原任务目标：%s\n\n%s",
		pass, maxPasses, pass-1, strings.TrimSpace(originalPrompt), threadLoopInstructions,
	)
}

func resolvedThreadTaskStatus(ctx context.Context, at *activeTurn, result port.Result, allowWait bool) string {
	if _, stopped := threadPassFailure(ctx, result); stopped {
		return ""
	}
	status, waiting := threadPassSnapshot(at, allowWait)
	if waiting || result.Planning {
		return "blocked"
	}
	return status
}

// threadPassEvent 保留 ACP 原始返回事实；其 Usage 字段在 SDK 中同时描述 turn 与
// across-all-turns，未证明适配器一致前不加总，也不把最后一个 pass 冒充 Turn 总量。
func threadPassEvent(pass int, nativeSessionID, taskStatus string, result port.Result) native.Event {
	data, _ := json.Marshal(struct {
		Pass            int             `json:"pass"`
		MaxPasses       int             `json:"maxPasses"`
		NativeSessionID string          `json:"nativeSessionId,omitempty"`
		TaskStatus      string          `json:"taskStatus,omitempty"`
		StopReason      string          `json:"stopReason"`
		Usage           json.RawMessage `json:"usage,omitempty"`
		UsageScope      string          `json:"usageScope"`
	}{pass, maxThreadPasses, nativeSessionID, taskStatus, result.Status, result.RawUsage, "native_prompt_unverified"})
	return native.Event{Kind: "native_pass", Status: "returned", Data: data}
}

func (m *Manager) continueThreadPass(ctx context.Context, state *nativeRunState, at *activeTurn, result port.Result, pass int, emit func(native.Event) error) bool {
	if failure, stopped := threadPassFailure(ctx, result); stopped {
		m.finish(ctx, state.turn, "failed", emit, failure)
		return false
	}
	allowWait := threadWaitEnabled(state.input, m.cfg)
	status, waiting := threadPassSnapshot(at, allowWait)
	if waiting || result.Planning {
		m.finishThreadIncomplete(ctx, state, emit, "thread_blocked", "Thread 仍有未完成工具、待审批或处于计划模式，未自动继续。")
		return false
	}
	return m.dispatchThreadPassStatus(ctx, state, result, status, pass, allowWait, emit)
}

func (m *Manager) dispatchThreadPassStatus(ctx context.Context, state *nativeRunState, result port.Result, status string, pass int, allowWait bool, emit func(native.Event) error) bool {
	switch status {
	case "complete":
		m.finish(ctx, state.turn, "completed", emit, native.Event{Kind: "completed", Status: string(result.Status)})
	case "wait_members":
		if allowWait && m.yieldForMembers(ctx, state, result, pass, emit) {
			return false
		}
		return m.continueOrLimitPass(ctx, state, pass, emit, "未找到可等待的成员委派；请直接完成工作或说明阻塞。")
	case "continue":
		if allowWait && m.yieldForMembers(ctx, state, result, pass, emit) {
			return false
		}
		return m.continueOrLimitPass(ctx, state, pass, emit, "Thread 自检推进已达到 3 个 pass，任务仍未完成，需要关注。")
	case "blocked":
		m.finishThreadIncomplete(ctx, state, emit, "thread_blocked", "Thread 自检发现阻塞或需要输入，尚未完成；请查看当前 Thread 的 Summary 与执行证据。")
	default:
		m.finishThreadIncomplete(ctx, state, emit, "thread_status_invalid", "Thread 未提供有效的最终 Task status，无法确认完成，未自动继续。")
	}
	return false
}

func (m *Manager) continueOrLimitPass(ctx context.Context, state *nativeRunState, pass int, emit func(native.Event) error, limitMsg string) bool {
	if pass < maxThreadPasses {
		return true
	}
	m.finishThreadIncomplete(ctx, state, emit, "thread_pass_limit", limitMsg)
	return false
}

func (m *Manager) yieldForMembers(ctx context.Context, state *nativeRunState, result port.Result, pass int, emit func(native.Event) error) bool {
	wait, ok, err := m.cfg.PrepareThreadMemberWait(ctx, state.input.WorkspaceID, state.input.ConversationID, state.input.TurnID, state.runtime.sessionID, pass)
	if err != nil {
		m.finishThreadIncomplete(ctx, state, emit, "member_wait_failed", "持久化成员等待状态失败，未继续空转。")
		return true
	}
	if !ok {
		return false
	}
	data, _ := json.Marshal(wait)
	m.finish(ctx, state.turn, "yielded", emit, native.Event{Kind: "yielded", Status: string(result.Status), Data: data})
	return true
}

func threadPassFailure(ctx context.Context, result port.Result) (native.Event, bool) {
	if result.Failure != nil {
		return *result.Failure, true
	}
	if ctx.Err() != nil || result.Cancelled {
		return native.Event{Kind: "failed", ErrorCode: "cancelled", Text: "Thread 执行已取消或超时，未自动继续。"}, true
	}
	if !result.Completed {
		return native.Event{Kind: "failed", ErrorCode: "stop_reason", Text: "Thread 原生执行未正常结束，未自动继续。"}, true
	}
	return native.Event{}, false
}

func threadPassSnapshot(at *activeTurn, allowWait bool) (string, bool) {
	at.mu.Lock()
	defer at.mu.Unlock()
	waiting := len(at.permissions) != 0
	for _, status := range at.toolStatuses {
		if status != "completed" && status != "failed" {
			waiting = true
		}
	}
	if at.threadControlText == nil {
		return "", waiting
	}
	if allowWait {
		return threadTaskStatusWithWait(at.threadControlText.String()), waiting
	}
	return threadTaskStatus(at.threadControlText.String()), waiting
}

func (m *Manager) finishThreadIncomplete(ctx context.Context, state *nativeRunState, emit func(native.Event) error, code, text string) {
	m.finish(ctx, state.turn, "failed", emit, native.Event{Kind: "failed", ErrorCode: code, Text: text})
}

// threadTaskStatus 仅接受当前正文末尾的唯一独立控制段，代码样例不构成控制。
// “## Task status\ncontinue” → continue；缺失、重复、未闭合代码块或附加正文 → 空。
func threadTaskStatus(text string) string {
	return parseThreadTaskStatus(text, false)
}

func threadTaskStatusWithWait(text string) string {
	return parseThreadTaskStatus(text, true)
}

func parseThreadTaskStatus(text string, allowWait bool) string {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")), "\n")
	heading, closed := threadControlHeading(lines)
	if !closed || heading < 0 || heading != len(lines)-2 {
		return ""
	}
	switch lines[heading+1] {
	case "continue", "complete", "blocked":
		return lines[heading+1]
	case "wait_members":
		if allowWait {
			return "wait_members"
		}
		return ""
	default:
		return ""
	}
}

func threadControlHeading(lines []string) (int, bool) {
	heading, fence := -1, ""
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			fence = remainingThreadFence(fence, trimmed)
			continue
		}
		if fence = openingThreadFence(trimmed); fence != "" {
			continue
		}
		if line != "## Task status" {
			continue
		}
		if heading != -1 {
			return -1, false
		}
		heading = i
	}
	return heading, fence == ""
}

func openingThreadFence(line string) string {
	if !strings.HasPrefix(line, "```") && !strings.HasPrefix(line, "~~~") {
		return ""
	}
	return line[:len(line)-len(strings.TrimLeft(line, line[:1]))]
}

func remainingThreadFence(fence, line string) string {
	if len(line) >= len(fence) && strings.Trim(line, fence[:1]) == "" {
		return ""
	}
	return fence
}
