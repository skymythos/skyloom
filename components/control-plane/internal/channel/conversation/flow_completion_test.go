package conversation_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
	"strings"
	"testing"
	"time"
)

func flowEventBody(eventType, data string) []byte {
	return []byte(`{"id":"ev-1","workspaceId":"workspace-a","type":"` + eventType + `","subject":"flow-1","data":` + data + `}`)
}

func TestParseFlowCompletionReadsDeliveryConclusionAndArtifacts(t *testing.T) {
	body := flowEventBody("cowork.run.succeeded", `{"runId":"run-1","definitionName":"日报","status":"succeeded","conclusion":"已生成","deliverTo":{"externalChatId":"group-1"},
"outputs":{"b":{"files":[{"uri":"s3://bucket/b.pdf","name":"b.pdf"}]},"a":{"result":"x","report":[{"uri":"s3://bucket/a.csv","name":"a.csv"},{"uri":"s3://bucket/a.csv","name":"a.csv"},{"uri":"https://x","name":"bad"}]}}}`)
	completion, ok := conversation.ParseFlowCompletion(body)
	if !ok || completion.RunID != "run-1" || completion.WorkspaceID != "workspace-a" || completion.FlowName != "日报" || completion.Status != "succeeded" || completion.Conclusion != "已生成" || completion.Locator.ExternalChatID != "group-1" {
		t.Fatalf("completion=%#v ok=%v", completion, ok)
	}
	want := []conversation.FlowArtifact{{Name: "a.csv", URI: "s3://bucket/a.csv"}, {Name: "b.pdf", URI: "s3://bucket/b.pdf"}}
	if fmt.Sprint(completion.Artifacts) != fmt.Sprint(want) {
		t.Fatalf("artifacts=%v", completion.Artifacts)
	}
	// 状态缺失时从事件类型推出。
	if failed, ok := conversation.ParseFlowCompletion(flowEventBody("cowork.run.failed", `{"runId":"run-2","failure":"boom","deliverTo":{"externalChatId":"group-1"}}`)); !ok || failed.Status != "failed" || failed.Failure != "boom" {
		t.Fatalf("failed=%#v ok=%v", failed, ok)
	}
	for name, raw := range map[string][]byte{
		"no deliverTo":   flowEventBody("cowork.run.succeeded", `{"runId":"run-3"}`),
		"empty chat":     flowEventBody("cowork.run.succeeded", `{"runId":"run-3","deliverTo":{"externalChatId":" "}}`),
		"both ids":       flowEventBody("cowork.run.succeeded", `{"runId":"run-3","deliverTo":{"externalChatId":"group-1","externalUserId":"ou-1"}}`),
		"no run id":      flowEventBody("cowork.run.succeeded", `{"deliverTo":{"externalChatId":"group-1"}}`),
		"not terminal":   flowEventBody("cowork.run.created", `{"runId":"run-3","deliverTo":{"externalChatId":"group-1"}}`),
		"routine report": flowEventBody("cowork.run.completed", `{"runId":"run-3","deliverTo":{"externalChatId":"group-1"}}`),
		"bad json":       []byte(`{`),
	} {
		if _, ok := conversation.ParseFlowCompletion(raw); ok {
			t.Fatalf("%s must not be a flow completion", name)
		}
	}
}

