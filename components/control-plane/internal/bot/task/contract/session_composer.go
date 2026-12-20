package taskcontract

import (
	"context"
	"encoding/json"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	queueapi "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type SessionComposerMessage struct {
	WorkspaceID                 string                    `json:"workspaceId"`
	TaskID                      string                    `json:"taskId"`
	WorkNodeID                  string                    `json:"workNodeId"`
	SessionID                   string                    `json:"sessionId"`
	ExpectedAttempt             int                       `json:"expectedAttempt"`
	ExpectedExecutionGeneration uint64                    `json:"expectedExecutionGeneration"`
	ExpectedRuntimeGeneration   int                       `json:"expectedRuntimeGeneration"`
	MessageID                   string                    `json:"messageId"`
	Message                     string                    `json:"message"`
	ModelRef                    *ModelRef                 `json:"modelRef,omitempty"`
	Composer                    *native.ComposerSelection `json:"composer,omitempty"`
	Force                       bool                      `json:"force,omitempty"`
}

type SessionComposerQuery struct {
	WorkspaceID, TaskID, WorkNodeID, SessionID, Kind string
	ModelRef                                         *ModelRef
}
type SessionComposerControl struct {
	WorkspaceID string `json:"workspaceId"`
	TaskID      string `json:"taskId"`
	WorkNodeID  string `json:"workNodeId"`
	queueapi.SessionQueueControl
}

type SessionComposerService interface {
	SendComposerMessage(context.Context, iam.Principal, SessionComposerMessage) (queueapi.SessionQueue, error)
	ControlSessionQueue(context.Context, iam.Principal, SessionComposerControl) (queueapi.SessionQueue, error)
	ReadSessionComposer(context.Context, iam.Principal, SessionComposerQuery) (json.RawMessage, error)
}

type SessionComposerResolver interface {
	ResolveSessionComposer(context.Context, iam.Principal, string, string, *native.ComposerSelection) (native.ComposerRuntime, error)
}

// SessionMembersResolver prepares a scoped bridge; dispatch occurs at queue delivery.
type SessionMembersResolver interface {
	OpenSessionMembers(context.Context, iam.Principal, SessionComposerMessage, ModelSelection) (*native.MCPServer, error)
}
