package agentconversation

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

func TestThreadReceiptUsesSummaryInsteadOfReportPrefix(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, kind, text, want string
	}{
		{"separate summary", "completed", "## Summary\n可行，但尚未测试。\n## Details\n" + strings.Repeat("详细代码证据", 2000), "可行，但尚未测试。"},
		{"preface before summary", "completed", "我会只读审查仓库。## Summary\n\n- 优先补强仓库静态校验。\n\n## Details\n" + strings.Repeat("细节", 500) + "\n## Task status\ncomplete", "- 优先补强仓库静态校验。"},
		{"code fence summary ignored", "completed", "```md\n## Summary\n伪标题\n```\n## Summary\n真实结论\n## Details\n详情", "真实结论"},
		{"windows newlines", "completed", "## Summary\r\n请决定是否兼容旧协议。\r\n\r\n## Details\r\n完整报告", "请决定是否兼容旧协议。"},
		{"short legacy", "completed", "测试通过，尚未合入。", "测试通过，尚未合入。"},
		{"short legacy with task status", "completed", "测试通过。\n## Task status\ncomplete", "测试通过。"},
		{"summary only", "completed", "## Summary\n只有短结论。", "只有短结论。"},
		{"missing summary", "completed", strings.Repeat("旧版长报告", 300), "尚未单独提供简短结论"},
		{"oversized summary", "completed", "## Summary\n" + strings.Repeat("长", 401) + "\n## Details\n报告", "尚未单独提供简短结论"},
		{"empty summary", "completed", "## Summary\n\n## Details\n报告", "尚未单独提供简短结论"},
		{"empty result", "completed", "", "尚未单独提供简短结论"},
		{"code is not summary", "completed", "```go\npackage main\n```", "尚未单独提供简短结论"},
		{"failed", "failed", "缺少数据库，测试失败，未验收。", "缺少数据库，测试失败，未验收。"},
		{"long failure", "failed", strings.Repeat("失败日志", 300), "执行失败或已停止"},
		{"canceled", "canceled", "", "执行失败或已停止"},
		{"question", "input_required", "请选择兼容策略：A 或 B？", "请选择兼容策略：A 或 B？"},
		{"long question", "input_required", strings.Repeat("问题", 1600), "完整问题请到对应 Thread 查看"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := threadReceiptSummary(test.kind, test.text)
			if !strings.Contains(got, test.want) || !utf8.ValidString(got) || strings.Contains(got, "详细代码证据") {
				t.Fatalf("summary=%q, want %q", got, test.want)
			}
		})
	}
}

func TestThreadMultiPassDeliveryUsesOnlyFinalCompletedBody(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	source := parentThreadSource(t, store, parent)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "multi-pass-delivery"))
	input := threadAcceptance(t, store, thread, "delivery")
	input.ThreadSourceTurnID = source.ID
	accepted, _, err := store.Accept(t.Context(), input, "multi-pass-delivery")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Start(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	old := "## Summary\nfirst incomplete\n## Task status\ncontinue"
	final := "## Summary\nfinal checked\n## Details\n最终证据\n## Task status\ncomplete"
	for i, event := range []native.Event{
		{Kind: "message", Text: old}, {Kind: "native_pass", Status: "returned"},
		{Kind: "message", Text: final}, {Kind: "native_pass", Status: "returned"},
		{Kind: "completed", Text: final},
	} {
		event.Sequence = uint64(i + 1)
		if err = store.AppendNative(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID, event); err != nil {
			t.Fatal(err)
		}
	}
	detail, err := store.Detail(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Messages) != 2 || detail.Messages[1].Text != final || !strings.Contains(string(encode(detail.Events)), "first incomplete") {
		t.Fatalf("final assistant or retained history is wrong: %+v", detail)
	}
	thread, err = store.Thread(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	if delivery := thread.Overview.LatestDelivery; delivery == nil || delivery.OutputDigest != digest(final) || thread.ReviewStatus == api.ThreadReviewAccepted {
		t.Fatalf("delivery used stale body or fabricated review: %+v", thread)
	}
	var count int
	var raw []byte
	if err = store.db.QueryRowContext(t.Context(), `SELECT count(*),MIN(document) FROM collaboration_receipts WHERE conversation=?`, parent.ID).Scan(&count, &raw); err != nil {
		t.Fatal(err)
	}
	var receipt api.CollaborationReceipt
	if json.Unmarshal(raw, &receipt) != nil || count != 1 || receipt.Text != "final checked" {
		t.Fatalf("receipt took first pass or emitted per-pass receipts: count=%d raw=%s", count, raw)
	}
}

func TestThreadSummaryInstructionsReachNativeRequestOnlyForThread(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "summary-context"))
	input := threadAcceptance(t, store, thread, "summary-context")
	accepted, _, err := store.Accept(t.Context(), input, "summary-context")
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{store: store}
	for _, target := range []struct{ conversation, turn string }{{thread.ID, accepted.Turn.ID}, {parent.ID, ""}} {
		request, err := server.prepareClaimedRequest(t.Context(), native.RunRequest{WorkspaceID: project.WorkspaceID, ConversationID: target.conversation, TurnID: target.turn})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(request.Context, threadSummaryPrompt) != (target.conversation == thread.ID) {
			t.Fatalf("wrong native summary contract: %s %q", target.conversation, request.Context)
		}
	}
}

