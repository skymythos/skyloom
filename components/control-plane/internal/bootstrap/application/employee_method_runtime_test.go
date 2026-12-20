package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	personal "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"
	"github.com/jackc/pgx/v5/pgxpool"
)

type methodSourceFixture struct{ authority *employeeLearningSources }

func (f *methodSourceFixture) Resolve(ctx context.Context, p iam.Principal, source employeelearning.Source) (employeelearning.ResolvedSource, error) {
	if source.ConversationID == "old" {
		return employeelearning.ResolvedSource{WorkID: "prior-work", Outcome: "success", Text: "真实先前工作"}, nil
	}
	if f.authority == nil {
		return employeelearning.ResolvedSource{}, employee.ErrUnavailable
	}
	return f.authority.Resolve(ctx, p, source)
}
func (f *methodSourceFixture) ResolveAdoption(ctx context.Context, p iam.Principal, source employeelearning.Source, id string, revision uint64) (employeelearning.AdoptionProof, error) {
	if f.authority == nil {
		return employeelearning.AdoptionProof{}, employee.ErrUnavailable
	}
	return f.authority.ResolveAdoption(ctx, p, source, id, revision)
}

type methodDraftFixture struct{}

func (methodDraftFixture) Distill(context.Context, personal.DistillationRequest) ([]personal.CandidateDraft, error) {
	return []personal.CandidateDraft{{Title: "核验方法", Content: "私有方法正文绝不能流入Postgres。执行构建，再核对真实测试回执。"}}, nil
}
func TestEmployeeMethodActualDelegationAndPreparedReceipt(t *testing.T) {
	t.Parallel()
	memStore := memstore.New()

	var pool *pgxpool.Pool
	a, root, activation, roles, _, p := autoRuntimeFixture(t, func(_ *roleAutoAuthority, value *pgxpool.Pool, _ *collaborationrun.RootProofRequest) { pool = value })
	if _, err := pool.Exec(t.Context(), employee.SchemaSQL); err != nil {
		t.Fatal(err)
	}
	p.Status = iam.UserActive
	p.WorkspaceIDs = []string{"ws"}
	employees := employee.New(employee.Config{Store: employee.NewPostgresStore(pool)})
	emp, err := employees.EnsureRoot(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	sourceAuthority := &methodSourceFixture{}
	learning, err := employeelearning.New(employeelearning.Config{Memory: memStore, Records: backend, Employees: employees, Sources: sourceAuthority, Distiller: memorytest.NativeDistiller(memStore, methodDraftFixture{})})
	if err != nil {
		t.Fatal(err)
	}
	source := employeelearning.Source{WorkspaceID: "ws", ConversationID: "old", TurnID: "old-turn"}
	e, err := learning.Capture(t.Context(), p, emp.EmployeeID, source)
	if err != nil {
		t.Fatal(err)
	}
	if err = learning.Distill(t.Context(), p, emp.EmployeeID, e); err != nil {
		t.Fatal(err)
	}
	page, err := learning.Experience(t.Context(), p, employee.ExperienceQuery{EmployeeID: emp.EmployeeID})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("candidate %v %v", page, err)
	}
	method := page.Items[0]
	a.employees, a.learning = employees, learning
	raw, _ := json.Marshal(map[string]any{"employeeId": emp.EmployeeID, "entryId": method.ID, "revision": method.Revision, "sessionId": "child", "instruction": "执行当前工作"})
	answer, err := a.applyEmployeeMethod(t.Context(), p, root, activation, raw)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		InvocationID string `json:"invocationId"`
	}
	if json.Unmarshal(answer, &result) != nil || len(roles.starts) != 1 {
		t.Fatalf("real start %s %+v", answer, roles.starts)
	}
	d, err := a.repo.GetDelegation(t.Context(), result.InvocationID)
	if err != nil {
		t.Fatal(err)
	}
	var persisted string
	if err = pool.QueryRow(t.Context(), `SELECT row_to_json(d)::text FROM collaboration_delegations d WHERE id=$1`, d.ID).Scan(&persisted); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(persisted, method.Content) || strings.Contains(persisted, "私有方法正文") {
		t.Fatal("private method stored in PG row")
	}
	if strings.Contains(roles.starts[0].Instruction, method.Content) {
		t.Fatal("method body leaked to durable Delegate input")
	}
	// 真实委派已有，尚未经过preparer时不能伪造方法采用。
	if _, err = a.MethodUse(t.Context(), p, root.ID, root.SourceTurnID, method.ID, method.Revision, "artifact"); err == nil {
		t.Fatal("running execution became Applied")
	}
	input := managedruntime.StartRequest{InvocationID: d.ID, SessionID: d.TargetSessionID, Instruction: roles.starts[0].Instruction, Workspace: managedruntime.WorkspaceBinding{WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID}}
	frozen, group, err := a.EmployeeMemberInstructions(t.Context(), p, input)
	if err != nil || group || len(frozen) != 1 || !strings.Contains(frozen[0].Content, method.Content) {
		t.Fatalf("file method injection %+v %v", frozen, err)
	}
	if _, err = a.service.Complete(t.Context(), d.ID, d.Fence, collaborationrun.TerminalEvidence{State: collaborationrun.DelegationSucceeded, ExecutionID: d.ExecutionID, CompletionID: "actual-completion"}); err != nil {
		t.Fatal(err)
	}
	if _, err = a.MethodUse(t.Context(), p, root.ID, root.SourceTurnID, method.ID, method.Revision, "artifact"); err == nil {
		t.Fatal("completion without checked delivery became Applied")
	}
	review, err := a.repo.RecordReview(t.Context(), collaborationrun.ReviewInput{RootID: root.ID, DelegationID: d.ID, RequirementRevision: root.RequirementRevision, ArtifactDigest: "artifact", Conclusion: "checked", EvidenceRef: "test-log", Tested: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.repo.RecordDelivery(t.Context(), collaborationrun.DeliveryInput{RootID: root.ID, ExpectedRequirementRevision: root.RequirementRevision, ReviewReceiptID: review.ID, ArtifactDigest: "artifact", Tested: true}); err != nil {
		t.Fatal(err)
	}
	receipt, err := a.MethodUse(t.Context(), p, root.ID, root.SourceTurnID, method.ID, method.Revision, "artifact")
	if err != nil || receipt != d.ID+":"+review.ID {
		t.Fatalf("actual execution + prepared method + checked review %s %v", receipt, err)
	}
	if _, err = a.applyEmployeeMethod(t.Context(), p, root, activation, raw); err != nil || len(roles.starts) != 1 {
		t.Fatalf("repeat executed twice %v %+v", err, roles.starts)
	}
	if _, err = a.MethodUse(t.Context(), p, root.ID, root.SourceTurnID, method.ID, method.Revision, "other-artifact"); !errors.Is(err, employee.ErrNotFound) {
		t.Fatalf("foreign artifact %v", err)
	}
	chat := &learningChatFake{detail: workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: root.ConversationID, UserID: p.SubjectID, WorkspaceID: root.WorkspaceID, Type: workspaceagent.ConversationTypeAgentSession}, Turns: []workspaceagent.Turn{{ID: root.SourceTurnID, Status: workspaceagent.TurnSucceeded, WorkRootID: root.ID}}}}
	sourceAuthority.authority = &employeeLearningSources{chat: chat, runs: a.repo, uses: a}
	applications, err := learning.ReconcileAdoptions(t.Context(), p, emp.EmployeeID, employeelearning.Source{WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, TurnID: root.SourceTurnID})
	if err != nil || len(applications) != 1 || applications[0].State != "applied" {
		t.Fatalf("actual runtime adoption %+v %v", applications, err)
	}
	verified, err := learning.Experience(t.Context(), p, employee.ExperienceQuery{EmployeeID: emp.EmployeeID, State: "active"})
	if err != nil || len(verified.Items) != 1 {
		t.Fatalf("actual checked execution did not activate method %+v %v", verified, err)
	}

}

