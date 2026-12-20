package application

import (
	"context"
	"encoding/json"
	"errors"
	appdiag "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/sandboxdiagnostics"
	"strings"
	"testing"
	"unicode/utf8"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	diagnostics "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

type diagnosticDevelopmentFixture struct {
	environment developmentenvironment.Environment
	calls       int
	changed     bool
	unavailable bool
}

func (f *diagnosticDevelopmentFixture) Get(context.Context, iam.Principal) (developmentenvironment.Environment, error) {
	return f.environment, nil
}
func (f *diagnosticDevelopmentFixture) ConversationWorkspaceEndpointForTarget(context.Context, iam.Principal, string, uint64) (string, uint64, error) {
	f.calls++
	if f.unavailable {
		return "", 0, errors.New("unavailable")
	}
	endpoint := "http://10.0.0.8:8081"
	if f.changed && f.calls > 1 {
		endpoint = "http://10.0.0.9:8081"
	}
	return endpoint, f.environment.Generation, nil
}

type diagnosticResourceFixture struct {
	machine    string
	generation uint64
	foreign    bool
	missing    bool
}

func (f *diagnosticResourceFixture) SavedCloneDiagnosticEvidence(context.Context, iam.Principal, sandboxdiagnostic.Target) ([]sandboxdiagnostic.Evidence, error) {
	return []sandboxdiagnostic.Evidence{{Source: "clone", Text: "saved timeout"}}, nil
}
func (f *diagnosticResourceFixture) GetConversation(context.Context, iam.Principal, string, string) (workspaceagent.ConversationDetail, error) {
	if f.missing {
		return workspaceagent.ConversationDetail{}, workspaceagent.ErrNotFound
	}
	owner := "user-a"
	if f.foreign {
		owner = "other-user"
	}
	return workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "conversation-a", WorkspaceID: "workspace-a", UserID: owner, Type: workspaceagent.ConversationTypeAgentSession, MachineID: f.machine, EnvironmentGeneration: f.generation}}, nil
}
func (f *diagnosticResourceFixture) ProjectOperation(context.Context, iam.Principal, api.Request) (json.RawMessage, error) {
	owner := "user-a"
	if f.foreign {
		owner = "other-user"
	}
	raw, err := json.Marshal(api.Project{ID: "project-a", WorkspaceID: "workspace-a", UserID: owner})
	return raw, err
}

type diagnosticModelFixture struct {
	calls      int
	err        error
	resolveErr error
	invalid    bool
}

func (f *diagnosticModelFixture) Lock(context.Context) (workspaceagent.ModelLock, error) {
	f.calls++
	return workspaceagent.ModelLock{ProviderID: "provider-a"}, f.err
}
func (f *diagnosticModelFixture) Resolve(context.Context, workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	if f.invalid {
		return modelconfig.FrozenModel{}, nil
	}
	return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://model.invalid/v1", APIKey: "private-model-key", Model: "model-a", Capabilities: modelv1.Capabilities{ContextWindowTokens: 64000, MaxOutputTokens: 8000}}, f.resolveErr
}

type diagnosticTransportFixture struct {
	calls    int
	request  sandboxdiagnostic.Request
	endpoint diagnostics.Endpoint
	err      error
	cancel   context.CancelFunc
	after    func()
}

func (f *diagnosticTransportFixture) Diagnose(_ context.Context, endpoint diagnostics.Endpoint, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
	f.calls++
	f.request = request
	f.endpoint = endpoint
	if f.cancel != nil {
		f.cancel()
	}
	if f.after != nil {
		f.after()
	}
	return sandboxdiagnostic.Report{DelegationID: request.DelegationID, ContextID: request.ContextID, Target: request.Target, Status: "completed", Text: "native report"}, f.err
}

func newDiagnosticFlowFixture() (*appdiag.Service, *diagnosticDevelopmentFixture, *diagnosticResourceFixture, *diagnosticTransportFixture, iam.Principal, sandboxdiagnostic.Request) {
	development := &diagnosticDevelopmentFixture{environment: developmentenvironment.Environment{ID: "environment-a", Ready: true, Generation: 4}}
	resources := &diagnosticResourceFixture{}
	transport := &diagnosticTransportFixture{}
	service := &appdiag.Service{Transport: transport, Development: development, Chat: resources, Models: &diagnosticModelFixture{}}
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := sandboxdiagnostic.Request{UserID: "user-a", DelegationID: "diagnostic-a", ContextID: "context-a", Question: "分析克隆超时", Target: sandboxdiagnostic.Target{Kind: "development", ID: "conversation-a", WorkspaceID: "workspace-a"}}
	return service, development, resources, transport, principal, request
}

