package agentbotv1

import (
	"encoding/hex"
	"strings"
)

// PlatformAssistantDelegationEventType 是平台写入的助手委托回执事件。
const PlatformAssistantDelegationEventType = "platform.assistant.delegation"

// PlatformAssistantTarget 固定一次诊断的资源范围；零 Attempt/Generation 表示读取当前尝试。
// 例如 task/task-a + node-a/2/1 定位特定尝试；非 task 资源不能附带 WorkNode。
type PlatformAssistantTarget struct {
	Kind       string `json:"kind"`
	ID         string `json:"id"`
	WorkNodeID string `json:"workNodeId,omitempty"`
	Attempt    int    `json:"attempt,omitempty"`
	Generation int    `json:"generation,omitempty"`
}

// Valid 校验资源定位，不代替领域授权；nil 目标由助手根据问题查询定位。
func (target *PlatformAssistantTarget) Valid() bool {
	if target == nil {
		return true
	}
	if !assistantBoundedText(target.Kind, 64) || !assistantBoundedText(target.ID, 256) || len(target.WorkNodeID) > 256 {
		return false
	}
	if target.Attempt < 0 || target.Generation < 0 {
		return false
	}
	if target.WorkNodeID == "" {
		return target.Attempt == 0 && target.Generation == 0
	}
	return target.Kind == "task" && assistantBoundedText(target.WorkNodeID, 256)
}

// PlatformAssistantReceipt 保存助手原始结论与追问关系，不保存日志或模型凭据。
// running 表示已接收委托；completed 表示助手返回报告，不能等同于已找到根因。
type PlatformAssistantReceipt struct {
	DelegationID       string                    `json:"delegationId"`
	ParentDelegationID string                    `json:"parentDelegationId,omitempty"`
	Status             string                    `json:"status"`
	Question           string                    `json:"question"`
	Report             string                    `json:"report"`
	Target             *PlatformAssistantTarget  `json:"target,omitempty"`
	Failure            *PlatformAssistantFailure `json:"failure,omitempty"`
}

// PlatformAssistantFailure 只保存安全阶段、分类和平台 Trace，不包含依赖错误正文。
type PlatformAssistantFailure struct {
	Stage   string `json:"stage"`
	Code    string `json:"code"`
	TraceID string `json:"traceId,omitempty"`
}

func (failure *PlatformAssistantFailure) valid() bool {
	if !assistantBoundedText(failure.Stage, 64) || !assistantBoundedText(failure.Code, 64) {
		return false
	}
	if failure.TraceID == "" {
		return true
	}
	decoded, err := hex.DecodeString(failure.TraceID)
	return err == nil && len(decoded) == 16 && failure.TraceID != strings.Repeat("0", 32) && failure.TraceID == strings.ToLower(failure.TraceID)
}

func (receipt PlatformAssistantReceipt) validFailure() bool {
	return receipt.Failure == nil || receipt.Status == "failed" && receipt.Failure.valid()
}

// Valid 拒绝过大、非法状态和自引用回执；用于持久化与历史重放两个边界。
func (receipt PlatformAssistantReceipt) Valid() bool {
	if !assistantBoundedText(receipt.DelegationID, 200) || !assistantBoundedText(receipt.Question, 8000) || !receipt.Target.Valid() {
		return false
	}
	if len(receipt.ParentDelegationID) > 200 || receipt.ParentDelegationID == receipt.DelegationID || !receipt.validFailure() {
		return false
	}
	switch receipt.Status {
	case "running":
		return receipt.Report == ""
	case "completed", "failed":
		return assistantBoundedText(receipt.Report, 24<<10)
	default:
		return false
	}
}

func assistantBoundedText(text string, limit int) bool {
	return strings.TrimSpace(text) == text && text != "" && len(text) <= limit
}
