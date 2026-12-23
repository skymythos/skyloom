package application

import (
	"context"
	"errors"
	"strconv"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	learning "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	personal "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type recallChat interface {
	ListRecallTurns(context.Context, iam.Principal, api.RecallTurnQuery) (api.RecallTurnPage, error)
	RecallConversation(context.Context, iam.Principal, string, string) (chat.ConversationDetail, error)
}
type recallPersonal interface {
	GetSnapshot(context.Context, iam.Principal, string) (personal.Snapshot, error)
	GetRecallEvent(context.Context, iam.Principal, string) (personal.RecallEvent, error)
}
type recallLearning interface {
	RecallVersion(context.Context, iam.Principal, string, string, uint64) (learning.StoredExperience, bool, error)
	RecallEvidence(context.Context, iam.Principal, string) ([]learning.Evidence, error)
}
type employeeRecalls struct {
	chat     recallChat
	personal recallPersonal
	learning recallLearning
	sources  learning.Sources
	groups   interface {
		GetTopic(context.Context, iam.Principal, string, string) (groupchat.Group, error)
	}
	employees interface {
		Get(context.Context, iam.Principal, string, employee.ExecutionScope) (employee.View, error)
	}
}
type recallProjection struct {
	reader   employeeRecalls
	p        iam.Principal
	versions map[string]learning.RecallSelection
	evidence map[string]map[string]learning.Evidence
	resolved map[learning.Source]learning.ResolvedSource
	denied   map[learning.Source]bool
}

func (a employeeRecalls) Recalls(ctx context.Context, p iam.Principal, q learning.RecallQuery) (learning.RecallPage, error) {
	out := learning.RecallPage{Items: []learning.RecallEvent{}}
	if q.Size == 0 {
		q.Size = 10
	}
	if err := a.authorizeQuery(ctx, p, q); err != nil {
		return out, err
	}
	page, err := a.chat.ListRecallTurns(ctx, p, api.RecallTurnQuery{WorkspaceID: q.WorkspaceID, EmployeeID: q.EmployeeID, Cursor: q.Cursor, Limit: q.Size})
	if err != nil {
		if errors.Is(err, chat.ErrAgentServerUnavailable) {
			return out, errors.Join(employee.ErrUnavailable, employee.ErrSourceRuntimeUnavailable)
		}
		return out, employee.ErrUnavailable
	}
	projection := recallProjection{reader: a, p: p, versions: map[string]learning.RecallSelection{}, evidence: map[string]map[string]learning.Evidence{}, resolved: map[learning.Source]learning.ResolvedSource{}, denied: map[learning.Source]bool{}}
	return projection.page(ctx, q, page)
}
func (a employeeRecalls) authorizeQuery(ctx context.Context, p iam.Principal, q learning.RecallQuery) error {
	if p.SubjectID == "" || p.IsService() || p.Status != iam.UserActive || !p.CanAccessWorkspace(q.WorkspaceID) {
		return employee.ErrForbidden
	}
	if q.Size < 1 || q.Size > 20 || q.EmployeeID == "" || q.WorkspaceID == "" {
		return employee.ErrInvalid
	}
	if _, err := api.ParseRecallTurnCursor(q.Cursor); err != nil {
		return employee.ErrInvalid
	}
	return a.authorizeDependencies(ctx, p, q)
}
func (a employeeRecalls) authorizeDependencies(ctx context.Context, p iam.Principal, q learning.RecallQuery) error {
	if a.chat == nil || a.personal == nil || a.learning == nil || a.employees == nil || a.sources == nil {
		return employee.ErrUnavailable
	}
	_, err := a.employees.Get(ctx, p, q.EmployeeID, employee.ExecutionScope{WorkspaceID: q.WorkspaceID})
	return err
}
func (r *recallProjection) page(ctx context.Context, q learning.RecallQuery, page api.RecallTurnPage) (learning.RecallPage, error) {
	out := learning.RecallPage{Items: []learning.RecallEvent{}, NextCursor: page.NextCursor, HasMore: page.HasMore}
	for _, turn := range page.Items {
		if turn.WorkspaceID != q.WorkspaceID {
			return out, employee.ErrUnavailable
		}
		err := r.reader.authorizeTurn(ctx, r.p, turn)
		if recallDenied(err) {
			continue
		}
		if err != nil {
			if errors.Is(err, chat.ErrAgentServerUnavailable) {
				return out, errors.Join(employee.ErrUnavailable, employee.ErrSourceRuntimeUnavailable)
			}
			return out, employee.ErrUnavailable
		}
		event, err := r.event(ctx, q.EmployeeID, turn)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, event)
	}
	return out, nil
}
func recallDenied(err error) bool {
	return errors.Is(err, employee.ErrForbidden) || errors.Is(err, employee.ErrNotFound) || errors.Is(err, chat.ErrForbidden) || errors.Is(err, chat.ErrNotFound)
}
func (a employeeRecalls) authorizeTurn(ctx context.Context, p iam.Principal, ref api.RecallTurn) error {
	d, err := a.chat.RecallConversation(ctx, p, ref.WorkspaceID, ref.ConversationID)
	if err != nil {
		return err
	}
	if d.Conversation.UserID != p.SubjectID || d.Conversation.WorkspaceID != ref.WorkspaceID || d.Conversation.ProjectID != ref.ProjectID {
		return employee.ErrForbidden
	}
	for _, turn := range d.Turns {
		if turn.ID == ref.TurnID {
			return a.authorizeGroupTurn(ctx, p, turn.Instructions)
		}
	}
	return employee.ErrNotFound
}
func (a employeeRecalls) authorizeGroupTurn(ctx context.Context, p iam.Principal, snapshot *chat.InstructionSnapshot) error {
	groupID, topic, err := recallGroupBinding(snapshot)
	if err != nil {
		return err
	}
	if groupID == "" {
		return nil
	}
	if a.groups == nil {
		return employee.ErrUnavailable
	}
	group, err := a.groups.GetTopic(ctx, p, groupID, topic)
	if errors.Is(err, groupchat.ErrForbidden) || errors.Is(err, groupchat.ErrNotFound) {
		return employee.ErrForbidden
	}
	if err != nil {
		return err
	}
	if !recallGroupPermitted(group, p, groupID, topic, snapshot) {
		return employee.ErrForbidden
	}
	return nil
}
func recallGroupBinding(snapshot *chat.InstructionSnapshot) (string, string, error) {
	if snapshot == nil {
		return "", "", nil
	}
	groupID, topic := "", ""
	for _, source := range snapshot.Sources {
		if !source.Enabled || source.Kind != "group_context_binding" {
			continue
		}
		if source.ID == "" || source.Version == "" {
			return "", "", employee.ErrForbidden
		}
		if conflictingRecallBinding(groupID, topic, source) {
			return "", "", employee.ErrForbidden
		}
		groupID, topic = source.ID, source.Version
	}
	if groupID == "" && unboundRecallGroup(snapshot) {
		return "", "", employee.ErrForbidden
	}
	return groupID, topic, nil
}
func unboundRecallGroup(snapshot *chat.InstructionSnapshot) bool {
	for _, source := range snapshot.Sources {
		if source.Enabled && (source.Kind == "group_context" || source.Kind == "group_employee_experience") {
			return true
		}
	}
	return false
}
func recallGroupPermitted(group groupchat.Group, p iam.Principal, id, topic string, snapshot *chat.InstructionSnapshot) bool {
	return group.ID == id && group.TopicID == topic && group.Membership.UserID == p.SubjectID && group.Membership.Read && groupHistoryPermitted(snapshot, group.Membership.HistoryFrom)
}
func (r *recallProjection) event(ctx context.Context, emp string, turn api.RecallTurn) (learning.RecallEvent, error) {
	event := learning.RecallEvent{ID: "accepted:" + turn.TurnID, EmployeeID: emp, WorkspaceID: turn.WorkspaceID, ProjectID: turn.ProjectID, ConversationID: turn.ConversationID, TurnID: turn.TurnID, ThreadID: turn.ThreadID, Query: chat.VisibleMessageBody(turn.Query), CreatedAt: turn.CreatedAt, MemoryStatus: "not_recorded", ExperienceStatus: "not_recorded", Selected: []learning.RecallSelection{}}
	if err := r.memory(ctx, &event, turn); err != nil {
		return event, err
	}
	if err := r.appendExperiences(ctx, emp, turn, &event); err != nil {
		return event, err
	}

	return event, nil
}
func (r *recallProjection) appendExperiences(ctx context.Context, emp string, turn api.RecallTurn, event *learning.RecallEvent) error {
	found := false
	for _, source := range turn.Sources {
		if !recallExperienceSource(source) {
			continue
		}
		found = true
		selection, err := r.frozenExperience(ctx, emp, source)
		if err != nil {
			return err
		}
		if selection.SourceState == "unavailable" {
			event.ExperienceStatus = "unavailable"
		} else if selection.SourceState == "available" && event.ExperienceStatus != "unavailable" {
			event.ExperienceStatus = "recorded"
		}
		event.Selected = append(event.Selected, selection)
	}
	if !found && recallHasIdentity(turn.Sources, emp) {
		event.ExperienceStatus = "recorded"
	}
	return nil
}
func (r *recallProjection) frozenExperience(ctx context.Context, emp string, source api.InstructionSource) (learning.RecallSelection, error) {
	revision, err := strconv.ParseUint(source.Version, 10, 64)
	if err != nil || revision == 0 {
		return learning.RecallSelection{}, employee.ErrUnavailable
	}
	selection, err := r.experience(ctx, emp, source.ID, revision)
	if err != nil {
		return selection, err
	}
	if selection.Title != "" {
		selection.Title, selection.Content = source.Name, source.Content
	}
	return selection, nil
}
func (r *recallProjection) memory(ctx context.Context, event *learning.RecallEvent, turn api.RecallTurn) error {
	if turn.PersonalMemorySnapshotID == chat.SharedContextSnapshotID {
		event.MemoryStatus = "paused"
		return nil
	}
	snapshot, found, err := r.personalSnapshot(ctx, turn)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}

	if snapshot.Paused {
		event.MemoryStatus = "paused"
		return nil
	}
	if snapshot.RecallEventID == "" {
		return nil
	}
	record, err := r.reader.personal.GetRecallEvent(ctx, r.p, snapshot.RecallEventID)
	if errors.Is(err, personal.ErrNotFound) {
		return nil
	}
	if err != nil {
		return employee.ErrUnavailable
	}
	event.MemoryStatus, event.PersonalRecallEventID = "recorded", record.ID
	event.RetrievalBackend = record.RetrievalBackend
	for _, item := range record.Selected {
		source := item.Source
		event.Selected = append(event.Selected, learning.RecallSelection{Kind: "memory", ID: item.ID, Revision: item.Revision, Title: item.Title, Content: item.Content, Reason: item.Reason, Layer: item.Layer, Source: &source})
	}
	return nil
}

