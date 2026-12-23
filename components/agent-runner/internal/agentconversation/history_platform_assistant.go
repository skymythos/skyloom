package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const latestPlatformAssistantSQL = `SELECT id,document FROM turns WHERE conversation=?1
 AND json_extract(document,'$.workspaceId')=?2 AND json_extract(document,'$.userId')=?3
 AND (SELECT count(*) FROM json_each(document,'$.instructions.sources') WHERE json_extract(value,'$.kind')='employee_assignment')=1
 AND EXISTS (SELECT 1 FROM json_each(document,'$.instructions.sources') WHERE json_extract(value,'$.kind')='employee_assignment'
  AND json_extract(value,'$.id')=?4 AND json_extract(value,'$.version')='1' AND json_extract(value,'$.enabled')=1)
 ORDER BY ordinal DESC,id DESC LIMIT 1`

// addPlatformAssistantObservation 与用量证据共用快照，只附加最近一次可信点名的脱敏身份。
func addPlatformAssistantObservation(ctx context.Context, tx *sql.Tx, conversation api.Conversation, observations *api.HistoryObservations) error {
	turn, err := readPlatformAssistantObservation(ctx, tx, conversation)
	if err != nil || turn == nil {
		return err
	}
	return mergePlatformAssistantObservation(observations, *turn)
}

func readPlatformAssistantObservation(ctx context.Context, tx *sql.Tx, conversation api.Conversation) (*api.Turn, error) {
	var id string
	var raw []byte
	err := tx.QueryRowContext(ctx, latestPlatformAssistantSQL, conversation.ID, conversation.WorkspaceID, conversation.UserID, api.PlatformAssistantEmployeeID).Scan(&id, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var turn api.Turn
	if json.Unmarshal(raw, &turn) != nil || turn.ID != id || turn.ConversationID != conversation.ID || turn.WorkspaceID != conversation.WorkspaceID || turn.UserID != conversation.UserID || turn.CreatedAt.IsZero() {
		return nil, ErrInvalid
	}
	source, ok := api.PlatformAssistantAssignment(turn.Instructions)
	if !ok {
		return nil, ErrInvalid
	}
	safe := api.InstructionSource{Kind: source.Kind, ID: source.ID, Name: source.Name, Version: source.Version, Enabled: true}
	return &api.Turn{ID: id, Status: turn.Status, CreatedAt: turn.CreatedAt, UpdatedAt: turn.UpdatedAt, UserID: turn.UserID, WorkspaceID: turn.WorkspaceID, ConversationID: turn.ConversationID, Instructions: &api.InstructionSnapshot{Sources: []api.InstructionSource{safe}}}, nil
}

func mergePlatformAssistantObservation(observations *api.HistoryObservations, turn api.Turn) error {
	for i := range observations.Turns {
		if observations.Turns[i].ID != turn.ID {
			continue
		}
		observations.Turns[i].CreatedAt, observations.Turns[i].UpdatedAt = turn.CreatedAt, turn.UpdatedAt
		observations.Turns[i].UserID, observations.Turns[i].WorkspaceID, observations.Turns[i].ConversationID = turn.UserID, turn.WorkspaceID, turn.ConversationID
		if observations.Turns[i].Instructions == nil {
			return ErrInvalid
		}
		for j := range observations.Turns[i].Instructions.Sources {
			if observations.Turns[i].Instructions.Sources[j].Kind == "employee_assignment" {
				observations.Turns[i].Instructions.Sources[j] = turn.Instructions.Sources[0]
			}
		}
		return nil
	}
	observations.Turns = append(observations.Turns, turn)
	return nil
}
