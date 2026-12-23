package workspaceagent_test

import (
	"context"
	"encoding/json"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectDispatchToolsUseBoundScopeAndQueryStableOperation(t *testing.T) {
	f, _, _ := newDispatchFixture(t)
	raw, err := f.call(t, "project_thread_dispatch__v1", `{"workItemId":"tool-work","operationRevision":1,"objective":"核对流式","acceptanceCriteria":["覆盖异常"],"existingThreadId":"thread-a"}`, "dispatch-source")
	if err != nil {
		t.Fatal(err)
	}
	var op workspaceagent.ProjectThreadDispatchOperation
	if json.Unmarshal(raw, &op) != nil {
		t.Fatal(string(raw))
	}
	if op.WorkspaceID != f.turn.WorkspaceID || op.ProjectID != f.repo.project.ID || op.ParentConversationID != f.turn.ConversationID || op.Phase != "pending_capacity" {
		t.Fatalf("untrusted scope=%+v", op)
	}
	raw, err = f.call(t, "project_thread_dispatch_get__v1", `{"workItemId":"tool-work","operationRevision":1}`, "query-operation")
	if err != nil {
		t.Fatal(err)
	}
	var replay workspaceagent.ProjectThreadDispatchOperation
	if json.Unmarshal(raw, &replay) != nil || replay.ID != op.ID {
		t.Fatalf("query=%s", raw)
	}
	if _, err = f.call(t, "project_thread_dispatch__v1", `{"workItemId":"tool-work","operationRevision":1,"objective":"核对流式","acceptanceCriteria":["覆盖异常"],"workspaceId":"foreign"}`, "scope-override"); err == nil {
		t.Fatal("model scope override accepted")
	}
	raw, err = f.call(t, "project_thread_dispatch__v1", `{"acceptanceCriteria":["核对内容"],"context":"","dependencies":[],"existingThreadId":"","expectedRevision":0,"modelRef":{"gatewayId":"","model":""},"objective":"核对全字段空模型引用","operationRevision":1,"priority":50,"repositories":[],"runtimeId":"pi","title":"","workItemId":"responses-full-fields"}`, "full-fields")
	if err != nil {
		t.Fatalf("full-field responses dispatch failed: %v", err)
	}
	var fullOp workspaceagent.ProjectThreadDispatchOperation
	if json.Unmarshal(raw, &fullOp) != nil || fullOp.ModelRef == nil || fullOp.ModelRef.GatewayID != testModelLock.GatewayID || fullOp.ModelRef.Model != testModelLock.LogicalModel {
		t.Fatalf("empty modelRef did not inherit default model: %s %+v", raw, fullOp)
	}
	if _, err = f.call(t, "project_thread_create__v1", `{"title":"调研","objective":"核对代码","modelRef":{"gatewayId":"","model":""}}`, "create-empty-model"); err != nil {
		t.Fatalf("project_thread_create with empty modelRef failed: %v", err)
	}
	if _, err = f.call(t, "project_thread_create__v1", `{"title":"调研","objective":"核对代码","modelRef":{"gatewayId":"g","model":""}}`, "create-partial-model"); err == nil {
		t.Fatal("partial modelRef was accepted")
	}
}
func TestProjectThreadEvidenceToolsPreserveDeliveryVersionAndOwnership(t *testing.T) {
	f := newThreadToolFixture(t)
	d := api.DeliveryRevision{ID: "delivery-one", Digest: "digest-one", ThreadID: f.repo.thread.ID, ExecutionGeneration: 1, RequirementsRevision: 1}
	f.repo.response["project.thread.delivery.get"] = workspaceagent.DispatchPayloadForTest(d)
	captured := d
	captured.ID = "delivery-one-snapshot"
	captured.Digest = "snapshot-digest"
	f.repo.response["project.thread.delivery.capture"] = workspaceagent.DispatchPayloadForTest(captured)
	for _, name := range []string{"project_thread_delivery_get__v1", "project_thread_delivery_capture__v1"} {
		raw, err := f.call(t, name, `{"threadId":"thread-a","deliveryId":"delivery-one"}`, name)
		if err != nil {
			t.Fatal(err)
		}
		var got api.DeliveryRevision
		if json.Unmarshal(raw, &got) != nil || got.Digest == "" {
			t.Fatal(string(raw))
		}
		request := f.repo.requests[len(f.repo.requests)-1]
		var input map[string]string
		if json.Unmarshal(request.Value, &input) != nil || input["deliveryId"] != "delivery-one" {
			t.Fatalf("wrong version request=%+v", request)
		}
	}
	f.repo.thread.ParentConversationID = "foreign-main"
	if _, err := f.call(t, "project_thread_delivery_get__v1", `{"threadId":"thread-a","deliveryId":"delivery-one"}`, "foreign"); err == nil {
		t.Fatal("foreign thread evidence exposed")
	}
}

func TestProjectDispatchLocalAcceptPropagatesOnlyTrustedBinding(t *testing.T) {
	pg, _, workspace, user := newPostgresFixture(t, "dispatch-local-binding")
	var conversation workspaceagent.Conversation
	var sent api.Accept
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{
		PostgresRepository: pg,
		Prepare: func(_ context.Context, q workspaceagent.AcceptRequest) (native.RunRequest, error) {
			return native.RunRequest{RuntimeID: q.Conversation.RuntimeID}, nil
		},
		Transport: localTransportFunc(func(_ context.Context, _ string, q api.Request) (api.Response, error) {
			if q.Operation == "locate" {
				return api.Response{Data: workspaceagent.DispatchPayloadForTest(conversation)}, nil
			}
			sent = *q.Accept
			return api.Response{Data: workspaceagent.DispatchPayloadForTest(api.Acceptance{Conversation: q.Accept.Conversation, Turn: q.Accept.Turn, Message: q.Accept.Message, Job: q.Accept.Job})}, nil
		}),
	})
	if err := repo.SetThreadWorkAdmission(&threadWorkAdmissionFixture{}); err != nil {
		t.Fatal(err)
	}
	request := workspaceagent.AcceptRequest{Conversation: workspaceagent.Conversation{ID: "thread", ThreadID: "thread", ParentConversationID: "parent", WorkspaceID: "ws", UserID: "user", Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex"}, Message: workspaceagent.Message{ID: "message", ConversationID: "thread", TurnID: "turn", Role: "user", Text: "task"}, Turn: workspaceagent.Turn{ID: "turn", ConversationID: "thread", WorkspaceID: "ws", UserID: "user", MessageID: "message"}, Job: workspaceagent.Job{IdempotencyKey: "submit-key"}}
	request.Conversation.WorkspaceID = workspace
	request.Conversation.UserID = user
	request.Turn.WorkspaceID = workspace
	request.Turn.UserID = user
	conversation = request.Conversation
	ctx := workspaceagent.WithThreadSource(t.Context(), "source")
	ctx = workspaceagent.WithThreadSourceMessage(ctx, "consumed-input-message")
	ctx = context.WithValue(ctx, workspaceagent.DispatchTurnBindingKey{}, workspaceagent.DispatchTurnBindingForTest(workspaceagent.TestDispatchTurnBinding{WorkItemID: "trusted-work", Revision: 7}))
	if _, err := repo.Accept(ctx, request); err != nil {
		t.Fatal(err)
	}
	if sent.ThreadSourceTurnID != "source" || sent.ThreadSourceMessageID != "consumed-input-message" || sent.ThreadWorkItemID != "trusted-work" || sent.ThreadOperationRevision != 7 {
		t.Fatalf("trusted binding lost=%+v", sent)
	}
	if _, err := repo.Accept(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if sent.ThreadSourceTurnID != "" || sent.ThreadSourceMessageID != "" || sent.ThreadWorkItemID != "" || sent.ThreadOperationRevision != 0 {
		t.Fatalf("trusted binding leaked across calls=%+v", sent)
	}
}
