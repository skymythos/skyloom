package projectdispatch

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

var (
	// ErrInvalid 表示派发业务字段不合法。
	ErrInvalid = errors.New("invalid project dispatch")
	// ErrConflict 表示版本、业务身份或依赖图冲突。
	ErrConflict = errors.New("project dispatch conflict")
	// ErrForbidden 表示上游不属于已授权的派发作用域。
	ErrForbidden = errors.New("project dispatch forbidden")
)

// Hash 为派发业务事实生成稳定摘要，输入不得包含瞬态权限凭据。
func Hash(value any) string {
	raw, _ := json.Marshal(value)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// InputDigest 忽略重试的 CAS 与调用编号，保留原请求是否显式选择仓库的语义。
func InputDigest(q api.ProjectDispatchRequest) string {
	q.ExpectedRevision, q.RequestID, q.SourceTurnID = 0, "", ""
	return Hash(q)
}

// WorkKey 包含组织、本人和主会话，防止同名工作跨作用域复用。
func WorkKey(o api.ProjectDispatchOperation) string {
	return Hash([]string{o.OrganizationID, o.UserID, o.WorkspaceID, o.ProjectID, o.ParentConversationID, o.WorkItemID})
}

// ScopeKey 标识一次性选主的完整主会话作用域。
func ScopeKey(o api.ProjectDispatchOperation) string {
	return Hash([]string{o.OrganizationID, o.UserID, o.WorkspaceID, o.ProjectID, o.ParentConversationID})
}

// ID 沿用既有工作身份和操作版本派生算法，不依赖 HTTP 请求编号。
func ID(scope api.ProjectDispatchAuthority, q api.ProjectDispatchRequest) string {
	o := api.ProjectDispatchOperation{ProjectDispatchRequest: q, OrganizationID: scope.OrganizationID, UserID: scope.UserID}
	return "dispatch-" + Hash([]string{WorkKey(o), strconv.FormatUint(q.OperationRevision, 10)})
}

// ThreadID 保持同一工作项的独立 Thread 身份跨要求版本稳定。
func ThreadID(scope api.ProjectDispatchAuthority, work string) string {
	o := api.ProjectDispatchOperation{OrganizationID: scope.OrganizationID, UserID: scope.UserID, ProjectDispatchRequest: api.ProjectDispatchRequest{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, ParentConversationID: scope.ParentConversationID, WorkItemID: work}}
	sum := sha256.Sum256([]byte(strings.Join([]string{"thread", scope.UserID, scope.WorkspaceID, scope.ProjectID, "work-item-" + WorkKey(o)}, "\x00")))
	return "thread-" + hex.EncodeToString(sum[:16])
}

// Terminal 区分持久结束与仍需恢复的未知、阻塞状态。
func Terminal(phase string) bool {
	return phase == "settled" || phase == "cancelled" || phase == "rejected"
}

// Runnable 排除尚待人工批准与不应执行的计划。
func Runnable(phase string) bool {
	return phase != "awaiting_approval" && phase != "planned" && !Terminal(phase)
}

// ValidNext 限定后续版本只排队复用同一 Thread，不能绕过前序未知副作用。
func ValidNext(old, next api.ProjectDispatchOperation) error {
	if old.ThreadID != next.ThreadID || old.OperationRevision >= next.OperationRevision || old.Revision != next.ExpectedRevision {
		return ErrConflict
	}
	if !Terminal(old.Phase) && (next.ExistingThreadID == "" || next.ExistingThreadID != old.ThreadID) {
		return ErrConflict
	}
	return nil
}
