package workspaceagent_test

import (
	"encoding/json"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func deliveredSourceMessage(id, turn, state string) workspaceagent.Message {
	now := time.Now().UTC()
	return workspaceagent.Message{CreatedAt: now, DeliveredAt: &now, ID: id, TurnID: turn, Role: "user", Action: "main_input", Text: id,
		MainInput: &api.MainInputReceipt{ID: "input-" + id, MessageID: id, TurnID: turn, State: state}}
}

func TestMainInputSourceUsesOnlyConsumedAuthoritativeMessage(t *testing.T) {
	source := workspaceagent.Turn{ID: "root", MessageID: "original", Text: "original", WorkspaceID: "workspace"}
	delivered := deliveredSourceMessage("consumed", source.ID, api.MainInputDelivered)
	for _, mutate := range []func(*workspaceagent.Message){
		func(m *workspaceagent.Message) { m.MainInput.State = api.MainInputAccepted },
		func(m *workspaceagent.Message) { m.MainInput.State = api.MainInputUnknown },
		func(m *workspaceagent.Message) { m.MainInput.MessageID = "foreign" },
		func(m *workspaceagent.Message) { m.MainInput.TurnID = "foreign" },
		func(m *workspaceagent.Message) { m.MainInput.ID = "" },
		func(m *workspaceagent.Message) { m.Role = "assistant" },
		func(m *workspaceagent.Message) { m.Action = "" },
		func(m *workspaceagent.Message) { m.TurnID = "foreign" },
	} {
		invalid := deliveredSourceMessage("later", source.ID, api.MainInputDelivered)
		mutate(&invalid)
		got := workspaceagent.MainInputSourceTurn(workspaceagent.ConversationDetail{Messages: []workspaceagent.Message{delivered, invalid}}, source)
		if got.MessageID != delivered.ID || got.Text != delivered.Text || got.ID != source.ID || got.WorkspaceID != source.WorkspaceID {
			t.Fatalf("unconsumed or forged input changed execution origin: %+v", got)
		}
	}
}

func TestProjectDispatchFreezesConsumedInputAcrossReplayAndRecovery(t *testing.T) {
	f, store, q := newDispatchFixture(t)
	message := deliveredSourceMessage("input-b", f.turn.ID, api.MainInputDelivered)
	message.ConversationID = q.ParentConversationID
	f.repo.Mu.Lock()
	f.repo.Messages[message.ID] = message
	f.repo.Mu.Unlock()
	first, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	record, err := store.GetDispatch(t.Context(), first.ID)
	if err != nil || record.SourceMessageID != message.ID || record.SourceTurn != f.turn.ID {
		t.Fatalf("source not frozen: %+v %v", record, err)
	}
	// 重启采用持久记录；后来的已消费输入不改同 operation 的来源身份。
	raw, _ := json.Marshal(record)
	var restored workspaceagent.DispatchRecordForTest
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.SourceMessageID != message.ID {
		t.Fatal("source lost after persistence")
	}
	later := deliveredSourceMessage("input-c", f.turn.ID, api.MainInputDelivered)
	later.ConversationID = q.ParentConversationID
	f.repo.Mu.Lock()
	f.repo.Messages[later.ID] = later
	f.repo.Mu.Unlock()
	if _, err := f.app.DispatchProjectThread(t.Context(), f.principal, q); err != nil {
		t.Fatal(err)
	}
	replayed, _ := store.GetDispatch(t.Context(), first.ID)
	if replayed.SourceMessageID != message.ID {
		t.Fatal("replay rebound source to a later input")
	}
	if _, err := f.app.CreateDispatchThreadForTest(t.Context(), f.principal, restored); err != nil {
		t.Fatal(err)
	}
	request := f.repo.requests[len(f.repo.requests)-1]
	var create api.ThreadCreate
	if err := json.Unmarshal(request.Value, &create); err != nil {
		t.Fatal(err)
	}
	if create.SourceMessageID != message.ID || request.TurnID != "" {
		t.Fatalf("runner source identity lost: %+v %+v", create, request)
	}
}

func TestMainHistoryRetainsPublicInputAndReplyWithinInternalTurn(t *testing.T) {
	input := deliveredSourceMessage("input-b", "internal", api.MainInputDelivered)
	detail := workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{
		{ID: "internal", MessageID: "source", Status: workspaceagent.TurnSucceeded},
		{ID: "next", MessageID: "next-user", Status: workspaceagent.TurnRunning},
	}, Messages: []workspaceagent.Message{
		{ID: "source", TurnID: "internal", Role: "system", Action: "project_thread_coordination", Text: "internal-source"},
		{ID: "private", TurnID: "internal", Role: "assistant", Text: "private-reply"},
		input,
		{ID: "reply-b", TurnID: "internal", Role: "assistant", Action: "main_input_reply", InputID: input.MainInput.ID, Text: "public-reply"},
		{ID: "next-user", TurnID: "next", Role: "user", Text: "next"},
	}}
	history, err := workspaceagent.ContextMessages(detail, "next-user", false)
	if err != nil || len(history) != 2 || history[0].ID != input.ID || history[1].ID != "reply-b" {
		t.Fatalf("public messages lost or internal assistant exposed: %+v %v", history, err)
	}
	projected := workspaceagent.ProjectLocalCollaborationReceiptHistory(detail)
	history, err = workspaceagent.ContextMessages(projected, "", true)
	if err != nil || len(history) != 3 || history[1].ID != input.ID || history[2].ID != "reply-b" {
		t.Fatalf("native history projection lost input: %+v %v", history, err)
	}
}

