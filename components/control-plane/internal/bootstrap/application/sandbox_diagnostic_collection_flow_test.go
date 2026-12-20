package application

import (
	"context"
	"encoding/json"
	"errors"
	appdiag "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/sandboxdiagnostics"
	"strings"
	"testing"

	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

type diagnosticCollectingFlowTransport struct {
	*diagnosticTransportFixture
	run func(context.Context, sandboxdiagnostic.Request, sandboxdiagnostic.Collector) (sandboxdiagnostic.Report, error)
}

func (f *diagnosticCollectingFlowTransport) DiagnoseWithCollector(ctx context.Context, endpoint diagnostics.Endpoint, request sandboxdiagnostic.Request, collector sandboxdiagnostic.Collector) (sandboxdiagnostic.Report, error) {
	f.calls++
	f.request, f.endpoint = request, endpoint
	return f.run(ctx, request, collector)
}

type diagnosticCollectingFlowResources struct {
	*diagnosticResourceFixture
	chat *diagnosticLearningChat
}

func (f diagnosticCollectingFlowResources) GetConversation(ctx context.Context, p iam.Principal, ws, id string) (workspaceagent.ConversationDetail, error) {
	return f.chat.GetConversation(ctx, p, ws, id)
}

type diagnosticCollectingFlow struct {
	learning      *diagnosticLearningFlow
	service       *appdiag.Service
	transport     *diagnosticCollectingFlowTransport
	principals    *learningPrincipalsFake
	request       sandboxdiagnostic.Request
	entry         employee.Experience
	original      string
	targetAllowed bool
	execution     string
	accepted      int
	collectErr    error
	before        func(string, *sandboxdiagnostic.Request)
}

func newDiagnosticCollectingFlow(t *testing.T) *diagnosticCollectingFlow {
	memStore := memstore.New()

	t.Helper()
	learning := newDiagnosticLearningFlow(t)
	learning.target = sandboxdiagnostic.Target{Kind: "task", ID: "task-a", WorkspaceID: "ws", Generation: 1, ExecutionGeneration: 1}
	learning.sources.tasks = diagnosticCollectionTaskSnapshots{}
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	learning.learning, err = employeelearning.New(employeelearning.Config{Memory: memStore, Records: backend, Sources: learning.sources, Employees: diagnosticLearningDirectory{}, Distiller: memorytest.NativeDistiller(memStore, methodDraftFixture{})})
	if err != nil {
		t.Fatal(err)
	}
	source, entry := learning.candidate(t)
	service, _, _, _, _, _ := newDiagnosticFlowFixture()
	f := &diagnosticCollectingFlow{learning: learning, service: service, entry: entry, original: source.DiagnosticDelegationID, targetAllowed: true, principals: &learningPrincipalsFake{p: learning.p}}
	learning.chat.detail.Turns = append(learning.chat.detail.Turns, workspaceagent.Turn{ID: "collect-turn", ConversationID: "conversation", WorkspaceID: "ws", UserID: "owner", WorkRootID: "collect-work", Status: workspaceagent.TurnSucceeded})
	learning.works["collect-work"] = collaborationrun.Root{ID: "collect-work", WorkspaceID: "ws", OwnerUserID: "owner", ConversationID: "conversation"}
	f.request = sandboxdiagnostic.Request{UserID: "owner", DelegationID: "collect-delegation", ContextID: "collect-context", Question: "核对实际持久收集", Target: sandboxdiagnostic.Target{Kind: "task", ID: "task-a", WorkspaceID: "ws"}, Origin: &sandboxdiagnostic.Origin{ConversationID: "conversation", TurnID: "collect-turn", ProjectID: "project", AudienceKind: "personal", AudienceID: "owner"}, Methods: []sandboxdiagnostic.ExecutableScript{{ID: "caller-injected-method", Code: "untrusted caller code"}}}
	service.Chat = diagnosticCollectingFlowResources{diagnosticResourceFixture: &diagnosticResourceFixture{}, chat: learning.chat}
	service.Principals, service.Executions = f.principals, learning.diagnostics
	service.Methods = &diagnosticLearningMethods{sources: learning.sources, learning: learning.learning}
	service.Tasks = diagnosticTaskTargetFunc(func(_ context.Context, p iam.Principal, target sandboxdiagnostic.Target) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error) {
		if !f.targetAllowed || p.SubjectID != "owner" || target.ID != "task-a" && target.ID != "task-b" || target.WorkspaceID != "ws" || target.OwnerID != p.SubjectID {
			return target, diagnostics.Endpoint{}, nil, workspaceagent.ErrForbidden
		}
		target.Generation, target.ExecutionGeneration = 4, 2
		return target, diagnostics.Endpoint{ManagementURL: "http://10.0.0.8:8081", Identity: sandboxidentity.Identity{Kind: "task", ID: target.ID, Generation: 4}}, []sandboxdiagnostic.Evidence{{Source: "persisted_task_state", Text: "saved state"}}, nil
	})
	learning.diagnostics.Authorize = service.AuthorizeScope
	f.transport = &diagnosticCollectingFlowTransport{diagnosticTransportFixture: &diagnosticTransportFixture{}}
	f.transport.run = func(ctx context.Context, request sandboxdiagnostic.Request, collector sandboxdiagnostic.Collector) (sandboxdiagnostic.Report, error) {
		return f.collect(t, ctx, request, collector)
	}
	service.Transport = f.transport
	return f
}

