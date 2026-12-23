package application

import (
	"context"
	"strings"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

type groupMemberReplyRepository interface {
	GetRoot(context.Context, string) (collaborationrun.Root, error)
	ListParticipants(context.Context, string) ([]collaborationrun.Participant, error)
	ListDelegations(context.Context, string) ([]collaborationrun.Delegation, error)
	EmployeeForProfile(context.Context, collaborationrun.ProfileQuery) (string, error)
}
type groupMemberExecutionReader interface {
	Get(context.Context, iam.Principal, string, string, string, *collaboration.ExecutionTarget) (managedruntime.Execution, error)
}
type groupMemberReplies struct {
	repo       groupMemberReplyRepository
	executions groupMemberExecutionReader
}
type groupMemberReply struct {
	EmployeeID, CompletionID, SessionID, Text string
	Content                                   []contentv1.Part
}

// selected 只公开这次群请求明确选定的专业员工的最新真实完成结果，不扫描/广播其他成员正文。
func (r *groupMemberReplies) selected(ctx context.Context, p iam.Principal, intent groupExecutionIntent, turn chat.Turn, current employee.View) (groupMemberReply, bool, error) {
	if r == nil || r.repo == nil || r.executions == nil || turn.WorkRootID == "" {
		return groupMemberReply{}, false, nil
	}
	if current.Kind != employee.Professional || current.EmployeeID != intent.EmployeeID || current.OwnerUserID != p.SubjectID || current.Configuration == nil {
		return groupMemberReply{}, false, groups.ErrForbidden
	}
	root, err := r.repo.GetRoot(ctx, turn.WorkRootID)
	if err != nil {
		return groupMemberReply{}, false, err
	}
	if root.ID != turn.WorkRootID || root.OwnerUserID != p.SubjectID || root.WorkspaceID != intent.WorkspaceID || root.ConversationID != intent.ConversationID || root.Audience.Kind != collaborationrun.AudienceGroup || root.Audience.ID != intent.GroupID {
		return groupMemberReply{}, false, groups.ErrForbidden
	}
	participants, err := r.repo.ListParticipants(ctx, root.ID)
	if err != nil {
		return groupMemberReply{}, false, err
	}
	selected := map[string]collaborationrun.Participant{}
	for _, member := range participants {
		if member.OwnerUserID != p.SubjectID || member.WorkspaceID != root.WorkspaceID || member.ProfileDigest == "" || member.AgentID != current.EmployeeID {
			continue
		}
		projectID := ""
		if root.Project.Authority == collaborationrun.ProjectExecution {
			projectID = root.Project.ID
		}
		id, e := r.repo.EmployeeForProfile(ctx, collaborationrun.ProfileQuery{OwnerUserID: p.SubjectID, WorkspaceID: root.WorkspaceID, ProjectID: projectID, AgentID: member.AgentID, FrozenDigest: member.ProfileDigest})
		if e != nil {
			return groupMemberReply{}, false, e
		}
		if id != intent.EmployeeID {
			continue
		}
		if member.EmployeeID != "" && member.EmployeeID != id {
			return groupMemberReply{}, false, groups.ErrConflict
		}
		selected[member.SessionID] = member
	}
	delegations, err := r.repo.ListDelegations(ctx, root.ID)
	if err != nil {
		return groupMemberReply{}, false, err
	}
	var latest *collaborationrun.Delegation
	for i := range delegations {
		d := &delegations[i]
		member, ok := selected[d.TargetSessionID]
		source := d.SourceTurnID
		if source == "" {
			source = root.SourceTurnID
		}
		if !ok || d.RootID != root.ID || source != intent.TurnID || d.TargetAgentID != member.AgentID || d.Execution != member.Execution || d.RequirementRevision != root.RequirementRevision || d.BindingRevision != member.BindingRevision {
			continue
		}
		if latest == nil || d.CreatedAt.After(latest.CreatedAt) || d.CreatedAt.Equal(latest.CreatedAt) && d.ID > latest.ID {
			latest = d
		}
	}
	if latest == nil || !latest.State.RealTerminal() || latest.CompletionID == "" || latest.ExecutionID == "" {
		return groupMemberReply{}, false, nil
	}
	expectedID := managedrole.ExecutionID(latest.ID)
	if latest.ExecutionID != expectedID || latest.CompletionID != expectedID+":"+string(latest.State) {
		return groupMemberReply{}, false, groups.ErrConflict
	}
	target, err := autoExecutionTarget(p.SubjectID, latest.Execution)
	if err != nil {
		return groupMemberReply{}, false, err
	}
	execution, err := r.executions.Get(collaboration.WithPinnedExecutionTarget(ctx, target), p, root.WorkspaceID, root.ConversationID, expectedID, &target)
	if err != nil {
		return groupMemberReply{}, false, err
	}
	if execution.ID != expectedID || execution.LearningPending {
		return groupMemberReply{}, false, groups.ErrWaitingContext
	}
	reply := groupMemberReply{EmployeeID: intent.EmployeeID, CompletionID: latest.CompletionID, SessionID: latest.TargetSessionID}
	switch latest.State {
	case collaborationrun.DelegationSucceeded:
		if execution.State != managedruntime.StateCompleted {
			return reply, false, groups.ErrWaitingContext
		}
		reply.Text = strings.TrimSpace(execution.Text)
		reply.Content = chatcontent.Clone(execution.Content)
		if reply.Content == nil {
			reply.Content = chatcontent.FromResult(reply.Text, nil)
		} else {
			reply.Text = strings.TrimSpace(chatcontent.Text(reply.Content))
		}
	case collaborationrun.DelegationFailed:
		if execution.State != managedruntime.StateFailed {
			return reply, false, groups.ErrWaitingContext
		}
		reply.Text = "本次专业协作未完成，请在工作记录中查看失败原因。"
	case collaborationrun.DelegationCancelled, collaborationrun.DelegationExpired:
		if execution.State != managedruntime.StateCompleted && execution.State != managedruntime.StateFailed {
			return reply, false, groups.ErrWaitingContext
		}
		reply.Text = "本次专业协作已停止。"
	default:
		return reply, false, nil
	}
	if (reply.Text == "" && len(reply.Content) == 0) || len(reply.Text) > 64<<10 {
		return reply, false, groups.ErrWaitingContext
	}
	return reply, true, nil
}
