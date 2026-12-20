package application

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	diagnosticexecutiontest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/diagnosticexecutiontest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

type diagnosticLearningBodies map[string][]byte

func (b diagnosticLearningBodies) Put(_ context.Context, key string, raw []byte, _ string) (string, error) {
	b[key] = append([]byte(nil), raw...)
	return codemode.Digest(string(raw)), nil
}
func (b diagnosticLearningBodies) Get(_ context.Context, key string, _ int64) ([]byte, error) {
	raw, ok := b[key]
	if !ok {
		return nil, diagnosticexecution.ErrNotFound
	}
	return append([]byte(nil), raw...), nil
}
func (b diagnosticLearningBodies) Delete(_ context.Context, key string) error {
	delete(b, key)
	return nil
}

type diagnosticLearningDirectory struct{}

func (diagnosticLearningDirectory) EnsureRoot(_ context.Context, p iam.Principal) (employee.Instance, error) {
	if p.SubjectID != "owner" {
		return employee.Instance{}, employee.ErrForbidden
	}
	return employee.Instance{EmployeeID: "root", OwnerUserID: "owner", Kind: employee.Root, Lifecycle: employee.Active}, nil
}
func (d diagnosticLearningDirectory) Get(ctx context.Context, p iam.Principal, id string, _ employee.ExecutionScope) (employee.View, error) {
	if id != "root" {
		return employee.View{}, employee.ErrNotFound
	}
	root, err := d.EnsureRoot(ctx, p)
	return employee.View{Instance: root}, err
}

type diagnosticLearningWorks map[string]collaborationrun.Root

func (w diagnosticLearningWorks) GetRoot(_ context.Context, id string) (collaborationrun.Root, error) {
	root, ok := w[id]
	if !ok {
		return root, collaborationrun.ErrNotFound
	}
	return root, nil
}
func (diagnosticLearningWorks) CurrentDelivery(context.Context, string) (collaborationrun.DeliveryJudgment, error) {
	return collaborationrun.DeliveryJudgment{}, collaborationrun.ErrNotFound
}

type diagnosticLearningChat struct {
	*learningChatFake
	history map[string]workspaceagent.ConversationDetail
}

func (c *diagnosticLearningChat) GetConversation(ctx context.Context, p iam.Principal, ws, id string) (workspaceagent.ConversationDetail, error) {
	if id == c.detail.Conversation.ID {
		return c.learningChatFake.GetConversation(ctx, p, ws, id)
	}
	if detail, ok := c.history[id]; ok {
		return detail, nil
	}
	return workspaceagent.ConversationDetail{}, workspaceagent.ErrNotFound
}

type diagnosticLearningFlow struct {
	p           iam.Principal
	chat        *diagnosticLearningChat
	works       diagnosticLearningWorks
	diagnostics *diagnosticexecution.Service
	sources     employeeLearningSources
	learning    *employeelearning.Service
	journal     *codemode.Journal
	schema      json.RawMessage
	code        string
	target      sandboxdiagnostic.Target
	tools       []string
	allowed     bool
}

