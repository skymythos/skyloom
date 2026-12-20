package employeelearning

import (
	"context"
	"encoding/json"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personal "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

// RecallQueries 只读投影已接受 Turn 的精确记忆与经验引用，不创建新的召回或提炼事实。
type RecallQueries interface {
	Recalls(context.Context, iam.Principal, RecallQuery) (RecallPage, error)
}
type RecallQuery struct {
	WorkspaceID string
	EmployeeID  string
	Cursor      string
	Size        int
}
type RecallPage struct {
	Items      []RecallEvent `json:"items"`
	NextCursor string        `json:"nextCursor,omitempty"`
	HasMore    bool          `json:"hasMore"`
}
type RecallEvent struct {
	ID                    string            `json:"id"`
	EmployeeID            string            `json:"employeeId"`
	WorkspaceID           string            `json:"workspaceId"`
	ProjectID             string            `json:"projectId,omitempty"`
	ConversationID        string            `json:"conversationId"`
	TurnID                string            `json:"turnId"`
	ThreadID              string            `json:"threadId,omitempty"`
	Query                 string            `json:"query"`
	CreatedAt             time.Time         `json:"createdAt"`
	PersonalRecallEventID string            `json:"personalRecallEventId,omitempty"`
	MemoryStatus          string            `json:"memoryStatus"`
	ExperienceStatus      string            `json:"experienceStatus"`
	Selected              []RecallSelection `json:"selected"`
	RetrievalBackend      string            `json:"retrievalBackend,omitempty"`
}
type RecallSelection struct {
	Kind           string              `json:"kind"`
	ID             string              `json:"id"`
	Revision       uint64              `json:"revision"`
	Title          string              `json:"title"`
	Content        string              `json:"content,omitempty"`
	Reason         string              `json:"reason,omitempty"`
	Layer          personal.Layer      `json:"layer,omitempty"`
	Source         *personal.Source    `json:"source,omitempty"`
	ExperienceKind string              `json:"experienceKind,omitempty"`
	State          string              `json:"state,omitempty"`
	SourceState    string              `json:"sourceState,omitempty"`
	Verification   *RecallVerification `json:"verification,omitempty"`
	Sources        []RecallEvidence    `json:"sources,omitempty"`
}
type RecallVerification struct {
	State             string   `json:"state"`
	ValidationWorkIDs []string `json:"validationWorkIds,omitempty"`
}
type RecallEvidence struct {
	ID            string     `json:"id"`
	WorkID        string     `json:"workId,omitempty"`
	Source        Source     `json:"source"`
	Outcome       string     `json:"outcome,omitempty"`
	TestsExecuted bool       `json:"testsExecuted"`
	CapturedAt    *time.Time `json:"capturedAt,omitempty"`
	Role          string     `json:"role"`
}

// MarshalJSON 保持 oneOf：经验的空来源始终为 []，记忆不携带经验字段。
func (v RecallSelection) MarshalJSON() ([]byte, error) {
	type wire RecallSelection
	if v.Kind == "experience" {
		sources := v.Sources
		if sources == nil {
			sources = []RecallEvidence{}
		}
		return json.Marshal(struct {
			wire
			Sources []RecallEvidence `json:"sources"`
		}{wire(v), sources})
	}
	return json.Marshal(wire(v))
}
