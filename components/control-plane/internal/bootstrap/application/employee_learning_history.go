package application

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
)

func sourceCursor(s employeelearning.AssignedSource) string {
	return strings.Join([]string{s.Source.WorkspaceID, s.Source.ConversationID, s.Source.TurnID, s.Source.DelegationID, s.Source.TaskID, s.Source.WorkNodeID, fmt.Sprintf("%010d", s.Source.Attempt), fmt.Sprintf("%010d", s.Source.Generation), s.Source.DiagnosticDelegationID, s.Source.DiagnosticExecutionID}, "\x00")
}

func conversationTurnSource(detail workspaceagent.ConversationDetail, turn workspaceagent.Turn, root string) (employeelearning.AssignedSource, error) {
	emp, err := extractTurnEmployeeID(detail, turn, root)
	if err != nil {
		return employeelearning.AssignedSource{}, err
	}
	assigned := employeelearning.AssignedSource{EmployeeID: emp, Source: employeelearning.Source{WorkspaceID: detail.Conversation.WorkspaceID, ProjectID: detail.Conversation.ProjectID, ConversationID: detail.Conversation.ID, TurnID: turn.ID}}
	applyTurnGroupAudience(&assigned, turn)
	return assigned, nil
}

func extractTurnEmployeeID(detail workspaceagent.ConversationDetail, turn workspaceagent.Turn, root string) (string, error) {
	emp, err := instructionEmployeeID(turn.Instructions)
	if err != nil {
		return "", err
	}
	if emp == "" && (detail.Conversation.AgentBotID == workspaceagent.FusionBotAgentID || detail.Conversation.Type == workspaceagent.ConversationTypeAssistantChat) {
		emp = root
	}
	if emp == "" {
		return "", employee.ErrNotFound
	}
	return emp, nil
}

func instructionEmployeeID(snapshot *workspaceagent.InstructionSnapshot) (string, error) {
	if snapshot == nil {
		return "", nil
	}
	emp := ""
	for _, id := range snapshot.Sources {
		if !id.Enabled || id.Kind != "employee_identity" {
			continue
		}
		if emp != "" && emp != id.ID {
			return "", employee.ErrUnavailable
		}
		emp = id.ID
	}
	return emp, nil
}

func applyTurnGroupAudience(assigned *employeelearning.AssignedSource, turn workspaceagent.Turn) {
	if turn.Instructions == nil {
		return
	}
	for _, binding := range turn.Instructions.Sources {
		if binding.Kind == "group_context_binding" && binding.Enabled {
			assigned.Source.AudienceKind = "group"
			assigned.Source.AudienceID = binding.ID
		}
	}
}

// HistoricalSources 仅枚举本人当前可读来源。历史员工归属由冻结身份决定，未知专业历史不推断。
func (a employeeLearningSources) HistoricalSources(ctx context.Context, p iam.Principal, root, ws, project, cursor string, size int) (employeelearning.SourcePage, error) {
	out := employeelearning.SourcePage{Items: []employeelearning.AssignedSource{}}
	lister, ok := a.chat.(learningConversationLister)
	if !ok {
		return out, employee.ErrUnavailable
	}
	if p.IsService() || p.Status != iam.UserActive || size < 1 || size > 100 || ws != "" && !p.CanAccessWorkspace(ws) {
		return out, employee.ErrForbidden
	}
	workspaceIDs := collectAccessibleWorkspaces(p, ws)
	all, hostedBound, err := a.collectWorkspaceHistories(ctx, lister, p, root, project, cursor, size, workspaceIDs, &out)
	if err != nil {
		return out, err
	}
	a.appendMemberAndTaskHistories(ctx, p, root, ws, project, workspaceIDs, &all, &out)
	diagnosticSources, diagnosticErr := a.diagnosticHistoricalSources(ctx, p, workspaceIDs, ws, project)
	if diagnosticErr != nil {
		return out, diagnosticErr
	}
	all = append(all, diagnosticSources...)
	paginateHistoricalSources(all, cursor, hostedBound, size, &out)
	return out, nil
}

func collectAccessibleWorkspaces(p iam.Principal, filterWS string) []string {
	raw := append([]string(nil), p.WorkspaceIDs...)
	for _, m := range p.Memberships {
		raw = append(raw, m.WorkspaceID)
	}
	sort.Strings(raw)
	result := make([]string, 0, len(raw))
	previous := ""
	for _, workspace := range raw {
		if workspace == previous || !p.CanAccessWorkspace(workspace) || filterWS != "" && workspace != filterWS {
			continue
		}
		previous = workspace
		result = append(result, workspace)
	}
	return result
}