func TestFlowCompletionTextLinksConsoleOnly(t *testing.T) {
	completion := conversation.FlowCompletion{RunID: "run-1", WorkspaceID: "workspace-a", FlowName: "日报", Status: "succeeded", Conclusion: "共 3 条告警", Artifacts: []conversation.FlowArtifact{{Name: "report.pdf", URI: "s3://bucket/runs/run-1/report.pdf"}}}
	got := conversation.FlowCompletionText(completion, "https://console.example.com/")
	want := "流程「日报」已完成\n结论：共 3 条告警\n产物：report.pdf https://console.example.com/w/workspace-a/agents/runs/run-1?artifact=s3%3A%2F%2Fbucket%2Fruns%2Frun-1%2Freport.pdf\nRun：https://console.example.com/w/workspace-a/agents/runs/run-1"
	if got != want {
		t.Fatalf("got=%q\nwant=%q", got, want)
	}
	if strings.Contains(got, "s3://") || strings.Contains(got, "X-Amz-") {
		t.Fatalf("message leaks a storage or presigned URL: %q", got)
	}
	// 没有 Console 地址时不写链接，只写文件名。
	if got = conversation.FlowCompletionText(completion, ""); got != "流程「日报」已完成\n结论：共 3 条告警\n产物：report.pdf" {
		t.Fatalf("got=%q", got)
	}
	long := completion
	long.FlowName, long.Artifacts, long.Conclusion = "", nil, strings.Repeat("中", conversation.FlowTextLimit+5)
	if got = conversation.FlowCompletionText(long, ""); got != "流程已完成\n结论："+strings.Repeat("中", conversation.FlowTextLimit)+"…" {
		t.Fatalf("got=%q", got)
	}
	canceled := conversation.FlowCompletion{Status: "canceled", Conclusion: "不显示"}
	if got = conversation.FlowCompletionText(canceled, ""); got != "流程已取消" {
		t.Fatalf("got=%q", got)
	}
}

func TestFlowCompletionTextUsesSanitizedFailure(t *testing.T) {
	failed := conversation.FlowCompletion{RunID: "run-1", WorkspaceID: "workspace-a", FlowName: "日报", Status: "failed", Failure: "节点 build 退出码 2", Conclusion: "不显示"}
	if got := conversation.FlowCompletionText(failed, ""); got != "流程「日报」执行失败\n失败原因：节点 build 退出码 2" {
		t.Fatalf("got=%q", got)
	}
	failed.Failure = "MCP server deepwiki: startup was cancelled"
	if got := conversation.FlowCompletionText(failed, ""); got != "流程「日报」执行失败" {
		t.Fatalf("got=%q", got)
	}
}

func TestFlowCompletionTextFoldsArtifactsAfterTen(t *testing.T) {
	completion := conversation.FlowCompletion{RunID: "run-1", WorkspaceID: "workspace-a", Status: "succeeded"}
	for index := range 13 {
		completion.Artifacts = append(completion.Artifacts, conversation.FlowArtifact{Name: fmt.Sprintf("f%d.txt", index), URI: fmt.Sprintf("s3://bucket/f%d.txt", index)})
	}
	lines := strings.Split(conversation.FlowCompletionText(completion, "https://console.example.com"), "\n")
	if len(lines) != 1+conversation.FlowArtifactLimit+1+1 || lines[11] != "另有 3 个文件" || !strings.HasPrefix(lines[12], "Run：") || !strings.Contains(lines[10], "f9.txt") {
		t.Fatalf("lines=%q", lines)
	}
}

func TestFlowRunLinkRequiresAllParts(t *testing.T) {
	if conversation.FlowRunLink("https://c", "", "run-1") != "" || conversation.FlowRunLink("https://c", "ws", " ") != "" {
		t.Fatal("a partial link must be empty")
	}
	if got := conversation.FlowRunLink("https://c/", "ws a", "run/1"); got != "https://c/w/ws%20a/agents/runs/run%2F1" {
		t.Fatalf("got=%q", got)
	}
}