func TestMainHistoryRetainsProjectThreadSummaryWithinInternalTurn(t *testing.T) {
	detail := workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{
		{ID: "internal", MessageID: "source", Status: workspaceagent.TurnSucceeded},
		{ID: "next", MessageID: "next-user", Status: workspaceagent.TurnRunning},
	}, Messages: []workspaceagent.Message{
		{ID: "source", TurnID: "internal", Role: "system", Action: "project_thread_coordination", Text: "internal-source"},
		{ID: "private", TurnID: "internal", Role: "assistant", Text: "internal-check"},
		{ID: "summary", TurnID: "internal", Role: "assistant", Action: "project_thread_summary", Text: "public-summary"},
		{ID: "next-user", TurnID: "next", Role: "user", Text: "next"},
	}}
	history, err := workspaceagent.ContextMessages(detail, "next-user", false)
	if err != nil || len(history) != 1 || history[0].ID != "summary" {
		t.Fatalf("public summary lost or internal assistant exposed: %+v %v", history, err)
	}
	projected := workspaceagent.ProjectLocalCollaborationReceiptHistory(detail)
	history, err = workspaceagent.ContextMessages(projected, "", true)
	if err != nil || len(history) != 2 || history[0].ID != "source" || history[1].ID != "summary" {
		t.Fatalf("native history projection lost summary: %+v %v", history, err)
	}
}

// 召回采用派发初次登记的来源，不因主会话又收到输入而改指向。
func TestProjectWorkRecallUsesFrozenMainInputIdentity(t *testing.T) {
	f := newThreadToolFixture(t)
	work := recallBoundaryWork(f)
	record := recallBoundaryRecord(f)
	work.WorkItemID, work.OperationRevision = record.Operation.WorkItemID, record.Operation.OperationRevision
	record.SourceMessageID = "frozen-input-b"
	(*f.app.DispatchesPtrForTest()) = &recallDispatchBoundaryRepository{record: record}
	f.repo.response[api.ProjectWorkRecallOperation] = workspaceagent.DispatchPayloadForTest(api.ProjectWorkRecallResponse{Work: &work})
	scope := workspaceagent.ProjectThreadScopeForTest(workspaceagent.TestProjectThreadScope{Project: f.repo.project})
	if _, err := f.app.ReadProjectWorkContextPageForTest(t.Context(), f.principal, f.turn, scope, workspaceagent.ProjectWorkRecallArguments{ThreadID: work.ID, Limit: 2, ReadSource: true}); err != nil {
		t.Fatal(err)
	}
	request := f.repo.requests[len(f.repo.requests)-1]
	var input api.ProjectWorkRecallRequest
	if err := json.Unmarshal(request.Value, &input); err != nil {
		t.Fatal(err)
	}
	if input.SourceTurnID != record.SourceTurn || input.SourceMessageID != record.SourceMessageID {
		t.Fatalf("recall identity lost: %+v", input)
	}
}

// 输入受理不是消费；停止根执行后，已消费公共片段仍然是后续对话事实。
func TestMainHistoryNeverReplaysUnconsumedInputsAndKeepsConsumedFragmentsAfterStop(t *testing.T) {
	for _, status := range []workspaceagent.TurnStatus{workspaceagent.TurnSucceeded, workspaceagent.TurnCanceled, workspaceagent.TurnFailed} {
		t.Run(string(status), func(t *testing.T) {
			consumed := deliveredSourceMessage("consumed", "root", api.MainInputDelivered)
			pending := deliveredSourceMessage("pending", "root", api.MainInputAccepted)
			unknown := deliveredSourceMessage("unknown", "root", api.MainInputUnknown)
			detail := workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{
				{ID: "root", MessageID: "internal", Status: status},
				{ID: "next", MessageID: "next", Status: workspaceagent.TurnRunning},
			}, Messages: []workspaceagent.Message{
				{ID: "internal", TurnID: "root", Role: "system", Action: "project_thread_coordination"},
				consumed,
				{ID: "reply", TurnID: "root", Role: "assistant", Action: "main_input_reply", InputID: consumed.MainInput.ID},
				pending, unknown,
				deliveredSourceMessage("received", "root", api.MainInputReceived),
				deliveredSourceMessage("cancelled", "root", api.MainInputCancelled),
				deliveredSourceMessage("failed", "root", api.MainInputFailed),
				{ID: "orphan-reply", TurnID: "root", Role: "assistant", Action: "main_input_reply", InputID: "missing"},
				{ID: "foreign-reply", TurnID: "other", Role: "assistant", Action: "main_input_reply", InputID: consumed.MainInput.ID},
				{ID: "pending-reply", TurnID: "root", Role: "assistant", Action: "main_input_reply", InputID: pending.MainInput.ID},
				{ID: "next", TurnID: "next", Role: "user"},
			}}
			for _, boundary := range []string{"next", ""} {
				history, err := workspaceagent.ContextMessages(detail, boundary, boundary == "")
				if err != nil || len(history) != 2 || history[0].ID != consumed.ID || history[1].ID != "reply" {
					t.Fatalf("status=%s boundary=%q history=%+v err=%v", status, boundary, history, err)
				}
			}
		})
	}
}