func newDiagnosticLearningFlow(t *testing.T) *diagnosticLearningFlow {
	memStore := memstore.New()

	t.Helper()
	f := &diagnosticLearningFlow{p: iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}, allowed: true,
		works: diagnosticLearningWorks{}, schema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`),
		target: sandboxdiagnostic.Target{Kind: "development", ID: "development-a", WorkspaceID: "ws", Generation: 1, ExecutionGeneration: 1}, tools: []string{"readFile"},
		code: `export default async function(input: {path: string}, diagnostic: any) { return await diagnostic.readFile({path: input.path}); }`}
	f.chat = &diagnosticLearningChat{learningChatFake: &learningChatFake{detail: workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "conversation", UserID: "owner", WorkspaceID: "ws", ProjectID: "project", Type: workspaceagent.ConversationTypeAssistantChat}}}, history: map[string]workspaceagent.ConversationDetail{}}
	f.diagnostics = &diagnosticexecution.Service{Repository: diagnosticexecutiontest.NewMemoryRepository(), Bodies: diagnosticLearningBodies{}, Authorize: func(_ context.Context, scope diagnosticexecution.Scope) error {
		if !f.allowed || scope.UserID != f.p.SubjectID || scope.Target.WorkspaceID != "ws" {
			return diagnosticexecution.ErrDenied
		}
		return nil
	}}
	f.sources = employeeLearningSources{diagnostics: f.diagnostics, chat: f.chat, runs: f.works, employees: diagnosticLearningDirectory{}}
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	f.learning, err = employeelearning.New(employeelearning.Config{Memory: memStore, Records: backend, Employees: diagnosticLearningDirectory{}, Sources: f.sources, Distiller: memorytest.NativeDistiller(memStore, methodDraftFixture{})})
	if err != nil {
		t.Fatal(err)
	}
	f.journal, err = codemode.NewJournal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.journal.Close(); err != nil {
			t.Error(err)
		}
	})
	return f
}

func (f *diagnosticLearningFlow) execute(t *testing.T, turn, work string, method *sandboxdiagnostic.ExecutableScript) (employeelearning.Source, codemode.Record) {
	t.Helper()
	conversation := f.chat.detail.Conversation
	f.chat.detail.Turns = append(f.chat.detail.Turns, workspaceagent.Turn{ID: turn, ConversationID: conversation.ID, UserID: conversation.UserID, WorkspaceID: conversation.WorkspaceID, WorkRootID: work, Status: workspaceagent.TurnSucceeded})
	f.works[work] = collaborationrun.Root{ID: work, OwnerUserID: conversation.UserID, WorkspaceID: conversation.WorkspaceID, ConversationID: conversation.ID}
	request := sandboxdiagnostic.Request{DelegationID: "delegation-" + turn, ContextID: "context-" + turn, UserID: conversation.UserID, Target: f.target, Origin: &sandboxdiagnostic.Origin{ConversationID: conversation.ID, TurnID: turn, ProjectID: conversation.ProjectID, AudienceKind: "personal", AudienceID: conversation.UserID}}
	identity := struct {
		diagnosticexecution.Scope
		diagnosticMethodIdentity
	}{Scope: diagnosticexecution.ScopeOf(request), diagnosticMethodIdentity: diagnosticMethodIdentity{InputSchema: f.schema, RequiredTools: f.tools}}
	code := f.code
	if method != nil {
		identity.MethodID, identity.MethodRevision, identity.MethodSourceDigest = method.ID, method.Revision, method.SourceDigest
		identity.InputSchema, identity.RequiredTools, code = method.InputSchema, method.RequiredTools, method.Code
	}
	rawIdentity, err := json.Marshal(identity)
	if err != nil {
		t.Fatal(err)
	}
	id, result, err := f.journal.Execute(t.Context(), string(rawIdentity), codemode.Runner{}, codemode.Request{Code: code, Input: json.RawMessage(`{"path":"README.md"}`)}, codemode.Tools{"readFile": func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{"text":"真实只读查询回执"}`), nil
	}})
	if err != nil || result.Status != "completed" || result.CompiledDigest == "" {
		t.Fatalf("journal execution=%+v err=%v", result, err)
	}
	for _, phase := range []string{"accepted", "terminal"} {
		raw, digest, err := f.journal.Artifact(id, phase)
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := f.diagnostics.Accept(t.Context(), request, sandboxdiagnostic.ExecutionArtifact{ExecutionID: id, Phase: phase, Digest: digest, Body: raw})
		if err != nil || receipt.Digest != digest {
			t.Fatalf("durable %s receipt=%+v err=%v", phase, receipt, err)
		}
		if err := f.journal.Acknowledge(id, phase, receipt.Digest); err != nil {
			t.Fatal(err)
		}
	}
	record, err := f.journal.Record(id)
	if err != nil {
		t.Fatal(err)
	}
	return employeelearning.Source{WorkspaceID: conversation.WorkspaceID, ProjectID: conversation.ProjectID, ConversationID: conversation.ID, TurnID: turn, DiagnosticDelegationID: request.DelegationID, DiagnosticExecutionID: id}, record
}