func TestSandboxDiagnosticFlowFailsClosedWithoutUsableModel(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"missing", "lock failure", "resolve failure", "invalid configuration"} {
		t.Run(scenario, func(t *testing.T) {
			service, _, _, transport, p, request := newDiagnosticFlowFixture()
			model := service.Models.(*diagnosticModelFixture)
			switch scenario {
			case "missing":
				service.Models = nil
			case "lock failure":
				model.err = errors.New("revoked")
			case "resolve failure":
				model.resolveErr = errors.New("revoked")
			case "invalid configuration":
				model.invalid = true
			}
			if _, err := service.DiagnoseSandbox(t.Context(), p, request); err == nil || transport.calls != 0 {
				t.Fatalf("unusable model reached sandbox: %v", err)
			}
		})
	}
}

func TestSandboxDiagnosticFlowFreezesModelAndBindsProjectOrConversation(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"development", "project"} {
		t.Run(kind, func(t *testing.T) {
			service, development, _, transport, p, request := newDiagnosticFlowFixture()
			request.Target.Kind = kind
			if kind == "project" {
				request.Target.ID = "project-a"
			}
			report, err := service.DiagnoseSandbox(t.Context(), p, request)
			if err != nil || report.Status != "completed" || transport.calls != 1 || development.calls != 3 {
				t.Fatalf("report=%+v err=%v calls=%d", report, err, transport.calls)
			}
			if transport.request.Target.Generation != 4 || transport.request.Target.OwnerID != p.SubjectID || transport.endpoint.Identity.ID != "environment-a" {
				t.Fatalf("request=%+v endpoint=%+v", transport.request, transport.endpoint)
			}
			model := transport.request.Model
			if model == nil || model.APIKey != "private-model-key" || model.ModelID != "model-a" || model.ProviderID != "provider-a" || model.ContextWindowTokens != 64000 {
				t.Fatalf("model=%+v", model)
			}
			if len(report.Evidence) != 1 || strings.Contains(report.Text, model.APIKey) {
				t.Fatal("lost persisted evidence or exposed credential")
			}
		})
	}
}

func TestSandboxDiagnosticFlowRejectsChangedEndpointAndUnauthorizedTargets(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"ip changed", "foreign owner", "local machine", "missing", "foreign workspace", "wrong user"} {
		t.Run(scenario, func(t *testing.T) {
			service, development, resources, transport, p, request := newDiagnosticFlowFixture()
			switch scenario {
			case "ip changed":
				development.changed = true
			case "foreign owner":
				resources.foreign = true
			case "local machine":
				resources.machine = "machine-a"
			case "missing":
				resources.missing = true
			case "foreign workspace":
				request.Target.WorkspaceID = "foreign"
			case "wrong user":
				request.UserID = "foreign"
			}
			if _, err := service.DiagnoseSandbox(t.Context(), p, request); err == nil || transport.calls != 0 {
				t.Fatalf("unauthorized/stale call executed: %v calls=%d", err, transport.calls)
			}
		})
	}
}

func TestSandboxDiagnosticFlowUsesSavedEvidenceWithoutModelWhenUnavailable(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"offline", "old runtime", "old conversation", "endpoint unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			service, development, resources, transport, p, request := newDiagnosticFlowFixture()
			service.Models = nil
			switch scenario {
			case "offline":
				development.environment.Ready = false
			case "old runtime":
				request.Target.Generation = 3
			case "old conversation":
				resources.generation = 3
			case "endpoint unavailable":
				development.unavailable = true
			}
			report, err := service.DiagnoseSandbox(t.Context(), p, request)
			if err != nil || transport.calls != 0 || len(report.Evidence) != 1 || !strings.Contains(report.Text, "未进入原 Sandbox") {
				t.Fatalf("report=%+v err=%v", report, err)
			}
		})
	}
}

func TestSandboxDiagnosticFlowPreservesEvidenceOnTLSFailureAndCancellation(t *testing.T) {
	t.Parallel()
	service, _, _, transport, p, request := newDiagnosticFlowFixture()
	transport.err = errors.New("private server credential error")
	report, err := service.DiagnoseSandbox(t.Context(), p, request)
	if err != nil || report.Status != "failed" || len(report.Evidence) != 1 || strings.Contains(report.Text, "credential") {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	transport.cancel = cancel
	if _, err = service.DiagnoseSandbox(ctx, p, request); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation=%v", err)
	}
}

func TestSandboxDiagnosticBoundsLargeEvidenceAndKeepsUTF8(t *testing.T) {
	t.Parallel()
	input := sandboxdiagnostic.Report{Text: strings.Repeat("证据", 20000)}
	for range 30 {
		input.Evidence = append(input.Evidence, sandboxdiagnostic.Evidence{Source: "log", Text: strings.Repeat("内容", 5000)})
	}
	report := appdiag.BoundReport(input)
	if len(report.Text) > 16000 || !utf8.ValidString(report.Text) || len(report.Limitations) == 0 {
		t.Fatal("report not bounded")
	}
	raw, err := json.Marshal(report)
	if err != nil || len(raw) > 120<<10 {
		t.Fatalf("receipt bytes=%d err=%v", len(raw), err)
	}
	if !appdiag.GenerationMatches(2, 2) || appdiag.GenerationMatches(-1, ^uint64(0)) {
		t.Fatal("unsafe execution generation comparison")
	}
}