func (f *diagnosticCollectingFlow) collect(t *testing.T, ctx context.Context, request sandboxdiagnostic.Request, collector sandboxdiagnostic.Collector) (sandboxdiagnostic.Report, error) {
	t.Helper()
	if request.Target.Generation != 4 || request.Target.ExecutionGeneration != 2 || request.Target.OwnerID != "owner" || request.Model == nil || request.Model.APIKey != "private-model-key" {
		t.Fatalf("request did not freeze authoritative target/model: %+v", request.Target)
	}
	if len(request.Methods) != 1 || request.Methods[0].ID != f.entry.ID {
		t.Fatalf("caller method was not replaced by authorized employee method: %+v", request.Methods)
	}
	method := request.Methods[0]
	identity := struct {
		diagnosticexecution.Scope
		diagnosticMethodIdentity
	}{Scope: diagnosticexecution.ScopeOf(request), diagnosticMethodIdentity: diagnosticMethodIdentity{MethodID: method.ID, MethodRevision: method.Revision, MethodSourceDigest: method.SourceDigest, InputSchema: method.InputSchema, RequiredTools: method.RequiredTools}}
	rawIdentity, err := json.Marshal(identity)
	if err != nil {
		t.Fatal(err)
	}
	id, result, err := f.learning.journal.Execute(ctx, string(rawIdentity), codemode.Runner{}, codemode.Request{Code: method.Code, Input: json.RawMessage(`{"path":"README.md"}`)}, codemode.Tools{"readFile": func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{"text":"actual collected read receipt"}`), nil
	}})
	if err != nil || result.Status != "completed" {
		t.Fatalf("actual execution=%+v err=%v", result, err)
	}
	f.execution = id
	for _, phase := range []string{"accepted", "terminal"} {
		raw, digest, err := f.learning.journal.Artifact(id, phase)
		if err != nil {
			t.Fatal(err)
		}
		current := request
		origin := *request.Origin
		current.Origin = &origin
		if f.before != nil {
			f.before(phase, &current)
		}
		receipt, err := collector.Accept(ctx, current, sandboxdiagnostic.ExecutionArtifact{ExecutionID: id, Phase: phase, Digest: digest, Body: raw})
		if err != nil {
			f.collectErr = err
			return sandboxdiagnostic.Report{}, err
		}
		if receipt.Digest != digest {
			t.Fatal("collector ACK did not bind the actual artifact digest")
		}
		f.accepted++
		if err := f.learning.journal.Acknowledge(id, phase, receipt.Digest); err != nil {
			t.Fatal(err)
		}
	}
	return sandboxdiagnostic.Report{DelegationID: request.DelegationID, ContextID: request.ContextID, Target: request.Target, Status: "completed", Text: "native collected report"}, nil
}

type diagnosticCollectionTaskSnapshots struct{}

func (diagnosticCollectionTaskSnapshots) Snapshot(_ context.Context, ws, id string) (taskcontract.Snapshot, error) {
	if ws != "ws" || id != "task-a" && id != "task-b" {
		return taskcontract.Snapshot{}, taskcontract.ErrTaskNotFound
	}
	return taskcontract.Snapshot{TaskID: id, WorkspaceID: ws, CreatedByUserID: "owner"}, nil
}

type diagnosticCollectionEmployeeStore struct{ employee.Store }
type diagnosticCollectionEmployeeTransaction struct{ employee.Transaction }

func (diagnosticCollectionEmployeeStore) Transaction(_ context.Context, owner string, run func(employee.Transaction) error) error {
	if owner != "owner" {
		return employee.ErrForbidden
	}
	return run(diagnosticCollectionEmployeeTransaction{})
}

func (diagnosticCollectionEmployeeTransaction) FindRoot() (employee.Instance, error) {
	return employee.Instance{EmployeeID: "root", OwnerUserID: "owner", Kind: employee.Root, Lifecycle: employee.Active}, nil
}

func TestDiagnosticCollectingProductionHostedLateFeedbackDispatchesActualAdoption(t *testing.T) {
	t.Parallel()
	f := newDiagnosticCollectingFlow(t)
	f.request.Target.ID = "task-b"
	if report, err := f.service.DiagnoseSandbox(t.Context(), f.learning.p, f.request); err != nil || report.Status != "completed" {
		t.Fatalf("independent Task execution failed: %+v err=%v", report, err)
	}
	runtime := &diagnosticLearningRuntime{executions: f.learning.diagnostics, principals: f.principals, sources: f.learning.sources, learning: f.learning.learning}
	if err := runtime.reconcileConversation(t.Context(), f.learning.p, "ws", "conversation"); err != nil {
		t.Fatal(err)
	}
	query := employee.ExperienceQuery{EmployeeID: "root", EntryID: f.entry.ID}
	page, err := f.learning.learning.Experience(t.Context(), f.learning.p, query)
	if err != nil || len(page.Items) != 1 || page.Items[0].State != "candidate" {
		t.Fatalf("completed execution promoted without human confirmation: %+v err=%v", page, err)
	}
	learner := conversationLearning{employees: employee.New(employee.Config{Store: diagnosticCollectionEmployeeStore{}}), employeeLearning: f.learning.learning, diagnostics: runtime, principals: f.principals, chat: f.learning.chat}
	f.learning.feedback(f.execution, true, 1)
	ref := workspaceagent.HostedLearningReference{UserID: "owner", WorkspaceID: "ws", ConversationID: "conversation", TurnID: "feedback-1"}
	if err := learner.captureHostedReference(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
	page, err = f.learning.learning.Experience(t.Context(), f.learning.p, query)
	if err != nil || len(page.Items) != 1 || page.Items[0].State != "active" || page.Items[0].Revision <= f.entry.Revision {
		t.Fatalf("hosted late confirmation did not dispatch diagnostic adoption: %+v err=%v", page, err)
	}
	f.learning.feedback(f.execution, false, 2)
	ref.TurnID = "feedback-2"
	if err := learner.captureHostedReference(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
	page, err = f.learning.learning.Experience(t.Context(), f.learning.p, query)
	if err != nil || len(page.Items) != 1 || page.Items[0].State != "candidate" || page.Items[0].Generalized {
		t.Fatalf("hosted later denial did not invalidate adoption: %+v err=%v", page, err)
	}
}

func TestDiagnosticCollectingProductionFlowFreezesCollectsRechecksAndShowsTrustedEvidence(t *testing.T) {
	t.Parallel()
	f := newDiagnosticCollectingFlow(t)
	report, err := f.service.DiagnoseSandbox(t.Context(), f.learning.p, f.request)
	if err != nil || report.Status != "completed" || f.accepted != 2 || f.transport.calls != 1 {
		t.Fatalf("collected report=%+v accepted=%d err=%v", report, f.accepted, err)
	}
	found := false
	for _, evidence := range report.Evidence {
		if evidence.Source == "diagnostic-execution:"+f.execution {
			found = strings.Contains(evidence.Text, "诊断验证通过 "+f.execution) && strings.Contains(evidence.Text, "执行完成本身不证明诊断正确")
		}
	}
	if !found {
		t.Fatalf("report omitted trusted durable execution confirmation: %+v", report.Evidence)
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{f.learning.code, "private-model-key", "org/diagnostic-executions/", "untrusted caller code"} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("collected report leaked private execution data: %s", raw)
		}
	}
	for _, phase := range []string{"accepted", "terminal"} {
		receipt, body, err := f.learning.diagnostics.Read(t.Context(), diagnosticexecution.ScopeOf(f.transport.request), f.execution, phase)
		if err != nil || !receipt.Ready || len(body) == 0 {
			t.Fatalf("actual %s artifact not durably readable: %+v err=%v", phase, receipt, err)
		}
	}
}

func TestDiagnosticCollectingProductionFlowRejectsScopeAndRevocationBeforePersistence(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"collector owner", "collector origin", "principal revoked", "origin revoked", "target revoked", "old method source revoked", "terminal target revoked"} {
		t.Run(scenario, func(t *testing.T) {
			f := newDiagnosticCollectingFlow(t)
			f.before = func(phase string, request *sandboxdiagnostic.Request) {
				if scenario == "terminal target revoked" && phase != "terminal" {
					return
				}
				switch scenario {
				case "collector owner":
					request.UserID = "foreign-owner"
				case "collector origin":
					request.Origin.TurnID = "foreign-turn"
				case "principal revoked":
					f.principals.p.Status = "disabled"
				case "origin revoked":
					f.learning.chat.detail.Conversation.UserID = "foreign-owner"
				case "target revoked", "terminal target revoked":
					f.targetAllowed = false
				case "old method source revoked":
					f.learning.diagnostics.Authorize = func(ctx context.Context, scope diagnosticexecution.Scope) error {
						if scope.DelegationID == f.original {
							return diagnosticexecution.ErrDenied
						}
						return f.service.AuthorizeScope(ctx, scope)
					}
				}
			}
			report, err := f.service.DiagnoseSandbox(t.Context(), f.learning.p, f.request)
			if f.collectErr == nil || err == nil && report.Status == "completed" {
				t.Fatalf("revoked collection succeeded: %+v collectErr=%v err=%v", report, f.collectErr, err)
			}
			receipts, listErr := f.learning.diagnostics.Repository.List(t.Context(), diagnosticexecution.ScopeOf(f.transport.request), f.execution, 10)
			if listErr != nil {
				t.Fatal(listErr)
			}
			expected := 0
			if scenario == "terminal target revoked" {
				expected = 1
			}
			if len(receipts) != expected || f.accepted != expected {
				t.Fatalf("rejected artifact persisted: %+v accepted=%d", receipts, f.accepted)
			}
			for _, receipt := range receipts {
				if receipt.Phase != "accepted" || receipt.Outcome != "unknown" {
					t.Fatalf("revocation fabricated terminal success: %+v", receipt)
				}
			}
		})
	}
}

func TestDiagnosticCollectingProductionScopeAuthorizationRejectsForeignOrigin(t *testing.T) {
	t.Parallel()
	f := newDiagnosticCollectingFlow(t)
	scope := diagnosticexecution.ScopeOf(f.request)
	if err := f.service.AuthorizeScope(t.Context(), scope); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"no origin", "unknown turn", "foreign project", "foreign audience", "group audience", "foreign owner", "missing conversation"} {
		t.Run(scenario, func(t *testing.T) {
			current := scope
			switch scenario {
			case "no origin":
				current.Origin.ConversationID = ""
			case "unknown turn":
				current.Origin.TurnID = "unknown-turn"
			case "foreign project":
				current.Origin.ProjectID = "foreign-project"
			case "foreign audience":
				current.Origin.AudienceID = "foreign-owner"
			case "group audience":
				current.Origin.AudienceKind = "group"
			case "foreign owner":
				current.UserID = "foreign-owner"
			case "missing conversation":
				current.Origin.ConversationID = "missing-conversation"
			}
			if err := f.service.AuthorizeScope(t.Context(), current); err == nil {
				t.Fatal("foreign persistent scope authorized")
			}
		})
	}
	f.service.Principals = nil
	if err := f.service.AuthorizeScope(t.Context(), scope); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("missing principal authority accepted: %v", err)
	}
}
