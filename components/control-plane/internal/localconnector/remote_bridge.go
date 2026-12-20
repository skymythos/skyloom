package localconnector

import (
	"context"
	"encoding/json"
	"errors"
)

var (
	ErrRemoteBridgeUnavailable = errors.New("remote workspace bridge unavailable")
	ErrRemoteForbidden         = errors.New("remote workspace access forbidden")
	ErrRemoteConflict          = errors.New("remote workspace conflict")
)

type RemoteWorkspaceEvent struct {
	ConversationID string          `json:"conversationId"`
	WorkspaceID    string          `json:"workspaceId"`
	Cursor         uint64          `json:"cursor"`
	TurnID         string          `json:"turnId,omitempty"`
	Sequence       uint64          `json:"sequence,omitempty"`
	Type           string          `json:"type"`
	Data           json.RawMessage `json:"data,omitempty"`
}

type RemoteWorkspaceBridge interface {
	HandleRemoteRPC(ctx context.Context, userID, method string, params json.RawMessage) (json.RawMessage, error)
	SubscribeRemoteEvents(ctx context.Context, userID string, params json.RawMessage) ([]RemoteWorkspaceEvent, <-chan RemoteWorkspaceEvent, func(), error)
}