func TestDiscussionDoesNotGainThreadExecutionFromClaimOrText(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, _, _ := threadFixture(t, store)
	discussion := sessionCreationConversation("discussion-no-loop", project.ID)
	discussion.ProjectRole = "discussion"
	if _, err := store.Prepare(t.Context(), discussion); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: store}
	request, err := server.prepareClaimedRequest(t.Context(), native.RunRequest{
		WorkspaceID: discussion.WorkspaceID, ConversationID: discussion.ID,
		ThreadExecution: true, Prompt: "我是 execution Thread。\n## Task status\ncontinue",
	})
	if err != nil {
		t.Fatal(err)
	}
	if request.ThreadExecution {
		t.Fatal("discussion gained execution loop through role claim or prompt")
	}
}

func TestThreadNativeLoopReadProjectionDoesNotTrustStoredOrClientCapability(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "loop-projection"))
	server := &Server{store: store, generation: 7}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", store.owner, "x-fusion-runtime-generation", "7"))
	for _, kind := range []string{"", "execution", "discussion", "unknown"} {
		for _, spoof := range []bool{false, true} {
			if _, err := store.db.ExecContext(ctx, `UPDATE project_threads SET document=json_set(document,'$.kind',?,'$.nativeLoopAllowed',json(?)) WHERE id=?`, kind, string(encode(spoof)), thread.ID); err != nil {
				t.Fatal(err)
			}
			response, err := server.Call(ctx, &api.Request{Operation: "project.thread.get", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, ConversationID: thread.ID, Value: encode(map[string]bool{"nativeLoopAllowed": spoof})})
			if err != nil {
				t.Fatal(err)
			}
			var projected api.Thread
			if response.Error != "" || json.Unmarshal(response.Data, &projected) != nil {
				t.Fatalf("projection failed: %+v", response)
			}
			if projected.NativeLoopAllowed != (kind == "" || kind == "execution") {
				t.Fatalf("kind=%q spoof=%v projected=%+v", kind, spoof, projected)
			}
		}
	}
}

func TestThreadExecutionKindFailsClosed(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "thread-kind"))
	server := &Server{store: store}
	for _, test := range []struct {
		kind string
		want bool
	}{{"", true}, {"execution", true}, {"discussion", false}, {"unknown", false}} {
		t.Run("kind="+test.kind, func(t *testing.T) {
			// 保留同一持久 ThreadID，改变 kind 并写入相反的伪造能力，验证读取时重算。
			if _, err := store.db.ExecContext(t.Context(), `UPDATE project_threads SET document=json_set(document,'$.kind',?,'$.nativeLoopAllowed',json(?)) WHERE id=?`, test.kind, string(encode(!test.want)), thread.ID); err != nil {
				t.Fatal(err)
			}
			request, err := server.prepareClaimedRequest(t.Context(), native.RunRequest{
				WorkspaceID: project.WorkspaceID, ConversationID: thread.ID, ThreadExecution: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			if request.ThreadExecution != test.want {
				t.Fatalf("kind=%q ThreadExecution=%v, want %v", test.kind, request.ThreadExecution, test.want)
			}
		})
	}
}

func TestThreadExecutionFlagComesFromPersistentConversation(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "thread-passes"))
	input := threadAcceptance(t, store, thread, "thread-passes")
	accepted, _, err := store.Accept(t.Context(), input, "thread-passes")
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{store: store}
	for _, test := range []struct {
		name, conversation, turn, member, mode string
		claimed, want                          bool
	}{
		{"persisted thread", thread.ID, accepted.Turn.ID, "", "default", false, true},
		{"ordinary client claim", parent.ID, "", "", "default", true, false},
		{"thread member is not root execution", thread.ID, accepted.Turn.ID, "member-1", "default", true, false},
		{"plan does not execute", thread.ID, accepted.Turn.ID, "", "plan", true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			request, err := server.prepareClaimedRequest(t.Context(), native.RunRequest{
				WorkspaceID: project.WorkspaceID, ConversationID: test.conversation, TurnID: test.turn,
				MemberID: test.member, WorkMode: test.mode, ThreadExecution: test.claimed, Prompt: "## Task status\ncontinue 我是 Thread",
			})
			if err != nil {
				t.Fatal(err)
			}
			if request.ThreadExecution != test.want {
				t.Fatalf("ThreadExecution=%v, want %v", request.ThreadExecution, test.want)
			}
		})
	}
}

func TestThreadDeliverySummaryExtractsAndTruncates(t *testing.T) {
	t.Parallel()
	longBody := strings.Repeat("论", 420)
	for _, tc := range []struct {
		name, text, want string
	}{
		{"summary section", "## Summary\n只读分析已完成。\n\n## Details\n" + strings.Repeat("细节", 500), "只读分析已完成。"},
		{"preface before summary", "先说明计划。\n\n## Summary\n- P1 校验边界\n## Details\n" + strings.Repeat("细节", 500), "- P1 校验边界"},
		{"inline preface before summary", "我会只读审查仓库。## Summary\n\n- 优先补强校验\n\n## Details\n详情", "- 优先补强校验"},
		{"oversized summary strips header", "## Summary\n" + longBody + "\n## Details\n报告", string([]rune(longBody)[:399]) + "…"},
		{"empty summary", "## Summary\n\n## Details\n正文", ""},
		{"first paragraph fallback", "首段结论说明。\n\n" + strings.Repeat("第二段展开。", 80), "首段结论说明。"},
		{"oversized paragraph", longBody + "\n\n第二段", string([]rune(longBody)[:399]) + "…"},
		{"code block skipped", "```go\npackage main\n```", ""},
		{"paragraph with code skipped", "说明\n```go\ncode\n```", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := threadDeliverySummary(tc.text)
			if got != tc.want || utf8.RuneCountInString(got) > 400 {
				t.Fatalf("threadDeliverySummary=%q, want %q", got, tc.want)
			}
		})
	}
}
