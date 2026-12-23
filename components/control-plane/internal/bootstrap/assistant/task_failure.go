package assistant

import (
	"regexp"
	"strings"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

var assistantProcessExit = regexp.MustCompile(`\bprocess exited with code ([0-9]{1,3})\b`)
var assistantACPPhase = regexp.MustCompile(`\bphase=(validate-cwd|settings|prepare-query)\b`)

// assistantTaskFailure 从不可信错误中只提取固定词汇和受限数字。
// 例如 Claude Code exit 1 + bridge EOF + session/create -> 启动阶段的进程退出证据；
// 未匹配的错误不回传正文，未知根因保持未知，避免泄露凭据或执行日志中的指令。
func assistantTaskFailure(raw string) *workspaceagent.AssistantTaskFailure {
	failure := &workspaceagent.AssistantTaskFailure{
		Category: "unclassified", Signals: []string{},
		Limitations: []string{"错误特征不能证明进程退出或依赖失败的底层原因。"},
		NextSteps:   []string{"检查该 WorkNode 与 Attempt 的受控错误详情和运行观测，补齐直接失败证据。"},
	}
	value := strings.ToLower(raw)
	if strings.TrimSpace(value) == "" {
		failure.Category = "missing_failure_evidence"
		failure.Limitations = []string{"任务记录为失败，但没有保存该尝试的错误原因。"}
		return failure
	}
	if exit := assistantProcessExit.FindStringSubmatch(value); len(exit) > 1 {
		failure.Category = "agent_process_exit"
		failure.Signals = append(failure.Signals, "Agent process exited with code "+exit[1])
		failure.NextSteps = []string{"查看同一次尝试的 Agent 进程 stderr 与 bridge 生命周期，定位退出前的首个错误。", "核对运行环境中的 Agent CLI、bridge 连接及模型连接配置；配置值不应提交到对话中。"}
	}
	if strings.Contains(value, "fusion-agent-bridge: eof") {
		failure.Signals = append(failure.Signals, "fusion-agent-bridge: EOF")
		if failure.Category == "unclassified" {
			failure.Category = "agent_bridge_closed"
		}
	}
	appendAssistantStartupPhases(failure, value)
	if failure.Category == "unclassified" {
		classifyAssistantDependencyFailure(failure, value)
	}
	if failure.Category == "unclassified" {
		failure.Limitations = append(failure.Limitations, "已保存错误，但没有可安全提取的已知错误特征；原始文本未提供给助手。")
	}
	return failure
}

func appendAssistantStartupPhases(failure *workspaceagent.AssistantTaskFailure, value string) {
	if strings.Contains(value, "[session/create]") || strings.Contains(value, "session/new") {
		failure.Signals = append(failure.Signals, "错误诊断包含 session/create 阶段记录")
	}
	if phases := assistantACPPhase.FindAllStringSubmatch(value, -1); len(phases) > 0 {
		failure.LastRecordedPhase = phases[len(phases)-1][1]
		failure.Signals = append(failure.Signals, "最后记录的启动步骤: "+failure.LastRecordedPhase)
	}
	if assistantSessionCreationFailure(value, failure) {
		failure.Phase = "session_create"
		failure.Limitations = append(failure.Limitations, "会话创建阶段的失败不能归因于业务代码编译、测试或部署；需后续执行证据。")
	}
}

func assistantSessionCreationFailure(value string, failure *workspaceagent.AssistantTaskFailure) bool {
	if strings.Contains(value, "session/new") {
		return true
	}
	// 创建记录可能是早先的正常步骤；出现后续 Prompt 记录时不据此判为启动失败。
	return strings.Contains(value, "[session/create]") && !strings.Contains(value, "[session/prompt]") &&
		failure.LastRecordedPhase != "" && (failure.Category == "agent_process_exit" || failure.Category == "agent_bridge_closed")
}

func classifyAssistantDependencyFailure(failure *workspaceagent.AssistantTaskFailure, value string) {
	for _, candidate := range []struct {
		markers  []string
		category string
		signal   string
		nextStep string
	}{
		{[]string{"unauthorized", "authentication failed", "http 401"}, "authentication_failed", "错误包含认证失败特征", "核对当前 Agent 的模型授权与凭据绑定；不要提交凭据值。"},
		{[]string{"permission denied", "http 403"}, "permission_denied", "错误包含权限拒绝特征", "核对失败操作的授权范围及运行身份。"},
		{[]string{"rate limit", "rate_limit", "too many requests", "http 429"}, "rate_limited", "错误包含限流特征", "核对模型或依赖的配额与限流响应，再决定是否重试。"},
		{[]string{"context deadline exceeded", "timed out", "request timeout"}, "timeout", "错误包含超时特征", "结合调用耗时与取消记录确认超时发生在哪个依赖。"},
		{[]string{"connection refused", "no such host", "connection reset"}, "dependency_unavailable", "错误包含连接失败特征", "核对失败依赖的地址、网络连接与服务健康状态。"},
	} {
		if !containsAssistantFailureMarker(value, candidate.markers) {
			continue
		}
		failure.Category = candidate.category
		failure.Signals = append(failure.Signals, candidate.signal)
		failure.NextSteps = []string{candidate.nextStep}
		return
	}
}

func containsAssistantFailureMarker(value string, markers []string) bool {
	for _, marker := range markers {
		if strings.Contains(value, marker) {
			return true
		}
	}
	return false
}