func (a employeeLearningSources) collectWorkspaceHistories(ctx context.Context, lister learningConversationLister, p iam.Principal, root, project, cursor string, size int, workspaceIDs []string, out *employeelearning.SourcePage) ([]employeelearning.AssignedSource, string, error) {
	all := []employeelearning.AssignedSource{}
	hostedBound := ""
	for _, workspace := range workspaceIDs {
		convSources, err := a.collectAgentSessionSources(ctx, lister, p, root, workspace, project, out)
		if err != nil {
			return nil, "", err
		}
		all = append(all, convSources...)
		if project != "" {
			continue
		}
		hostedSources, bound, err := a.collectHostedWorkspaceSources(ctx, p, root, workspace, project, cursor, size, out)
		if err != nil {
			return nil, "", err
		}
		all = append(all, hostedSources...)
		if bound != "" && (hostedBound == "" || bound < hostedBound) {
			hostedBound = bound
		}
	}
	return all, hostedBound, nil
}

func listAgentSessionConversations(ctx context.Context, lister learningConversationLister, p iam.Principal, workspace string, out *employeelearning.SourcePage) ([]workspaceagent.Conversation, bool) {
	conversations, err := lister.ListConversations(ctx, p, workspace, workspaceagent.ConversationTypeAgentSession)
	if err != nil {
		out.Unavailable = append(out.Unavailable, fmt.Sprintf("workspace:%s:history_unavailable", workspace))
		return nil, false
	}
	return conversations, true
}

func (a employeeLearningSources) collectAgentSessionSources(ctx context.Context, lister learningConversationLister, p iam.Principal, root, workspace, project string, out *employeelearning.SourcePage) ([]employeelearning.AssignedSource, error) {
	conversations, ok := listAgentSessionConversations(ctx, lister, p, workspace, out)
	if !ok {
		return nil, nil
	}
	var all []employeelearning.AssignedSource
	for _, conversation := range conversations {
		if conversation.UserID != p.SubjectID || project != "" && conversation.ProjectID != project {
			continue
		}
		sources, err := a.collectSingleConversationSources(ctx, p, root, workspace, conversation.ID, out)
		if err != nil {
			return nil, err
		}
		all = append(all, sources...)
	}
	return all, nil
}

func (a employeeLearningSources) readAvailableConversation(ctx context.Context, p iam.Principal, workspace, conversationID string, out *employeelearning.SourcePage) (workspaceagent.ConversationDetail, bool) {
	detail, err := a.chat.GetConversation(ctx, p, workspace, conversationID)
	if errors.Is(err, workspaceagent.ErrForbidden) || errors.Is(err, workspaceagent.ErrNotFound) {
		return workspaceagent.ConversationDetail{}, false
	}
	if err != nil {
		out.Unavailable = append(out.Unavailable, "conversation:"+conversationID+":history_unavailable")
		return workspaceagent.ConversationDetail{}, false
	}
	return detail, detail.Conversation.UserID == p.SubjectID && detail.Conversation.WorkspaceID == workspace
}

func (a employeeLearningSources) collectSingleConversationSources(ctx context.Context, p iam.Principal, root, workspace, conversationID string, out *employeelearning.SourcePage) ([]employeelearning.AssignedSource, error) {
	detail, ok := a.readAvailableConversation(ctx, p, workspace, conversationID, out)
	if !ok {
		return nil, nil
	}
	var sources []employeelearning.AssignedSource
	for _, turn := range detail.Turns {
		if !isTerminalLearningTurn(turn.Status) {
			continue
		}
		assigned, sourceErr := conversationTurnSource(detail, turn, root)
		if errors.Is(sourceErr, employee.ErrNotFound) {
			out.Unavailable = append(out.Unavailable, "turn:"+turn.ID+":employee_unassigned")
			continue
		}
		if sourceErr != nil {
			return nil, sourceErr
		}
		sources = append(sources, assigned)
	}
	return sources, nil
}

func listHostedHistoryRefs(ctx context.Context, hosted hostedLearningHistoryLister, p iam.Principal, workspace, afterConversation, afterTurn string, limit int, out *employeelearning.SourcePage) ([]workspaceagent.HostedLearningReference, bool) {
	refs, err := hosted.ListHostedLearningHistory(ctx, p, workspace, afterConversation, afterTurn, limit)
	if err != nil {
		out.Unavailable = append(out.Unavailable, "workspace:"+workspace+":hosted_history_unavailable")
		return nil, false
	}
	return refs, true
}

