package application

import (
	"errors"
	"strings"
	"testing"
	"time"

	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestLarkPlatformGroupUsesEachSpeakersIAMWorkspace(t *testing.T) {
	t.Parallel()
	identity, admin := newLarkBackendIdentity(t)
	workspaceA := admin.WorkspaceIDs[0]
	workspaceB, err := identity.CreateWorkspace(t.Context(), admin, iam.CreateWorkspaceInput{OrganizationID: admin.Memberships[0].OrganizationID, Name: "Other workspace", Region: "test"})
	if err != nil {
		t.Fatal(err)
	}
	var selectedMachine string
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{
		Identity: identity, WorkspaceAgent: newTestWorkspaceApplication(t, &selectedMachine), Assistant: stubLarkPlatformAssistant{}, Now: time.Now,
	}}
	for _, test := range []struct{ name, workspaceID string }{{"alice", workspaceA}, {"bob", workspaceB.ID}} {
		member, err := identity.CreateWorkspaceMember(t.Context(), admin, test.workspaceID, test.name+"@example.com", test.name, iam.WorkspaceMember)
		if err != nil {
			t.Fatal(err)
		}
		actor := botchannel.Actor{UserID: member.Member.UserID}
		session := botchannel.Session{Group: true, UserID: actor.UserID, Provider: "lark", TenantID: "tenant", ChatID: "same-group", ScopeID: "same-thread"}
		result, err := backend.Process(t.Context(), actor, session, botchannel.Input{Text: "检查我自己的任务", IdempotencyKey: test.name})
		if err != nil || result.Session.WorkspaceID != "" || result.Execution != nil || result.Session.Mode != larkModeAssistant {
			t.Fatalf("%s default assistant inherited a resource scope: result=%#v err=%v", test.name, result, err)
		}
		result, err = backend.Process(t.Context(), actor, result.Session, botchannel.Input{Command: "workspace", Args: []string{test.workspaceID}})
		if err != nil || result.Session.WorkspaceID != test.workspaceID {
			t.Fatalf("own scope: %#v %v", result, err)
		}
		foreign := workspaceA
		if foreign == test.workspaceID {
			foreign = workspaceB.ID
		}
		changed, err := backend.Process(t.Context(), actor, result.Session, botchannel.Input{Command: "workspace", Args: []string{foreign}})
		if err != nil || changed.Session.WorkspaceID != test.workspaceID || !strings.Contains(changed.Text, "无法访问") {
			t.Fatalf("%s inherited another member's access: %#v %v", test.name, changed, err)
		}
		if err := identity.RemoveWorkspaceMember(t.Context(), admin, test.workspaceID, actor.UserID); err != nil {
			t.Fatal(err)
		}
		if err := backend.CanDeliver(t.Context(), actor, result.Session); !errors.Is(err, botchannel.ErrUnauthorized) {
			t.Fatalf("%s revoked delivery = %v", test.name, err)
		}
		if _, err := backend.Process(t.Context(), actor, result.Session, botchannel.Input{Text: "继续", IdempotencyKey: test.name + "-revoked"}); !errors.Is(err, botchannel.ErrUnauthorized) {
			t.Fatalf("%s revoked request = %v", test.name, err)
		}
	}

	// 默认平台代理无需预选 Workspace，不继承同群成员或随机选第一个。
	actor := botchannel.Actor{UserID: admin.SubjectID}
	session := botchannel.Session{Group: true, UserID: admin.SubjectID}
	ambiguous, err := backend.Process(t.Context(), actor, session, botchannel.Input{Text: "分配任务"})
	if err != nil || ambiguous.Execution != nil || ambiguous.Session.WorkspaceID != "" || ambiguous.Session.Mode != larkModeAssistant {
		t.Fatalf("ambiguous workspace = %#v %v", ambiguous, err)
	}
	selected, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: "workspace", Args: []string{workspaceB.ID}})
	if err != nil {
		t.Fatal(err)
	}
	continued, err := backend.Process(t.Context(), actor, selected.Session, botchannel.Input{Text: "继续", IdempotencyKey: "admin-selected"})
	if err != nil || continued.Execution != nil || continued.Session.WorkspaceID != workspaceB.ID || continued.Session.Mode != larkModeAssistant {
		t.Fatalf("own workspace selection lost: %#v %v", continued, err)
	}
}

func TestLarkPlatformGroupUnmentionedInputRequiresKnownTopic(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name         string
		lookupErr    error
		wantEnqueued bool
	}{{"known", nil, true}, {"unknown", botchannel.ErrNotFound, false}} {
		t.Run(test.name, func(t *testing.T) {
			store := &platformChannelStore{lookupErr: test.lookupErr}
			in := platformInbound(conversation.ChatTypeGroup, "我也有个问题")
			in.ExternalThreadID = "topic"
			_, handled, err := (&larkPlatformChannel{store: store}).hook()(t.Context(), in)
			if err != nil || !handled || (len(store.enqueued) == 1) != test.wantEnqueued {
				t.Fatalf("handled=%v enqueued=%#v err=%v", handled, store.enqueued, err)
			}
		})
	}
	unavailable := errors.New("route storage unavailable")
	store := &platformChannelStore{lookupErr: unavailable}
	in := platformInbound(conversation.ChatTypeGroup, "续问")
	in.ExternalThreadID = "topic"
	if _, _, err := (&larkPlatformChannel{store: store}).hook()(t.Context(), in); !errors.Is(err, unavailable) || len(store.enqueued) != 0 {
		t.Fatalf("route outage swallowed: err=%v enqueued=%#v", err, store.enqueued)
	}
}
