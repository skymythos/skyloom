package taskqueue

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type FollowupQuery struct {
	WorkspaceID string        `json:"workspaceId"`
	Items       []FollowupRef `json:"items"`
}

type FollowupRef struct {
	TaskID     string `json:"taskId"`
	QuestionID string `json:"questionId,omitempty"`
}

type FollowupStatus struct {
	TaskID          string `json:"taskId"`
	QuestionID      string `json:"questionId,omitempty"`
	State           string `json:"state"`
	Status          string `json:"status,omitempty"`
	QuestionState   string `json:"questionState,omitempty"`
	QuestionSummary string `json:"questionSummary,omitempty"`
}

func (q FollowupQuery) Valid() bool {
	if !validFollowupID(q.WorkspaceID) || len(q.Items) < 1 || len(q.Items) > 50 {
		return false
	}
	for _, item := range q.Items {
		if !validFollowupID(item.TaskID) || (item.QuestionID != "" && !validFollowupID(item.QuestionID)) {
			return false
		}
	}
	return true
}

func validFollowupID(value string) bool {
	return value != "" && !strings.ContainsRune(value, 0) && strings.TrimSpace(value) == value && utf8.RuneCountInString(value) <= 256
}

func (s Store) ListFollowups(ctx context.Context, owner string, q FollowupQuery) ([]FollowupStatus, error) {
	if strings.TrimSpace(owner) == "" || !q.Valid() {
		return nil, ErrInvalid
	}
	if s.Pool == nil {
		return nil, errors.New("task queue PostgreSQL pool is unavailable")
	}
	questionsByTask := make(map[string][]string, len(q.Items))
	for _, ref := range q.Items {
		questions := questionsByTask[ref.TaskID]
		if ref.QuestionID != "" {
			questions = append(questions, ref.QuestionID)
		}
		questionsByTask[ref.TaskID] = questions
	}
	snapshots, err := remotetask.QueueFollowupSnapshots(ctx, s.Pool, q.WorkspaceID, owner, questionsByTask)
	if err != nil {
		return nil, err
	}
	results := make([]FollowupStatus, 0, len(q.Items))
	for _, ref := range q.Items {
		snapshot, found := snapshots[ref.TaskID]
		results = append(results, projectFollowup(ref, snapshot, found))
	}
	return results, nil
}

func projectFollowup(ref FollowupRef, snapshot remotetask.QueueFollowupSnapshot, found bool) FollowupStatus {
	result := FollowupStatus{TaskID: ref.TaskID, QuestionID: ref.QuestionID, State: "missing"}
	if !found {
		return result
	}
	result.State = "unavailable"
	if snapshot.Status == "" {
		return result
	}
	if ref.QuestionID != "" {
		question := snapshot.Questions[ref.QuestionID]
		switch question.State {
		case uq.StatePending, uq.StateAnswered, uq.StateDeclined, uq.StateCancelled, uq.StateTimedOut:
			result.QuestionState, result.QuestionSummary = question.State, question.Summary
		default:
			return result
		}
	}
	result.State, result.Status = "known", string(snapshot.Status)
	return result
}
