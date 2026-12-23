package application

import (
	"errors"
	"testing"

	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// 群关联沿真实执行回执读取；其他成员仅见公开受理状态，本人的私人会话定位不扩散。
func TestGroupSandboxWorksRestrictsPrivateLocationAndHistory(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	if _, err := f.x.Execute(t.Context(), f.p, "sandbox-work", f.q); err != nil {
		t.Fatal(err)
	}
	reader := groupSandboxWorks{Pool: f.x.receipts.(postgresGroupExecutions).pool}
	g, err := f.service.Get(t.Context(), f.p, f.g.ID)
	if err != nil {
		t.Fatal(err)
	}
	works, err := reader.SandboxWorks(t.Context(), f.p, g)
	if err != nil || len(works) != 1 || works[0].ConversationID == "" || works[0].OwnerID != f.p.SubjectID {
		t.Fatalf("owner view: %+v %v", works, err)
	}
	bob := iam.Principal{SubjectID: "bob", Status: iam.UserActive, WorkspaceIDs: []string{"workspace"}}
	_, err = f.service.SetMember(t.Context(), f.p, groups.MemberRequest{GroupChatID: g.ID, ExpectedRevision: g.AudienceRevision, Member: groups.Member{UserID: bob.SubjectID, WorkspaceID: "workspace", Read: true, HistoryFrom: 1}})
	if err != nil {
		t.Fatal(err)
	}
	g, err = f.service.Get(t.Context(), bob, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	works, err = reader.SandboxWorks(t.Context(), bob, g)
	if err != nil || len(works) != 1 || works[0].ConversationID != "" || works[0].TurnID != "" {
		t.Fatalf("member private location leaked: %+v %v", works, err)
	}
	g.Membership.HistoryFrom = f.q.CutoffSeq + 1
	works, err = reader.SandboxWorks(t.Context(), bob, g)
	if err != nil || len(works) != 0 {
		t.Fatalf("historical work leaked: %+v %v", works, err)
	}
}

func TestGroupSandboxWorksRejectsInvalidScopeAndUnavailableStorage(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	g, err := f.service.Get(t.Context(), f.p, f.g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (groupSandboxWorks{}).SandboxWorks(t.Context(), f.p, g); !errors.Is(err, groups.ErrForbidden) {
		t.Fatal(err)
	}
	pool := f.x.receipts.(postgresGroupExecutions).pool
	reader := groupSandboxWorks{Pool: pool}
	foreign := f.p
	foreign.SubjectID = "other"
	if _, err := reader.SandboxWorks(t.Context(), foreign, g); !errors.Is(err, groups.ErrForbidden) {
		t.Fatal(err)
	}
	pool.Close()
	if data, err := reader.SandboxWorks(t.Context(), f.p, g); err == nil || data != nil {
		t.Fatal("unavailable database returned a successful work projection")
	}
}