func TestEnqueueFlowCompletionPostsIntoEnabledGroupOnce(t *testing.T) {
	application, repository, _ := newGroupApplication(t)
	locator := conversation.ChatLocator{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1"}
	outbox, err := application.EnqueueFlowCompletion(t.Context(), locator, "workspace-a", "run-1", "流程「日报」已完成")
	if err != nil || outbox.Kind != conversation.OutboxKindFlowCompleted || outbox.DedupeKey != "flow-completed:lark:tenant-a:run-1" {
		t.Fatalf("outbox=%#v err=%v", outbox, err)
	}
	var payload conversation.OutboxPayload
	if err = json.Unmarshal(outbox.Payload, &payload); err != nil || payload.RunID != "run-1" || payload.ExternalChatID != "group-1" || payload.ExternalThreadID != "" || payload.Text != "流程「日报」已完成" {
		t.Fatalf("payload=%#v err=%v", payload, err)
	}
	if again, err := application.EnqueueFlowCompletion(t.Context(), locator, "workspace-a", "run-1", "流程「日报」已完成"); err != nil || again.ID != outbox.ID {
		t.Fatalf("again=%#v err=%v", again, err)
	}
	if _, err = application.EnqueueFlowCompletion(t.Context(), locator, "workspace-a", " ", "文本"); !errors.Is(err, conversation.ErrInvalid) {
		t.Fatalf("err=%v", err)
	}
	if _, err = application.EnqueueFlowCompletion(t.Context(), locator, "workspace-a", "run-2", " "); !errors.Is(err, conversation.ErrInvalid) {
		t.Fatalf("err=%v", err)
	}
	if _, err = application.EnqueueFlowCompletion(t.Context(), locator, " ", "run-2", "文本"); !errors.Is(err, conversation.ErrInvalid) {
		t.Fatalf("a Run without a Workspace was queued: %v", err)
	}
	if _, err = application.EnqueueFlowCompletion(t.Context(), locator, "workspace-b", "run-2", "文本"); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("a Run of another Workspace was queued: %v", err)
	}
	foreign := locator
	foreign.ExternalChatID = "group-foreign"
	if _, err = application.EnqueueFlowCompletion(t.Context(), foreign, "workspace-a", "run-2", "文本"); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("err=%v", err)
	}
	binding, err := repository.GetChatBinding(t.Context(), locator.Provider, locator.TenantID, locator.ExternalChatID)
	if err != nil {
		t.Fatal(err)
	}
	previous := binding.Revision
	binding.Enabled = false
	if err = repository.PutChatBinding(t.Context(), binding, previous); err != nil {
		t.Fatal(err)
	}
	if _, err = application.EnqueueFlowCompletion(t.Context(), locator, "workspace-a", "run-3", "文本"); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("err=%v", err)
	}
}

func TestAuthorizeFlowDeliveryFollowsTheGroupBinding(t *testing.T) {
	application, repository, _ := newGroupApplication(t)
	application.SetChatAllowlist(&testAllowlist{allowed: map[string]bool{"workspace-a\x00group-1": true}})
	locator := conversation.ChatLocator{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1"}
	outbox, err := application.EnqueueFlowCompletion(t.Context(), locator, "workspace-a", "run-1", "流程已完成")
	if err != nil {
		t.Fatal(err)
	}
	if err = application.AuthorizeDelivery(t.Context(), outbox); err != nil {
		t.Fatalf("an enabled group must receive the post: %v", err)
	}
	binding, err := repository.GetChatBinding(t.Context(), locator.Provider, locator.TenantID, locator.ExternalChatID)
	if err != nil {
		t.Fatal(err)
	}
	previous := binding.Revision
	binding.Enabled = false
	if err = repository.PutChatBinding(t.Context(), binding, previous); err != nil {
		t.Fatal(err)
	}
	if err = application.AuthorizeDelivery(t.Context(), outbox); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("a disabled group binding must stop the send: %v", err)
	}
}

// putGroupBinding 写入一个群绑定。群绑定只作为编排结果的去向。
func putGroupBinding(t *testing.T, repository *conversationtest.MemoryRepository, chatID, workspaceID string, enabled bool) {
	t.Helper()
	now := time.Now().UTC()
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: chatID, ChatType: conversation.ChatTypeGroup, WorkspaceID: workspaceID, Enabled: enabled, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
}

// flowOutbox 生成一条编排结果的发件箱行，不经过入队检查，用来模拟入队后群绑定发生变化。
func flowOutbox(chatID, workspaceID string) conversation.Outbox {
	raw, _ := json.Marshal(conversation.OutboxPayload{Provider: "lark", TenantID: "tenant-a", ExternalChatID: chatID, Text: "流程已完成", RunID: "run-1", WorkspaceID: workspaceID})
	return conversation.Outbox{Kind: conversation.OutboxKindFlowCompleted, Payload: raw}
}

