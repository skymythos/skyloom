package agentconversationv1

import "testing"

func TestQueueEditorFenceSurvivesPauseAndRejectsStaleCommands(t *testing.T) {
	state, err := NextQueueState(QueueState{}, QueueControl{Action: "begin_edit", TurnID: "queued", ExpectedQueueRevision: 1})
	if err != nil || state.EditingTurnID != "queued" || state.Revision != 2 {
		t.Fatal(state, err)
	}
	for _, action := range []string{"pause", "resume"} {
		state, err = NextQueueState(state, QueueControl{Action: action, ExpectedQueueRevision: state.Revision})
		if err != nil || state.EditingTurnID != "queued" {
			t.Fatal("editor fence lost", state, err)
		}
	}
	for _, command := range []QueueControl{{Action: "insert", TurnID: "queued", ExpectedQueueRevision: state.Revision}, {Action: "begin_edit", TurnID: "other", ExpectedQueueRevision: state.Revision}, {Action: "end_edit", TurnID: "other", ExpectedQueueRevision: state.Revision}, {Action: "pause", ExpectedQueueRevision: 1}, {Action: "unknown", ExpectedQueueRevision: state.Revision}} {
		result, err := NextQueueState(state, command)
		if err == nil || result != state {
			t.Fatal("invalid command changed queue", result, err)
		}
	}
	state, err = NextQueueState(state, QueueControl{Action: "end_edit", TurnID: "queued", ExpectedQueueRevision: state.Revision})
	if err != nil || state.EditingTurnID != "" {
		t.Fatal(state, err)
	}
	state, err = NextQueueState(state, QueueControl{Action: "insert", TurnID: "queued", ExpectedQueueRevision: state.Revision})
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"begin_edit", "end_edit", "insert"} {
		if _, err = NextQueueState(state, QueueControl{Action: action, ExpectedQueueRevision: state.Revision}); err == nil {
			t.Fatal("empty target accepted")
		}
	}
}