func (f *diagnosticLearningFlow) candidate(t *testing.T) (employeelearning.Source, employee.Experience) {
	t.Helper()
	source, _ := f.execute(t, "original", "work-original", nil)
	evidence, err := f.learning.Capture(t.Context(), f.p, "root", source)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Outcome != "unknown" || evidence.TestsExecuted || evidence.Executable == nil {
		t.Fatalf("execution completion fabricated validation: %+v", evidence)
	}
	if err := f.learning.Distill(t.Context(), f.p, "root", evidence); err != nil {
		t.Fatal(err)
	}
	page, err := f.learning.Experience(t.Context(), f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if err != nil || len(page.Items) != 1 || page.Items[0].State != "candidate" {
		t.Fatalf("candidate=%+v err=%v", page, err)
	}
	return source, page.Items[0]
}

func (f *diagnosticLearningFlow) feedback(execution string, positive bool, index int) {
	text := "诊断验证不通过 " + execution
	if positive {
		text = "诊断验证通过 " + execution
	}
	id := "feedback-" + strconv.Itoa(index)
	conversation := f.chat.detail.Conversation
	f.chat.detail.Turns = append(f.chat.detail.Turns, workspaceagent.Turn{ID: id, ConversationID: conversation.ID, WorkspaceID: conversation.WorkspaceID, UserID: conversation.UserID, MessageID: id, Text: text, Status: workspaceagent.TurnSucceeded})
	f.chat.detail.Messages = append(f.chat.detail.Messages, workspaceagent.Message{ID: id, ConversationID: conversation.ID, TurnID: id, Role: "user", Text: text, CreatedAt: time.Date(2026, 11, 5, 0, index, 0, 0, time.UTC)})
}

func (f *diagnosticLearningFlow) generalize(t *testing.T, entry employee.Experience) employeelearning.Source {
	t.Helper()
	prior := f.chat.detail
	f.chat.history[prior.Conversation.ID] = prior
	conversation := prior.Conversation
	conversation.ID, conversation.ProjectID = "another-conversation", "another-project"
	f.chat.detail = workspaceagent.ConversationDetail{Conversation: conversation}
	method := fixedDiagnosticFlowMethod(f, entry)
	source, record := f.execute(t, "cross-project", "work-cross-project", &method)
	methods, err := (diagnosticLearningMethods{sources: f.sources, learning: f.learning}).Methods(t.Context(), f.p, diagnosticFlowRequest(t, record))
	if err != nil || len(methods) != 1 || methods[0].ID != method.ID || methods[0].Revision != method.Revision {
		t.Fatalf("authorized cross-project method injection=%+v err=%v", methods, err)
	}
	f.feedback(source.DiagnosticExecutionID, true, 2)
	results, err := f.learning.ReconcileAdoptions(t.Context(), f.p, "root", source)
	if err != nil || len(results) != 1 || results[0].State != "applied" {
		t.Fatalf("cross-project reconciliation=%+v err=%v", results, err)
	}
	return source
}

func TestDiagnosticLearningFlowKeepsAdoptedScriptPrivate(t *testing.T) {
	t.Parallel()
	f := newDiagnosticLearningFlow(t)
	_, entry := f.candidate(t)
	request := sandboxdiagnostic.Request{Target: sandboxdiagnostic.Target{WorkspaceID: "ws"}, Origin: &sandboxdiagnostic.Origin{ConversationID: "conversation", TurnID: "original", ProjectID: "project"}}
	methods, err := (diagnosticLearningMethods{sources: f.sources, learning: f.learning}).Methods(t.Context(), f.p, request)
	if err != nil || len(methods) != 1 {
		t.Fatalf("injected methods=%+v err=%v", methods, err)
	}
	method := methods[0]
	if method.ID != entry.ID || method.Revision != strconv.FormatUint(entry.Revision, 10) || method.Code != f.code || method.SourceDigest != codemode.Digest(f.code) || !equalDiagnosticSchema(method.InputSchema, f.schema) {
		t.Fatalf("frozen method identity changed: %+v", method)
	}
	next, record := f.execute(t, "independent", "work-independent", &method)
	f.feedback(next.DiagnosticExecutionID, true, 1)
	proof, err := f.sources.ResolveAdoption(t.Context(), f.p, next, entry.ID, entry.Revision)
	if err != nil || !proof.Loaded || !proof.Applied || !proof.DiagnosticVerified || proof.TestsExecuted || proof.WorkID != "work-independent" || proof.SourceDigest != method.SourceDigest || proof.CompiledDigest != record.Execution.CompiledDigest {
		t.Fatalf("adoption proof=%+v err=%v", proof, err)
	}
	results, err := f.learning.ReconcileAdoptions(t.Context(), f.p, "root", next)
	if err != nil || len(results) != 1 || results[0].State != "applied" {
		t.Fatalf("reconciliation=%+v err=%v", results, err)
	}
	page, err := f.learning.Experience(t.Context(), f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if err != nil || len(page.Items) != 1 || page.Items[0].State != "active" || page.Items[0].Generalized {
		t.Fatalf("same-project adoption=%+v err=%v", page, err)
	}
	crossProject := f.generalize(t, page.Items[0])
	page, err = f.learning.Experience(t.Context(), f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if err != nil || len(page.Items) != 1 || !page.Items[0].Generalized {
		t.Fatalf("independent cross-project adoption did not generalize: %+v err=%v", page, err)
	}
	if automatic, err := f.learning.Automatic(t.Context(), f.p, "root"); err != nil || len(automatic) != 0 {
		t.Fatalf("the personal diagnostic method was queued for shared publication: %+v, %v", automatic, err)
	}
	ref := employeelearning.ExperienceRef{EmployeeID: "root", EntryID: page.Items[0].ID, Revision: page.Items[0].Revision}
	requestForPublication := employeelearning.FormRequest{EmployeeID: "root", WorkspaceID: "ws", Name: "复用诊断方法", Intent: "共享诊断方法", RequireConfirmation: true, ExperienceRefs: []employeelearning.ExperienceRef{ref}}
	if _, err := f.learning.Form(t.Context(), f.p, "share-personal-diagnostic", requestForPublication); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("the personal diagnostic method entered a confirmation plan: %v", err)
	}
	formation := newExecutableFormationFixture(t)
	formation.publisher.learning = f.learning
	formation.formation.Request.WorkspaceID = "ws"
	if _, err := formation.publisher.skillExecutable(t.Context(), f.p, formation.formation, page.Items); !errors.Is(err, employee.ErrForbidden) || len(formation.blobs.values) != 0 {
		t.Fatalf("personal diagnostic script reached the workspace registry: %v", err)
	}
	if strings.Contains(page.Items[0].Content, "export default") {
		t.Fatal("private source leaked into experience text")
	}
	f.feedback(crossProject.DiagnosticExecutionID, false, 3)
	active, err := f.learning.Experience(t.Context(), f.p, employee.ExperienceQuery{EmployeeID: "root", State: "active"})
	if err != nil || len(active.Items) != 1 || active.Items[0].Generalized {
		t.Fatalf("cross-project denial retained generalization: %+v err=%v", active, err)
	}
	f.chat.history[f.chat.detail.Conversation.ID] = f.chat.detail
	f.chat.detail = f.chat.history[next.ConversationID]
	f.feedback(next.DiagnosticExecutionID, false, 4)
	active, err = f.learning.Experience(t.Context(), f.p, employee.ExperienceQuery{EmployeeID: "root", State: "active"})
	if err != nil || len(active.Items) != 0 {
		t.Fatalf("latest denial retained active method: %+v err=%v", active, err)
	}
	candidates, err := f.learning.Experience(t.Context(), f.p, employee.ExperienceQuery{EmployeeID: "root", State: "candidate"})
	if err != nil || len(candidates.Items) != 1 || candidates.Items[0].Generalized {
		t.Fatalf("latest denial did not remove validation: %+v err=%v", candidates, err)
	}
}

func equalDiagnosticSchema(a, b json.RawMessage) bool {
	var left, right any
	return json.Unmarshal(a, &left) == nil && json.Unmarshal(b, &right) == nil && reflect.DeepEqual(left, right)
}
