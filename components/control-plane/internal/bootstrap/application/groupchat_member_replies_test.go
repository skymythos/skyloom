package application

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

type groupMemberRepoFixture struct {
	root         collaborationrun.Root
	participants []collaborationrun.Participant
	delegations  []collaborationrun.Delegation
	identities   map[string]string
}

func (f groupMemberRepoFixture) GetRoot(context.Context, string) (collaborationrun.Root, error) {
	return f.root, nil
}
func (f groupMemberRepoFixture) ListParticipants(context.Context, string) ([]collaborationrun.Participant, error) {
	return f.participants, nil
}
func (f groupMemberRepoFixture) ListDelegations(context.Context, string) ([]collaborationrun.Delegation, error) {
	return f.delegations, nil
}
func (f groupMemberRepoFixture) EmployeeForProfile(_ context.Context, q collaborationrun.ProfileQuery) (string, error) {
	if q.OwnerUserID != f.root.OwnerUserID || q.WorkspaceID != f.root.WorkspaceID {
		return "", groups.ErrForbidden
	}
	return f.identities[q.FrozenDigest], nil
}

type groupMemberExecutionsFixture struct {
	values map[string]managedruntime.Execution
	onGet  func()
}

func (f groupMemberExecutionsFixture) Get(_ context.Context, p iam.Principal, ws, conv, id string, target *collaboration.ExecutionTarget) (managedruntime.Execution, error) {
	if p.SubjectID != "owner" || ws != "workspace" || conv != "conversation" || target == nil || target.Generation != 3 || target.EnvironmentID != "sandbox" {
		return managedruntime.Execution{}, groups.ErrForbidden
	}
	if f.onGet != nil {
		f.onGet()
	}
	return f.values[id], nil
}

type groupMemberEmployeesFixture struct{ revoked bool }

func (f *groupMemberEmployeesFixture) PrepareExecution(ctx context.Context, p iam.Principal, id string, scope employee.ExecutionScope) (employee.View, error) {
	return f.Get(ctx, p, id, scope)
}

func (f *groupMemberEmployeesFixture) Get(_ context.Context, p iam.Principal, id string, scope employee.ExecutionScope) (employee.View, error) {
	if f.revoked || scope.AudienceKind != "group" || scope.AudienceID == "" {
		return employee.View{}, employee.ErrForbidden
	}
	kind := employee.Professional
	if id == "root-author" {
		kind = employee.Root
	}
	return employee.View{Instance: employee.Instance{EmployeeID: id, OwnerUserID: p.SubjectID, Kind: kind, Lifecycle: employee.Active, Revision: 1, Configuration: &employee.Configuration{Instructions: "Do the work", Capabilities: []employee.CapabilityRef{}}, TemplateID: "role-asset"}, Readiness: employee.Readiness{State: employee.Ready}}, nil
}

