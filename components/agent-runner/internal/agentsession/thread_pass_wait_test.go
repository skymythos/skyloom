package agentsession

import (
	"context"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	projectapi "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadPassWaitMembersYieldsWithoutExtraPrompt(t *testing.T) {
	waitCalled := 0
	manager := newThreadPassManager(t, []string{passOutput("已委派后端", "wait_members")}, []string{"end_turn"}, "")
	manager.cfg.PrepareThreadMemberWait = func(_ context.Context, ws, conv, turnID, sessionID string, pass int) (projectapi.ThreadMemberWait, bool, error) {
		waitCalled++
		return projectapi.ThreadMemberWait{
			WaitID:          "wait-" + turnID,
			TurnID:          turnID,
			ConversationID:  conv,
			WorkspaceID:     ws,
			InvocationIDs:   []string{"inv-1"},
			Policy:          "all_or_attention",
			CheckpointPass:  pass,
			NativeSessionID: sessionID,
			State:           "waiting",
		}, true, nil
	}
	input := threadPassRequest()
	input.MemberWaitEnabled = true
	body := serveRunBody(t, manager.Handler(), input)
	events := decodeSidecarEvents(t, []byte(body))
	var yielded, completed, failed, passes int
	for _, ev := range events {
		switch ev.Kind {
		case "yielded":
			yielded++
		case "completed":
			completed++
		case "failed":
			failed++
		case "native_pass":
			passes++
		}
	}
	if waitCalled != 1 || passes != 1 || yielded != 1 || completed != 0 || failed != 0 {
		t.Fatalf("waitCalled=%d passes=%d yielded=%d completed=%d failed=%d body=%s", waitCalled, passes, yielded, completed, failed, body)
	}
}

func TestThreadPassContinueWithActiveMemberYieldsImmediately(t *testing.T) {
	manager := newThreadPassManager(t, []string{passOutput("等待成员回执", "continue")}, []string{"end_turn"}, "")
	manager.cfg.PrepareThreadMemberWait = func(_ context.Context, ws, conv, turnID, sessionID string, pass int) (projectapi.ThreadMemberWait, bool, error) {
		return projectapi.ThreadMemberWait{
			WaitID:          "wait-" + turnID,
			TurnID:          turnID,
			ConversationID:  conv,
			WorkspaceID:     ws,
			InvocationIDs:   []string{"inv-1"},
			Policy:          "all_or_attention",
			CheckpointPass:  pass,
			NativeSessionID: sessionID,
			State:           "waiting",
		}, true, nil
	}
	input := threadPassRequest()
	input.MemberWaitEnabled = true
	body := serveRunBody(t, manager.Handler(), input)
	events := decodeSidecarEvents(t, []byte(body))
	var yielded, failed, passes int
	for _, ev := range events {
		switch ev.Kind {
		case "yielded":
			yielded++
		case "failed":
			failed++
		case "native_pass":
			passes++
		}
	}
	if passes != 1 || yielded != 1 || failed != 0 {
		t.Fatalf("passes=%d yielded=%d failed=%d body=%s", passes, yielded, failed, body)
	}
}

func TestThreadPassWithoutDelegationStillEnforcesPassLimit(t *testing.T) {
	for _, status := range []string{"continue", "wait_members"} {
		t.Run(status, func(t *testing.T) {
			manager := newThreadPassManager(t, []string{passOutput("无委派空转", status)}, []string{"end_turn"}, "")
			manager.cfg.PrepareThreadMemberWait = func(context.Context, string, string, string, string, int) (projectapi.ThreadMemberWait, bool, error) {
				return projectapi.ThreadMemberWait{}, false, nil
			}
			input := threadPassRequest()
			input.MemberWaitEnabled = true
			body := serveRunBody(t, manager.Handler(), input)
			events := decodeSidecarEvents(t, []byte(body))
			var passes int
			var lastErr string
			for _, ev := range events {
				if ev.Kind == "native_pass" {
					passes++
				}
				if ev.Kind == "failed" {
					lastErr = ev.ErrorCode
				}
			}
			if passes != 3 || lastErr != "thread_pass_limit" {
				t.Fatalf("passes=%d error=%q body=%s", passes, lastErr, body)
			}
		})
	}
}

func TestThreadPassWaitMembersBlockedWhenToolPending(t *testing.T) {
	inject := "    print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'tool_call','toolCallId':'t1','title':'running','status':'in_progress'}}}),flush=True)\n"
	manager := newThreadPassManager(t, []string{passOutput("工具未完成", "wait_members")}, []string{"end_turn"}, inject)
	waitCalled := 0
	manager.cfg.PrepareThreadMemberWait = func(context.Context, string, string, string, string, int) (projectapi.ThreadMemberWait, bool, error) {
		waitCalled++
		return projectapi.ThreadMemberWait{}, true, nil
	}
	input := threadPassRequest()
	input.MemberWaitEnabled = true
	body := serveRunBody(t, manager.Handler(), input)
	if waitCalled != 0 || !strings.Contains(body, `"errorCode":"thread_blocked"`) {
		t.Fatalf("waitCalled=%d body=%s", waitCalled, body)
	}
}

func TestThreadPassLegacyProtocolIgnoresWaitMembers(t *testing.T) {
	manager := newThreadPassManager(t, []string{passOutput("旧协议", "wait_members")}, []string{"end_turn"}, "")
	input := threadPassRequest()
	input.MemberWaitEnabled = false
	body := serveRunBody(t, manager.Handler(), input)
	if !strings.Contains(body, `"errorCode":"thread_status_invalid"`) {
		t.Fatalf("expected thread_status_invalid on legacy protocol, got %s", body)
	}
	if got := threadTaskStatus("## Task status\nwait_members"); got != "" {
		t.Fatalf("legacy parser accepted wait_members: %q", got)
	}
	if got := threadTaskStatusWithWait("## Task status\nwait_members"); got != "wait_members" {
		t.Fatalf("wait parser rejected wait_members: %q", got)
	}
	_ = native.RunRequest{}
}
