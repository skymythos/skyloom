package runnerv1

import (
	"encoding/json"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
)

type SessionQueueItem struct {
	Target        *taskworkspace.Scope `json:"target,omitempty"`
	RequestSHA256 string               `json:"requestSha256,omitempty"`
	ID            string               `json:"id"`
	Text          string               `json:"text"`
	Revision      uint64               `json:"revision"`
	Status        string               `json:"status"`
	Model         json.RawMessage      `json:"model,omitempty"`
}

type SessionQueue struct {
	api.QueueState
	WorkspaceID string             `json:"workspaceId"`
	TaskID      string             `json:"taskId"`
	WorkNodeID  string             `json:"workNodeId"`
	SessionID   string             `json:"sessionId"`
	Items       []SessionQueueItem `json:"items"`
}

type SessionQueueControl struct {
	ExpectedCurrentSessionID string `json:"expectedCurrentSessionId,omitempty"`
	ExpectedAttempt          int    `json:"expectedAttempt,omitempty"`
	api.QueueControl
	Text              string `json:"text,omitempty"`
	ExpectedSessionID string `json:"expectedSessionId"`
}