func TestGroupSelectedMemberFinalRequiresExactEmployeeAndCompletion(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"success", "late-completion", "same-role-other-employee", "selected-failed", "revoked-before-publish", "wrong-completion", "wrong-source-turn", "private-work", "stale-requirement", "stale-binding"} {
		t.Run(mode, func(t *testing.T) {
			f := newGroupExecutionFixture(t)
			if _, err := f.x.Execute(t.Context(), f.p, "execute", f.q); err != nil {
				t.Fatal(err)
			}
			identities := &groupMemberEmployeesFixture{}
			f.x.employees = identities
			f.chats.detail.Turns = []chat.Turn{{ID: "actual-turn", Status: chat.TurnSucceeded, WorkRootID: "work", Instructions: &chat.InstructionSnapshot{Sources: []chat.InstructionSource{{Kind: "group_context", ID: f.q.SnapshotID, Enabled: true}, {Kind: "employee_assignment", ID: "employee", Enabled: true}, {Kind: "employee_identity", ID: "root-author", Enabled: true}}}}}
			f.chats.detail.Messages = []chat.Message{{TurnID: "actual-turn", Role: "assistant", Text: "Root最终综合结论"}}
			target := collaborationrun.ExecutionTarget{Kind: collaborationrun.TargetDevelopmentEnvironment, ID: "sandbox", Generation: 3}
			value, _ := identities.Get(t.Context(), f.p, "employee", employee.ExecutionScope{AudienceKind: "group", AudienceID: f.g.ID})
			snapshot := value.ExecutionReference()
			selected := collaborationrun.Participant{EmployeeID: "employee", SessionID: "selected-session", AgentID: snapshot.AssetID, ReleaseID: snapshot.ReleaseID, ReleaseVersion: snapshot.Version, ReleaseDigest: snapshot.Digest, OwnerUserID: "owner", WorkspaceID: "workspace", ProfileDigest: "selected-profile", Execution: target}
			other := selected
			other.EmployeeID = "other-employee"
			other.AgentID = "other-employee"
			other.SessionID = "other-session"
			other.ProfileDigest = "other-profile"
			now := time.Now()
			makeDelegation := func(id, session string, at time.Time) collaborationrun.Delegation {
				execution := managedrole.ExecutionID(id)
				return collaborationrun.Delegation{ID: id, RootID: "work", SourceTurnID: "actual-turn", TargetSessionID: session, TargetAgentID: "employee", Execution: target, ExecutionID: execution, CompletionID: execution + ":succeeded", State: collaborationrun.DelegationSucceeded, CreatedAt: at}
			}
			chosen := makeDelegation("selected-delegation", selected.SessionID, now)
			outsider := makeDelegation("other-delegation", other.SessionID, now.Add(time.Second))
			outsider.TargetAgentID = other.AgentID
			repo := groupMemberRepoFixture{root: collaborationrun.Root{ID: "work", OwnerUserID: "owner", WorkspaceID: "workspace", ConversationID: "conversation", SourceTurnID: "actual-turn", Audience: collaborationrun.Audience{Kind: collaborationrun.AudienceGroup, ID: f.g.ID}}, participants: []collaborationrun.Participant{selected, other}, delegations: []collaborationrun.Delegation{chosen, outsider}, identities: map[string]string{"selected-profile": "employee", "other-profile": "other-employee"}}
			candidate := json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"result","props":{}}}}`)
			content := func(text, tool string) []contentv1.Part {
				return chatcontent.FromResult(text, []contentv1.Artifact{{ToolCallID: tool, Candidate: candidate}})
			}
			remote := groupMemberExecutionsFixture{values: map[string]managedruntime.Execution{chosen.ExecutionID: {ID: chosen.ExecutionID, State: managedruntime.StateCompleted, Text: "专业员工公开贡献", Content: content("专业员工公开贡献", "selected-tool")}, outsider.ExecutionID: {ID: outsider.ExecutionID, State: managedruntime.StateCompleted, Text: "未选择员工的私有贡献", Content: content("未选择员工的私有贡献", "private-tool")}}}
			switch mode {
			case "late-completion":
				repo.delegations[0].State = collaborationrun.DelegationAccepted
				repo.delegations[0].CompletionID = ""
			case "same-role-other-employee":
				repo.identities["selected-profile"] = "other-employee"
			case "selected-failed":
				repo.delegations[0].State = collaborationrun.DelegationFailed
				repo.delegations[0].CompletionID = chosen.ExecutionID + ":failed"
				remote.values[chosen.ExecutionID] = managedruntime.Execution{ID: chosen.ExecutionID, State: managedruntime.StateFailed, Text: "private-stack-secret", Content: content("secret", "selected-tool")}
			case "revoked-before-publish":
				remote.onGet = func() { identities.revoked = true }
			case "wrong-completion":
				repo.delegations[0].CompletionID = "other-completion"
			case "private-work":
				repo.root.Audience = collaborationrun.Audience{Kind: collaborationrun.AudienceDirect}
			case "stale-requirement":
				repo.root.RequirementRevision = 2
			case "stale-binding":
				repo.participants[0].BindingRevision = 2
			case "wrong-source-turn":
				repo.delegations[0].SourceTurnID = "unrelated-turn"
			}
			f.x.members = &groupMemberReplies{repo: repo, executions: remote}
			_ = reconcileGroupReplies(t.Context(), f.x.receipts.(postgresGroupExecutions), f.x, f.service, groupIMIdentityFixture{f.p})
			snap, err := f.service.Context(t.Context(), f.p, groups.ReadRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID})
			if err != nil {
				t.Fatal(err)
			}
			if mode == "late-completion" {
				if len(snap.Messages) != 2 || snap.Messages[1].ActorID != "root-author" {
					t.Fatalf("Root final incorrectly waits for member: %+v", snap.Messages)
				}
				repo.delegations[0] = chosen
				f.x.members.repo = repo
				if err = reconcileGroupReplies(t.Context(), f.x.receipts.(postgresGroupExecutions), f.x, f.service, groupIMIdentityFixture{f.p}); err != nil {
					t.Fatal(err)
				}
				again, e := f.service.Context(t.Context(), f.p, groups.ReadRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID})
				if e != nil || len(again.Messages) != 3 || again.Messages[2].ActorID != "employee" {
					t.Fatalf("late completion lost or Root duplicated: %+v %v", again.Messages, e)
				}
			} else if mode == "success" || mode == "selected-failed" {
				if mode == "success" && (len(snap.Messages) < 2 || len(snap.Messages[1].Content) != 2 || snap.Messages[1].Content[0].ToolCallID != "selected-tool") {
					t.Fatalf("selected UI attribution lost: %+v", snap.Messages)
				}
				if len(snap.Messages) != 3 || snap.Messages[1].ActorID != "employee" || snap.Messages[2].ActorID != "root-author" {
					t.Fatalf("wrong author attribution: %+v", snap.Messages)
				}
				if strings.Contains(snap.Messages[1].Text, "private") || strings.Contains(snap.Messages[1].Text, "未选择") {
					t.Fatalf("private details leaked: %+v", snap.Messages[1])
				}
				if mode == "selected-failed" && len(chatcontent.Artifacts(snap.Messages[1].Content)) != 0 {
					t.Fatal("failed execution published its successful UI")
				}
				if mode == "success" && snap.Messages[1].Text != "专业员工公开贡献" {
					t.Fatal("selected final missing")
				}
				if err = reconcileGroupReplies(t.Context(), f.x.receipts.(postgresGroupExecutions), f.x, f.service, groupIMIdentityFixture{f.p}); err != nil {
					t.Fatal(err)
				}
				again, err := f.service.Context(t.Context(), f.p, groups.ReadRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID})
				if err != nil || again.CutoffSeq != snap.CutoffSeq {
					t.Fatal("duplicate worker republished completion")
				}
			} else if mode == "same-role-other-employee" || mode == "wrong-source-turn" || mode == "stale-requirement" || mode == "stale-binding" {
				if len(snap.Messages) != 2 || snap.Messages[1].ActorID != "root-author" {
					t.Fatalf("unselected member impersonated: %+v", snap.Messages)
				}
			} else if len(snap.Messages) != 1 {
				t.Fatalf("unverified contribution published: %+v", snap.Messages)
			}
		})
	}
}