func (a employeeLearningSources) collectHostedWorkspaceSources(ctx context.Context, p iam.Principal, root, workspace, project, cursor string, size int, out *employeelearning.SourcePage) ([]employeelearning.AssignedSource, string, error) {
	hosted, ok := a.chat.(hostedLearningHistoryLister)
	if !ok {
		out.Unavailable = append(out.Unavailable, "workspace:"+workspace+":hosted_history_unavailable")
		return nil, "", nil
	}
	afterConversation, afterTurn := splitHostedCursor(cursor, workspace)
	refs, ok := listHostedHistoryRefs(ctx, hosted, p, workspace, afterConversation, afterTurn, size+2, out)
	if !ok {
		return nil, "", nil
	}
	hostedBound := ""
	if len(refs) == size+2 {
		last := refs[len(refs)-1]
		hostedBound = sourceCursor(employeelearning.AssignedSource{Source: employeelearning.Source{WorkspaceID: workspace, ConversationID: last.ConversationID, TurnID: last.TurnID}})
	}
	var all []employeelearning.AssignedSource
	for _, ref := range refs {
		assigned, err := a.collectHostedRefSource(ctx, p, root, workspace, project, ref)
		if err != nil {
			return nil, "", err
		}
		all = append(all, assigned...)
	}
	return all, hostedBound, nil
}

func (a employeeLearningSources) collectHostedRefSource(ctx context.Context, p iam.Principal, root, workspace, project string, ref workspaceagent.HostedLearningReference) ([]employeelearning.AssignedSource, error) {
	if ref.UserID != p.SubjectID || ref.WorkspaceID != workspace {
		return nil, employee.ErrForbidden
	}
	detail, readErr := a.chat.GetConversation(ctx, p, workspace, ref.ConversationID)
	if errors.Is(readErr, workspaceagent.ErrForbidden) || errors.Is(readErr, workspaceagent.ErrNotFound) {
		return nil, nil
	}
	if readErr != nil {
		return nil, readErr
	}
	if !matchesHostedLearningDetail(detail, p.SubjectID, workspace, project, ref.ConversationID) {
		return nil, nil
	}
	return collectHostedTurnSource(detail, ref.TurnID, root)
}

func matchesHostedLearningDetail(detail workspaceagent.ConversationDetail, subjectID, workspace, project, conversationID string) bool {
	if detail.Conversation.UserID != subjectID || detail.Conversation.WorkspaceID != workspace || detail.Conversation.ID != conversationID {
		return false
	}
	return detail.Conversation.Type == workspaceagent.ConversationTypeAssistantChat && (project == "" || detail.Conversation.ProjectID == project)
}

func collectHostedTurnSource(detail workspaceagent.ConversationDetail, turnID, root string) ([]employeelearning.AssignedSource, error) {
	for _, turn := range detail.Turns {
		if turn.ID != turnID || !isTerminalLearningTurn(turn.Status) {
			continue
		}
		assigned, sourceErr := conversationTurnSource(detail, turn, root)
		if sourceErr != nil {
			return nil, sourceErr
		}
		return []employeelearning.AssignedSource{assigned}, nil
	}
	return nil, nil
}

func (a employeeLearningSources) appendMemberAndTaskHistories(ctx context.Context, p iam.Principal, root, ws, project string, workspaceIDs []string, all *[]employeelearning.AssignedSource, out *employeelearning.SourcePage) {
	if a.members != nil {
		memberSources, memberErr := a.members.EmployeeDelegationSources(ctx, p, ws, project)
		if memberErr != nil {
			out.Unavailable = append(out.Unavailable, "member_executions_unavailable")
		} else {
			*all = append(*all, memberSources...)
		}
	}
	if a.tasks == nil {
		out.Unavailable = append(out.Unavailable, "task_history_unavailable")
		return
	}
	for _, workspace := range workspaceIDs {
		assigned, taskErr := a.taskHistoricalSources(ctx, p, root, workspace, project)
		if taskErr != nil {
			out.Unavailable = append(out.Unavailable, "workspace:"+workspace+":task_history_unavailable")
			continue
		}
		*all = append(*all, assigned...)
	}
}

func paginateHistoricalSources(all []employeelearning.AssignedSource, cursor, hostedBound string, size int, out *employeelearning.SourcePage) {
	sort.Slice(all, func(i, j int) bool { return sourceCursor(all[i]) < sourceCursor(all[j]) })
	for _, source := range all {
		key := sourceCursor(source)
		if key <= cursor {
			continue
		}
		if (hostedBound != "" && key > hostedBound) || len(out.Items) == size {
			out.HasMore = true
			break
		}
		out.Items = append(out.Items, source)
	}
	if len(out.Items) > 0 {
		out.NextCursor = sourceCursor(out.Items[len(out.Items)-1])
	}
	if hostedBound == "" {
		return
	}
	out.HasMore = true
	if len(out.Items) < size && hostedBound > out.NextCursor {
		out.NextCursor = hostedBound
	}
}

func splitHostedCursor(cursor, workspace string) (string, string) {
	parts := strings.Split(cursor, "\x00")
	if len(parts) >= 3 && parts[0] == workspace {
		return parts[1], parts[2]
	}
	return "", ""
}

func isTerminalLearningTurn(status workspaceagent.TurnStatus) bool {
	return status == workspaceagent.TurnSucceeded || status == workspaceagent.TurnFailed || status == workspaceagent.TurnCanceled
}
