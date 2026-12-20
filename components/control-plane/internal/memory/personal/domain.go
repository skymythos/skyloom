// Package personalmemory owns user-scoped collaboration preferences, reusable
// expertise, identity/goals, and Agent Profiles. It is intentionally separate
// from Project Knowledge and raw Session archives.
package personalmemory

import (
	"errors"
	"strings"
	"time"
)

var (
	ErrInvalid          = errors.New("personal memory input is invalid")
	ErrForbidden        = errors.New("personal memory access is forbidden")
	ErrNotFound         = errors.New("personal memory record not found")
	ErrRevisionConflict = errors.New("personal memory revision conflicts with current state")
	ErrUnavailable      = errors.New("personal memory service is unavailable")
	ErrSensitive        = errors.New("personal memory contains sensitive material")
)

type Category string

const (
	CategoryPreference   Category = "preference"
	CategoryExpertise    Category = "expertise"
	CategoryIdentityGoal Category = "identity_goal"
)

// Layer describes the lifecycle and recall contract of a memory object. L0 is
// intentionally absent: transient prompt material is a projection, not a
// durable memory record.
type Layer string

const (
	LayerSemantic Layer = "semantic"
)

type Scope string

const (
	ScopeConversation Scope = "conversation"
	ScopeTask         Scope = "task"
)

type Source struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	Kind        string `json:"kind"`
	Label       string `json:"label"`
	URI         string `json:"uri,omitempty"`
}

// ValidateMemoryContent 是跨边界写入前的窄验证口；调用方不得绕过敏感内容和长度限制。
func ValidateMemoryContent(title, content string) error {
	title, content = strings.TrimSpace(title), strings.TrimSpace(content)
	if title == "" || content == "" || len(title) > maxTitleBytes || len(content) > maxContentBytes || containsSensitive(title+"\n"+content) {
		return ErrInvalid
	}
	return nil
}

type Memory struct {
	ExpirationDate string   `json:"expirationDate,omitempty"`
	ID             string   `json:"id"`
	UserID         string   `json:"-"`
	Category       Category `json:"category"`
	Layer          Layer    `json:"layer"`

	Title    string `json:"title"`
	Content  string `json:"content"`
	Source   Source `json:"source"`
	Revision uint64 `json:"revision"`
	Enabled  bool   `json:"enabled"`

	Provenance *MemoryProvenance `json:"provenance,omitempty"`
	CreatedAt  time.Time         `json:"createdAt"`
	UpdatedAt  time.Time         `json:"updatedAt"`
}

type RecallItem struct {
	ID       string   `json:"id"`
	Revision uint64   `json:"revision"`
	Layer    Layer    `json:"layer"`
	Category Category `json:"category,omitempty"`
	Title    string   `json:"title"`
	Content  string   `json:"content"`
	Source   Source   `json:"source"`
	Reason   string   `json:"reason"`
}

type RecallEvent struct {
	ID       string       `json:"id"`
	UserID   string       `json:"-"`
	Query    string       `json:"query"`
	Scope    Scope        `json:"scope,omitempty"`
	ScopeID  string       `json:"scopeId,omitempty"`
	Selected []RecallItem `json:"selected"`

	RetrievalBackend string `json:"retrievalBackend"`

	CreatedAt time.Time `json:"createdAt"`
}

type RecallRequest struct {
	Limit   uint   `json:"limit,omitempty"`
	Query   string `json:"query"`
	Scope   Scope  `json:"scope,omitempty"`
	ScopeID string `json:"scopeId,omitempty"`
}

type RecallResult struct {
	Items []RecallItem `json:"items"`
	Event RecallEvent  `json:"event"`
}

type AgentProfile struct {
	ID                   string    `json:"id"`
	UserID               string    `json:"-"`
	Name                 string    `json:"name"`
	Role                 string    `json:"role"`
	BehaviorInstructions string    `json:"behaviorInstructions"`
	LongTermGoals        []string  `json:"longTermGoals"`
	Revision             uint64    `json:"revision"`
	Default              bool      `json:"default"`
	Archived             bool      `json:"archived"`
	CreatedAt            time.Time `json:"createdAt"`
	UpdatedAt            time.Time `json:"updatedAt"`
}

type Settings struct {
	UserID                 string    `json:"-"`
	Paused                 bool      `json:"paused"`
	WorkflowLearningPaused bool      `json:"workflowLearningPaused"`
	DefaultProfileID       string    `json:"defaultProfileId,omitempty"`
	Revision               uint64    `json:"revision"`
	UpdatedAt              time.Time `json:"updatedAt"`
}

type SnapshotEntry struct {
	MemoryID string   `json:"memoryId"`
	Revision uint64   `json:"revision"`
	Layer    Layer    `json:"layer"`
	Category Category `json:"category"`
	Title    string   `json:"title"`
	Content  string   `json:"content"`
	Source   Source   `json:"source"`
	Reason   string   `json:"reason,omitempty"`
}

type ProfileSnapshot struct {
	ProfileID            string   `json:"profileId"`
	Revision             uint64   `json:"revision"`
	Name                 string   `json:"name"`
	Role                 string   `json:"role"`
	BehaviorInstructions string   `json:"behaviorInstructions"`
	LongTermGoals        []string `json:"longTermGoals"`
}

type Snapshot struct {
	ID                     string           `json:"snapshotId"`
	UserID                 string           `json:"-"`
	SHA256                 string           `json:"sha256"`
	RecallEventID          string           `json:"recallEventId,omitempty"`
	Paused                 bool             `json:"paused"`
	WorkflowLearningPaused bool             `json:"workflowLearningPaused"`
	Summary                string           `json:"summary"`
	Profile                *ProfileSnapshot `json:"profile,omitempty"`
	Entries                []SnapshotEntry  `json:"entries"`
	CreatedAt              time.Time        `json:"createdAt"`
}

type Overview struct {
	Settings Settings       `json:"settings"`
	Profiles []AgentProfile `json:"profiles"`
}

type SaveMemoryRequest struct {
	ExpirationDate *string  `json:"expirationDate,omitempty"`
	ID             string   `json:"id,omitempty"`
	Category       Category `json:"category"`
	Title          string   `json:"title"`
	Content        string   `json:"content"`

	ExpectedRevision uint64 `json:"expectedRevision"`
}

type SetMemoryStateRequest struct {
	ID string `json:"id"`

	Enabled          bool   `json:"enabled"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type DeleteMemoryRequest struct {
	ID               string `json:"id"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type RestoreMemoryRequest struct {
	ID               string `json:"id"`
	Revision         uint64 `json:"revision"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type SaveSettingsRequest struct {
	Paused                 bool   `json:"paused"`
	WorkflowLearningPaused bool   `json:"workflowLearningPaused"`
	DefaultProfileID       string `json:"defaultProfileId,omitempty"`
	ExpectedRevision       uint64 `json:"expectedRevision"`
}

type SaveProfileRequest struct {
	ID                   string   `json:"id,omitempty"`
	Name                 string   `json:"name"`
	Role                 string   `json:"role"`
	BehaviorInstructions string   `json:"behaviorInstructions"`
	LongTermGoals        []string `json:"longTermGoals"`
	Archived             bool     `json:"archived"`
	MakeDefault          bool     `json:"makeDefault"`
	ExpectedRevision     uint64   `json:"expectedRevision"`
}

type CreateSnapshotRequest struct {
	ProfileID string `json:"profileId,omitempty"`
	Query     string `json:"query"`
	Scope     Scope  `json:"scope,omitempty"`
	ScopeID   string `json:"scopeId,omitempty"`
}