func TestEmployeeMemberGroupInheritsOnlySharedFrozenSources(t *testing.T) {
	t.Parallel()
	reader := &memberInstructionConversationReader{detail: workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "conversation-a", WorkspaceID: "workspace-a", UserID: "user-a"}, Turns: []workspaceagent.Turn{{ID: "parent-turn", WorkspaceID: "workspace-a", ConversationID: "conversation-a", UserID: "user-a", Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{
		{Kind: "personal", Enabled: true, Content: "本人私人指令"}, {Kind: "project", Enabled: true, Content: "本人项目正文"}, {Kind: "employee_experience", Enabled: true, Content: "Root私有经验"},
		{Kind: "group_context_binding", ID: "g", Enabled: true, Content: "snapshot-ref"}, {Kind: "group_context", Enabled: true, Content: "共享群摘要与来源"},
	}}}}}}
	preparer := managedRoleRuntimePreparer{instructions: reader}
	p := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	got, err := preparer.memberInstructionContext(t.Context(), p, managedruntime.StartRequest{UserID: "user-a", TurnID: "parent-turn", Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "workspace-a", ConversationID: "conversation-a"}})
	if err != nil || !strings.Contains(got, "共享群摘要") || !strings.Contains(got, "snapshot-ref") {
		t.Fatalf("frozen group %q %v", got, err)
	}
	for _, forbidden := range []string{"本人私人", "本人项目", "Root私有"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("private memory leaked %q", got)
		}
	}
}
