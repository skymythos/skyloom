package botchannel

import (
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// AgentRunRefreshOperation 是运行卡的后台刷新操作。Execution.ID 是 RunID；
// 后端重新读取运行并按当前身份渲染，只更新卡片，不改写会话。
const AgentRunRefreshOperation = "agents-run-refresh"

// agentRunReplyID 是一次运行在一个会话中的唯一卡片；选择和刷新都原位更新它。
func agentRunReplyID(session Session, runID string) string {
	return stableID("agent-run", session.Provider+"\x00"+session.TenantID+"\x00"+session.ChatID+"\x00"+session.ScopeID+"\x00"+session.UserID+"\x00"+runID)
}

// appendCardReplies 把本次需要刷新的自带状态卡片（Task 草稿卡、运行卡）挂到回复上，
// 与会话在同一事务中保存。草稿卡版本取保存后的会话 revision；运行卡版本由后端按运行更新时间给出。
func appendCardReplies(job Job, next Session, reply *Reply, result Result) *Reply {
	cards := make([]Reply, 0, len(result.TaskDrafts)+len(result.AgentRuns))
	snapshot := next
	if !result.KeepSession {
		snapshot.Revision++
	}
	for i := range result.TaskDrafts {
		view := result.TaskDrafts[i]
		view.Version = next.Revision + 1
		cards = append(cards, Reply{ID: taskDraftReplyID(next, view.DraftID), Event: job.Event, Session: &snapshot, Text: "Task 草稿", ReplyTo: job.ReplyTo, Threaded: job.Threaded, View: &imgateway.ConversationView{TaskDraft: &view}})
	}
	for i := range result.AgentRuns {
		view := result.AgentRuns[i]
		cards = append(cards, Reply{ID: agentRunReplyID(next, view.RunID), Event: job.Event, Session: &snapshot, Text: "Automations 运行", ReplyTo: job.ReplyTo, Threaded: job.Threaded, View: &imgateway.ConversationView{AgentRun: &view}})
	}
	if len(cards) == 0 {
		return reply
	}
	if reply == nil {
		reply = &Reply{}
	}
	reply.Related = append(reply.Related, cards...)
	return reply
}

// savedSession 返回需要保存的会话；只刷新卡片的结果不改写会话，避免使会话控制卡的 CAS 失效。
func savedSession(next *Session, result Result) *Session {
	if result.KeepSession {
		return nil
	}
	return next
}

// projectsConversation 报告完成时是否附带会话投影（控制卡与问题卡）。后台操作的收束可能发生在
// 身份无法解析时，不附带；只刷新卡片、不保存会话的结果也不附带，否则控制卡会带上未保存的 revision。
func projectsConversation(job Job, result Result) bool {
	return (job.Execution == nil || !job.Execution.Operation) && !result.KeepSession
}

type cardControlAuthorizer func(Reply, Session, imgateway.CardAction, bool) error

// cardControlAuthorization 返回自带状态的卡片回调的授权规则；其他回调返回 nil，按会话控制卡核对。
func cardControlAuthorization(action string) cardControlAuthorizer {
	switch {
	case strings.HasPrefix(action, "task_draft_"):
		return authorizeTaskDraftControl
	case strings.HasPrefix(action, "agent_run_"):
		return authorizeAgentRunControl
	}
	return nil
}

// authorizeAgentRunControl 只允许刷新当前运行；旧卡片的审批回调一律拒绝。
func authorizeAgentRunControl(original Reply, _ Session, a imgateway.CardAction, _ bool) error {
	view, control := original.View.AgentRun, a.Control
	if view == nil || a.Action != imgateway.AgentRunRefresh || control.Value != view.RunID {
		return imgateway.ErrConflict
	}
	return nil
}

// controlFailureText 是卡片失效或权限变化时的提示，按卡片类型给出恢复入口。
func controlFailureText(action string) string {
	switch {
	case strings.HasPrefix(action, "task_draft_"):
		return "这张草稿卡片已失效或权限已变化，请发送 /draft 查看当前草稿。"
	case strings.HasPrefix(action, "agent_run_"):
		return "这张运行卡已失效或权限已变化，请发送 /automations <RunID> 重新打开。"
	}
	return "卡片状态或权限已变化，请使用 /context 查看当前会话后操作。"
}

// sameConversationCard 要求同一回复始终是同一类卡片、指向同一对象。
func sameConversationCard(previous, next imgateway.ConversationView) bool {
	if (next.Assistant != nil) != (previous.Assistant != nil) || (next.Control != nil) != (previous.Control != nil) || (next.Question != nil) != (previous.Question != nil) || (next.TaskDraft != nil) != (previous.TaskDraft != nil) || (next.AgentRun != nil) != (previous.AgentRun != nil) {
		return false
	}
	switch {
	case next.Assistant != nil:
		return next.Assistant.TurnID == previous.Assistant.TurnID
	case next.Question != nil:
		return next.Question.ID == previous.Question.ID
	case next.TaskDraft != nil:
		return next.TaskDraft.DraftID == previous.TaskDraft.DraftID
	case next.AgentRun != nil:
		return next.AgentRun.RunID == previous.AgentRun.RunID
	}
	return true
}

// mutableConversationView 报告回复是否为可原位更新的会话卡片；conversationViewVersion 给出它的单调版本。
func mutableConversationView(view *imgateway.ConversationView) bool {
	return view != nil && (view.Assistant != nil || view.Control != nil || view.Question != nil || view.TaskDraft != nil || view.AgentRun != nil)
}
func conversationViewVersion(view *imgateway.ConversationView) uint64 {
	if view.Assistant != nil {
		return view.Assistant.Version
	}
	if view.Control != nil {
		return view.Control.Revision
	}
	if view.TaskDraft != nil {
		return view.TaskDraft.Version
	}
	if view.AgentRun != nil {
		return view.AgentRun.Version
	}
	if view.Question != nil {
		return view.Question.Revision
	}
	return 0
}
