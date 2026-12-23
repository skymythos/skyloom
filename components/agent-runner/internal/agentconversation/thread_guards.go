package agentconversation

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (s *Store) writableThread(ctx context.Context, query queryer, workspace, id string) error {
	return s.threadWritable(ctx, query, workspace, id, false)
}

// threadWritable 保持受理后的工作可继续；关闭仅拒绝新用户输入。
func (s *Store) threadWritable(ctx context.Context, query queryer, workspace, id string, accepted bool) error {
	thread, err := s.thread(ctx, query, workspace, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if thread.State != api.ThreadActive || (!accepted && thread.Archived) {
		return ErrConflict
	}
	return nil
}

func (s *Store) authorizeMemberThread(ctx context.Context, tx *sql.Tx, kind string, member memberDocument) error {
	if kind == "event" || member.Status != "working" && member.Status != "pending" {
		return nil
	}
	err := s.writableThread(ctx, tx, member.WorkspaceID, member.ConversationID)
	if err == nil || !errors.Is(err, ErrConflict) {
		return err
	}
	return s.authorizeClosedMemberContinuation(ctx, tx, kind, member)
}

func threadDeletionAllowed(ctx context.Context, tx *sql.Tx, id string) error {
	var count int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM project_threads WHERE id=? OR parent=?`, id, id).Scan(&count)
	if err != nil {
		return err
	}
	if count > 0 {
		return ErrConflict
	}
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM projects WHERE json_extract(document,'$.mainConversationId')=?`, id).Scan(&count)
	if err == nil && count > 0 {
		return ErrConflict
	}
	return err
}

func (s *Store) freezeThreadInstructions(ctx context.Context, tx *sql.Tx, conversation api.Conversation, snapshot *api.InstructionSnapshot) (*api.InstructionSnapshot, error) {
	if conversation.ThreadID == "" {
		return snapshot, nil
	}
	thread, err := s.thread(ctx, tx, conversation.WorkspaceID, conversation.ID)
	if err != nil {
		return snapshot, err
	}
	result := &api.InstructionSnapshot{CapturedAt: time.Now().UTC(), Sources: []api.InstructionSource{}}
	if snapshot != nil {
		result.CapturedAt = snapshot.CapturedAt
		for _, source := range snapshot.Sources {
			if source.Kind != "project" {
				result.Sources = append(result.Sources, source)
			}
		}
	}
	project := thread.Context.Project
	result.Sources = append(result.Sources, api.InstructionSource{Kind: "project", ID: project.ID, Name: project.Name, Version: strconv.FormatUint(project.Revision, 10), Content: project.Instructions, Enabled: true})
	return result, nil
}

func (s *Store) renameThread(ctx context.Context, tx *sql.Tx, conversation api.Conversation) error {
	if conversation.ThreadID == "" && conversation.ProjectID == "" {
		return nil
	}
	thread, err := s.thread(ctx, tx, conversation.WorkspaceID, conversation.ID)
	if errors.Is(err, ErrNotFound) && conversation.ThreadID == "" {
		return nil
	}
	if err != nil {
		return err
	}
	if thread.State != api.ThreadActive {
		return ErrConflict
	}
	thread.Title, thread.UpdatedAt = conversation.Title, conversation.UpdatedAt
	thread.Revision++
	return saveThread(ctx, tx, thread)
}

func (s *Store) resetThreadReview(ctx context.Context, tx *sql.Tx, c api.Conversation) error {
	if c.ThreadID == "" {
		return nil
	}
	thread, err := s.thread(ctx, tx, c.WorkspaceID, c.ID)
	if err != nil || thread.ReviewStatus == api.ThreadReviewPending {
		return err
	}
	thread.ReviewStatus, thread.ReviewNote = api.ThreadReviewPending, ""
	thread.Revision++
	thread.UpdatedAt = time.Now().UTC()
	return saveThread(ctx, tx, thread)
}

func (s *Store) threadRuntimeContext(ctx context.Context, workspace string, conversation api.Conversation) (api.ProjectContext, error) {
	if conversation.ThreadID == "" {
		return s.ProjectContext(ctx, workspace, conversation.ProjectID)
	}
	thread, err := s.Thread(ctx, workspace, conversation.ID)
	value := thread.Context
	value.Project.RootPath = thread.RootPath
	if thread.Objective != "" {
		value.Project.Instructions += "\nThread 目标（参考任务）：" + strconv.Quote(thread.Objective)
	}
	return value, err
}

// authorizeClosedMemberContinuation 只恢复已存在的同次成员调用，不因关闭而新增调用或切换来源。
func (s *Store) authorizeClosedMemberContinuation(ctx context.Context, tx *sql.Tx, kind string, next memberDocument) error {
	if kind != "member" || next.LastInvocationID == "" {
		return ErrConflict
	}
	_, old, err := s.readMember(ctx, tx, kind, next.ID)
	if err != nil {
		return err
	}
	if !sameMemberInvocation(old, next) {
		return ErrConflict
	}
	if !continuingMemberStatus(old.Status) {
		return ErrConflict
	}
	source := memberInvocationSource(next)
	if source == "" {
		return ErrConflict
	}
	turn, err := s.turn(ctx, tx, next.WorkspaceID, next.ConversationID, source)
	if err != nil {
		return err
	}
	th, err := s.thread(ctx, tx, next.WorkspaceID, next.ConversationID)
	if err != nil {
		return err
	}
	if !currentMemberGeneration(th, turn) {
		return ErrConflict
	}
	return s.threadWritable(ctx, tx, next.WorkspaceID, next.ConversationID, true)
}

func sameMemberInvocation(old, next memberDocument) bool {
	return old.ConversationID == next.ConversationID && old.WorkspaceID == next.WorkspaceID && old.LastInvocationID == next.LastInvocationID && old.LastInvocationTurnID == next.LastInvocationTurnID && old.InvocationTurnID == next.InvocationTurnID
}
func continuingMemberStatus(status string) bool {
	switch status {
	case "working", "pending", "input_required":
		return true
	default:
		return false
	}
}
func currentMemberGeneration(th api.Thread, turn api.Turn) bool {
	return turn.Status != "canceled" && (th.Kind == "discussion" || turn.WorkItemID == th.WorkItemID && turn.ExecutionGeneration == th.ExecutionGeneration && turn.RequirementsRevision == th.RequirementsRevision)
}

func memberInvocationSource(member memberDocument) string {
	if member.LastInvocationTurnID != "" {
		return member.LastInvocationTurnID
	}
	return member.InvocationTurnID
}
