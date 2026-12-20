package taskcontract

import (
	"context"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"time"
)

// ConversationArchive 是 Task 的单个逻辑对话文件；正文存于对象存储，PG 只保留既有快照定位。
type ConversationArchive struct {
	ContentVersion      int               `json:"contentVersion,omitempty"`
	Version             int               `json:"version"`
	TaskID              string            `json:"taskId"`
	WorkspaceID         string            `json:"workspaceId"`
	ExecutionGeneration int               `json:"executionGeneration"`
	ExportedAt          time.Time         `json:"exportedAt"`
	ThroughSequence     uint64            `json:"throughSequence"`
	Complete            bool              `json:"complete"`
	Messages            []ArchivedMessage `json:"messages"`
}

type ArchivedMessage struct {
	Content             []contentv1.Part `json:"content,omitempty"`
	ContentRevision     uint64           `json:"contentRevision,omitempty"`
	ID                  string           `json:"id"`
	Sequence            uint64           `json:"sequence"`
	Role                string           `json:"role"`
	WorkNodeID          string           `json:"workNodeId,omitempty"`
	SessionID           string           `json:"sessionId,omitempty"`
	Attempt             int              `json:"attempt,omitempty"`
	ExecutionGeneration int              `json:"executionGeneration"`
	Text                string           `json:"text"`
	At                  time.Time        `json:"at"`
}

type ConversationArchiveView struct {
	Status     string               `json:"status"`
	SnapshotID string               `json:"snapshotId,omitempty"`
	SHA256     string               `json:"sha256,omitempty"`
	Document   *ConversationArchive `json:"document,omitempty"`
}

type ConversationArchiveService interface {
	GetConversationArchive(context.Context, string, string) (ConversationArchiveView, error)
}