func (r *recallProjection) personalSnapshot(ctx context.Context, turn api.RecallTurn) (personal.Snapshot, bool, error) {
	if turn.PersonalMemorySnapshotID == "" {
		return personal.Snapshot{}, false, nil
	}
	snapshot, err := r.reader.personal.GetSnapshot(ctx, r.p, turn.PersonalMemorySnapshotID)
	if errors.Is(err, personal.ErrNotFound) {
		return snapshot, false, nil
	}
	if err != nil {
		return snapshot, false, employee.ErrUnavailable
	}
	if turn.PersonalMemorySnapshotSHA256 != "" && snapshot.SHA256 != turn.PersonalMemorySnapshotSHA256 {
		return snapshot, false, employee.ErrUnavailable
	}
	return snapshot, true, nil
}

func conflictingRecallBinding(group, topic string, source api.InstructionSource) bool {
	return group != "" && (group != source.ID || topic != source.Version)
}

func recallHasIdentity(sources []api.InstructionSource, emp string) bool {
	for _, source := range sources {
		if source.Enabled && source.Kind == "employee_identity" && source.ID == emp {
			return true
		}
	}
	return false
}

func recallExperienceSource(source api.InstructionSource) bool {
	return source.Enabled && (source.Kind == "employee_experience" || source.Kind == "group_employee_experience")
}
