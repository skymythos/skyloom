package agentconversationv1

import "errors"

type QueueState struct {
	Revision      uint64 `json:"revision"`
	Paused        bool   `json:"paused"`
	EditingTurnID string `json:"editingTurnId,omitempty"`
}

type QueueControl struct {
	Action                string `json:"action"`
	TurnID                string `json:"turnId,omitempty"`
	ExpectedRevision      uint64 `json:"expectedRevision,omitempty"`
	ExpectedQueueRevision uint64 `json:"expectedQueueRevision"`
}

func NextQueueState(state QueueState, command QueueControl) (QueueState, error) {
	if state.Revision == 0 {
		state.Revision = 1
	}
	if command.ExpectedQueueRevision != state.Revision {
		return state, errors.New("conflict")
	}
	next, err := applyQueueCommand(state, command)
	if err != nil {
		return state, err
	}
	next.Revision++
	return next, nil
}

func applyQueueCommand(state QueueState, command QueueControl) (QueueState, error) {
	switch command.Action {
	case "pause":
		state.Paused = true
	case "resume":
		state.Paused = false
	case "begin_edit", "end_edit":
		return applyQueueEdit(state, command)
	case "insert":
		if command.TurnID == "" || state.EditingTurnID != "" {
			return state, errors.New("conflict")
		}
	default:
		return state, errors.New("invalid")
	}
	return state, nil
}

func applyQueueEdit(state QueueState, command QueueControl) (QueueState, error) {
	if command.Action == "begin_edit" {
		if command.TurnID == "" || state.EditingTurnID != "" {
			return state, errors.New("conflict")
		}
		state.EditingTurnID = command.TurnID
	} else {
		if state.EditingTurnID != command.TurnID || command.TurnID == "" {
			return state, errors.New("conflict")
		}
		state.EditingTurnID = ""
	}
	return state, nil
}