// 只要群绑定和允许列表通过，编排结果就可以发送。
func TestAuthorizeFlowDeliveryChecksBindingAllowlistAndWorkspace(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, _ := newTestApplication(t, repository)
	application.SetChatAllowlist(&testAllowlist{allowed: map[string]bool{"workspace-a\x00group-open": true, "workspace-a\x00group-off": true, "workspace-b\x00group-foreign": true}})
	putGroupBinding(t, repository, "group-open", "workspace-a", true)
	putGroupBinding(t, repository, "group-off", "workspace-a", false)
	putGroupBinding(t, repository, "group-blocked", "workspace-a", true)
	putGroupBinding(t, repository, "group-foreign", "workspace-b", true)
	outbox, err := application.EnqueueFlowCompletion(t.Context(), conversation.ChatLocator{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-open"}, "workspace-a", "run-1", "流程已完成")
	if err != nil {
		t.Fatal(err)
	}
	if err = application.AuthorizeDelivery(t.Context(), outbox); err != nil {
		t.Fatalf("an enabled group binding must receive the post: %v", err)
	}
	for name, refused := range map[string]conversation.Outbox{
		"a disabled binding":     flowOutbox("group-off", "workspace-a"),
		"a chat not allowlisted": flowOutbox("group-blocked", "workspace-a"),
		"another Workspace":      flowOutbox("group-foreign", "workspace-a"),
		"no Workspace":           flowOutbox("group-open", ""),
	} {
		if err = application.AuthorizeDelivery(t.Context(), refused); !errors.Is(err, conversation.ErrForbidden) {
			t.Fatalf("%s was authorized: %v", name, err)
		}
	}
	if err = application.AuthorizeDelivery(t.Context(), flowOutbox("group-missing", "workspace-a")); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("a missing binding was authorized: %v", err)
	}
}

type testFlowCompletionSource struct {
	values []conversation.FlowCompletion
	err    error
	calls  int
}

func (source *testFlowCompletionSource) ListFlowCompletions(context.Context, int) ([]conversation.FlowCompletion, error) {
	source.calls++
	return source.values, source.err
}

func TestFlowCompletionRelayEnqueuesAndReportsErrors(t *testing.T) {
	application, repository, _ := newGroupApplication(t)
	locator := conversation.ChatLocator{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1"}
	source := &testFlowCompletionSource{values: []conversation.FlowCompletion{{Locator: locator, RunID: "run-1", WorkspaceID: "workspace-a", Status: "succeeded"}, {Locator: locator}}, err: errors.New("list failed")}
	relay, err := conversation.NewFlowCompletionRelay(source, application, "https://console.example.com")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	errs := []error{}
	relay.Run(ctx, time.Millisecond, 10, func(err error) {
		errs = append(errs, err)
		if len(errs) >= 2 {
			cancel()
		}
	})
	if len(errs) < 2 || errs[0].Error() != "list failed" || !errors.Is(errs[1], conversation.ErrInvalid) {
		t.Fatalf("errs=%v", errs)
	}
	queued, err := repository.ClaimOutbox(t.Context(), "worker", time.Now().UTC().Add(time.Minute), time.Minute, 10)
	if err != nil || len(queued) != 1 || !strings.Contains(string(queued[0].Payload), "/agents/runs/run-1") {
		t.Fatalf("queued=%#v err=%v", queued, err)
	}
	if _, err = conversation.NewFlowCompletionRelay(nil, application, ""); !errors.Is(err, conversation.ErrInvalid) {
		t.Fatalf("err=%v", err)
	}
	var nilRelay *conversation.FlowCompletionRelay
	if _, err = nilRelay.Relay(t.Context(), conversation.FlowCompletion{}); !errors.Is(err, conversation.ErrInvalid) {
		t.Fatalf("err=%v", err)
	}
	reported := 0
	nilRelay.Run(t.Context(), time.Second, 1, func(error) { reported++ })
	if reported != 1 {
		t.Fatalf("reported=%d", reported)
	}
}
