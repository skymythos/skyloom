package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

type telemetryCapture struct {
	snapshots []observability.SnapshotView
	events    []observability.EventView
	contents  []observability.EventView
}

func (c *telemetryCapture) RecordContent(_ context.Context, _ observability.SnapshotView, event observability.EventView) {
	c.contents = append(c.contents, event)
}

func (c *telemetryCapture) Record(_ context.Context, snapshot observability.SnapshotView, event observability.EventView) {
	c.snapshots = append(c.snapshots, snapshot)
	c.events = append(c.events, event)
}

type statisticsCapture struct{ facts []observation.Fact }

func (c *statisticsCapture) Write(_ context.Context, ws, exec string, facts []observation.Fact) error {
	for _, f := range facts {
		if err := f.Validate(); err != nil {
			return err
		}
		if f.WorkspaceID != ws || f.ExecutionID != exec {
			return errors.New("foreign fact")
		}
		c.facts = append(c.facts, f)
	}
	return nil
}
func (c *statisticsCapture) Read(context.Context, string, []string) (map[string]observability.FactSummary, error) {
	return nil, nil
}

func TestNativeAgentSessionCreatesDevelopmentMachineRunAndSafeTelemetry(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	runs := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now)
	statistics := &statisticsCapture{}
	runs.Facts = statistics
	capture := &telemetryCapture{}
	native := &nativeSessionFixture{run: func(ctx context.Context, _ iam.Principal, request agentbotv1.RunRequest, emit func(agentbotv1.Event) error) error {
		if deadline, ok := ctx.Deadline(); ok || request.TimeoutSeconds != 0 {
			t.Errorf("native session has an execution limit: deadline=%v set=%v seconds=%d", deadline, ok, request.TimeoutSeconds)
		}
		if err := emit(agentbotv1.Event{Sequence: 1, Kind: "tool", ToolID: "tool-1", Title: "curl -H secret-token", Status: "running"}); err != nil {
			return err
		}
		if err := emit(agentbotv1.Event{Sequence: 2, Kind: "tool", ToolID: "tool-1", Title: "curl -H secret-token", Status: "running"}); err != nil {
			return err
		}
		if err := emit(agentbotv1.Event{Sequence: 3, Kind: "tool", ToolID: "tool-1", Title: "curl -H secret-token", Status: "completed"}); err != nil {
			return err
		}
		if err := emit(agentbotv1.Event{Sequence: 4, Kind: "tool", ToolID: "tool-1", Title: "curl -H secret-token", Status: "completed"}); err != nil {
			return err
		}
		cost := 0.004
		if err := emit(agentbotv1.Event{Sequence: 5, Kind: "usage", InputTokens: 7, OutputTokens: 3, ReasoningTokens: 1, CacheReadTokens: 2, UsageScope: "model_call", ReasoningIncludedInOutput: true, ReportedCostUSD: &cost}); err != nil {
			return err
		}
		return emit(agentbotv1.Event{Sequence: 6, Kind: "completed", Text: "private response", InputTokens: 7, OutputTokens: 3})
	}}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{RequireAgentSessions: true, AgentSessions: native, Repository: repository, Runtime: &workerRuntime{}, Principals: workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, APIKey: "secret-token"}}, ObservabilityRuns: runs, Telemetry: capture, CaptureObservationContent: true, WorkerID: "native-observability", LeaseTTL: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{RuntimeID: "codex", WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "private prompt", IdempotencyKey: "native-observability", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed {
		t.Fatalf("ProcessOne() = %v, %v", processed, processErr)
	}
	values, err := runs.List(t.Context(), "workspace-a")
	if err != nil || len(values) != 1 {
		t.Fatalf("runs = %#v, %v", values, err)
	}
	run := values[0]
	if run.TaskID != accepted.Turn.ID || run.OwnerUserID != "user-a" || run.WorkloadKind != "development_machine" || run.WorkloadID != accepted.Conversation.ID || run.FlowID != "" || run.Status != "completed" || run.Availability != observabilityrun.AvailabilityDegraded {
		t.Fatalf("development run = %#v", run)
	}
	var usage, tools, turns int
	for _, f := range statistics.facts {
		switch f.Kind {
		case "usage":
			usage++
			if f.InputTokens != 7 || f.OutputTokens != 3 || f.CostMicros != 4000 || !f.CostKnown || f.CacheReadTokens != 2 {
				t.Fatalf("usage fact=%+v", f)
			}
		case "tool":
			tools++
		case "turn":
			turns++
		}
	}
	if usage != 1 || tools != 1 || turns != 1 {
		t.Fatalf("duplicate or missing facts: %+v", statistics.facts)
	}
	encoded, _ := json.Marshal(capture.events)
	if strings.Contains(string(encoded), "private prompt") || strings.Contains(string(encoded), "private response") || strings.Contains(string(encoded), "secret-token") {
		t.Fatalf("telemetry leaked content: %s", encoded)
	}
	toolStarts, toolEnds := 0, 0
	for _, event := range capture.events {
		if event.Type == "session.tool.started" {
			toolStarts++
		}
		if event.Type == "session.tool.completed" {
			toolEnds++
		}
		if event.ToolName != "" && event.ToolName != "native_tool" {
			t.Fatalf("unsafe tool name entered telemetry: %#v", event)
		}
	}
	if toolStarts != 1 || toolEnds != 1 {
		t.Fatalf("tool lifecycle starts=%d ends=%d events=%s", toolStarts, toolEnds, encoded)
	}
	for _, required := range []string{"session.started", "session.turn.started", "session.usage", "session.turn.completed", "session.completed", "task.completed"} {
		if !strings.Contains(string(encoded), required) {
			t.Fatalf("telemetry missed %s: %s", required, encoded)
		}
	}
	usageCount := 0
	for _, event := range capture.events {
		if event.Type == "session.usage" {
			usageCount++
			if event.ReasoningTokens != 1 || event.CacheRead != 2 || !event.Cost.Available || event.Cost.Source != "provider_reported" {
				t.Fatalf("native usage lost detail: %+v", event)
			}
		}
	}
	if usageCount != 1 {
		t.Fatalf("native usage duplicated: %d", usageCount)
	}
	contentJSON, _ := json.Marshal(capture.contents)
	if !strings.Contains(string(contentJSON), "private prompt") || !strings.Contains(string(contentJSON), "private response") || strings.Contains(string(contentJSON), "secret-token") {
		t.Fatalf("native governed content=%s", contentJSON)
	}
}

func TestCanceledNativeAgentSessionClosesRunAndTelemetry(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	runs := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now)
	capture := &telemetryCapture{}
	native := &nativeSessionFixture{run: func(_ context.Context, _ iam.Principal, _ agentbotv1.RunRequest, emit func(agentbotv1.Event) error) error {
		if err := emit(agentbotv1.Event{Sequence: 1, Kind: "tool", ToolID: "tool-open", Title: "secret command", Status: "running"}); err != nil {
			return err
		}
		return context.Canceled
	}}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{RequireAgentSessions: true, AgentSessions: native, Repository: repository, Runtime: &workerRuntime{}, Principals: workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses}}, ObservabilityRuns: runs, Telemetry: capture, WorkerID: "native-canceled-observability", LeaseTTL: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{RuntimeID: "codex", WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "cancel canary", IdempotencyKey: "native-canceled-observability", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed {
		t.Fatalf("ProcessOne() = %v, %v", processed, processErr)
	}
	values, _ := runs.List(t.Context(), "workspace-a")
	if len(values) != 1 || values[0].Status != "canceled" || values[0].EndedAt == nil {
		t.Fatalf("canceled run = %#v", values)
	}
	toolFailed, terminalCanceled := false, false
	for index, event := range capture.events {
		toolFailed = toolFailed || event.Type == "session.tool.failed"
		terminalCanceled = terminalCanceled || (event.Type == "task.failed" && capture.snapshots[index].Status == "canceled")
	}
	if !toolFailed || !terminalCanceled {
		t.Fatalf("canceled telemetry = snapshots:%#v events:%#v", capture.snapshots, capture.events)
	}
}

func TestAgentSessionFailureMessagePreservesStartupStage(t *testing.T) {
	for code, stage := range map[string]string{
		"session_start_prepare_failed":      "运行时准备",
		"session_start_command_failed":      "命令启动",
		"session_start_initialize_failed":   "协议初始化",
		"session_start_authenticate_failed": "模型认证",
		"session_start_new_failed":          "新建会话",
		"session_reload_load_failed":        "恢复会话",
	} {
		if message := workspaceagent.AgentSessionFailureMessage(code, nil, ""); !strings.Contains(message, stage) {
			t.Fatalf("code=%s message=%q", code, message)
		}
	}
}

type nativePrincipalFunc func(context.Context, string) (iam.Principal, error)

func (f nativePrincipalFunc) ResolveActivePrincipal(ctx context.Context, id string) (iam.Principal, error) {
	return f(ctx, id)
}

func TestNativeTurnRenewsLeaseAndStopsOnCancelOrRevocation(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancel", true: "revoke"}[revoke], func(t *testing.T) {
			repository := chattest.NewMemoryRepository()
			service, _ := workspaceagent.New(repository)
			var revoked atomic.Bool
			principals := nativePrincipalFunc(func(context.Context, string) (iam.Principal, error) {
				if revoked.Load() {
					return iam.Principal{}, workspaceagent.ErrForbidden
				}
				return iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, nil
			})
			started, stopped := make(chan struct{}), make(chan struct{})
			native := &nativeSessionFixture{run: func(ctx context.Context, _ iam.Principal, _ agentbotv1.RunRequest, _ func(agentbotv1.Event) error) error {
				close(started)
				<-ctx.Done()
				close(stopped)
				return ctx.Err()
			}}
			worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{RequireAgentSessions: true, AgentSessions: native, Repository: repository, Runtime: &workerRuntime{}, Principals: principals, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses}}, WorkerID: "native-cancel", LeaseTTL: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{RuntimeID: "codex", WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "edit", IdempotencyKey: "cancel", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			done := make(chan struct{})
			go func() { defer close(done); _, _ = worker.ProcessOne(ctx) }()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("native runtime never started")
			}
			// 超过初始 lease 时长，无事件的长工具调用仍应得到续租。
			time.Sleep(1200 * time.Millisecond)
			select {
			case <-stopped:
				t.Fatal("active native turn lost its lease")
			default:
			}
			if revoke {
				revoked.Store(true)
			} else {
				detail, err := service.GetConversation(ctx, "user-a", "workspace-a", accepted.Conversation.ID)
				if err != nil {
					t.Fatal(err)
				}
				_, _, err = service.CancelTurn(ctx, "user-a", "workspace-a", accepted.Conversation.ID, accepted.Turn.ID, detail.Turns[0].Revision)
				if err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-stopped:
			case <-ctx.Done():
				t.Fatal("cancel/revocation did not reach native runtime")
			}
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("worker did not stop")
			}
		})
	}
}

type nativeSessionFixture struct {
	fakeConversationWorkspace
	run             func(context.Context, iam.Principal, agentbotv1.RunRequest, func(agentbotv1.Event) error) error
	permissionCalls int
}

type nativeCLIResolver struct {
	openErr       error
	opens, closes atomic.Int32
}

func (r *nativeCLIResolver) OpenLarkCLI(ctx context.Context, p iam.Principal, turn workspaceagent.Turn, authorize func(context.Context) error) ([]agentbotv1.LarkCLIConnection, func(), error) {
	r.opens.Add(1)
	if p.SubjectID != turn.UserID || authorize(ctx) != nil {
		return nil, nil, workspaceagent.ErrForbidden
	}
	if r.openErr != nil {
		return nil, nil, r.openErr
	}
	return []agentbotv1.LarkCLIConnection{{ID: "lark-connection", Provider: "lark", ExternalTenantID: "tenant-a", URL: "http://127.0.0.1/lease", Token: "lease-secret"}}, func() { r.closes.Add(1) }, nil
}

func TestNativeSessionInjectsAndClosesLarkCLILease(t *testing.T) {
	for _, test := range []struct {
		name, runtimeError string
		openError          bool
	}{
		{name: "success"},
		{name: "runtime failure", runtimeError: "runner failed"},
		{name: "lease preparation failure", openError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := chattest.NewMemoryRepository()
			service, _ := workspaceagent.New(repository)
			cli := &nativeCLIResolver{}
			if test.openError {
				cli.openErr = errors.New("CLI execution unavailable")
			}
			runnerCalls := 0
			runtime := &nativeSessionFixture{run: func(_ context.Context, _ iam.Principal, request agentbotv1.RunRequest, emit func(agentbotv1.Event) error) error {
				runnerCalls++
				if len(request.LarkCLI) != 1 || request.LarkCLI[0].ID != "lark-connection" || request.LarkCLI[0].Token != "lease-secret" || !strings.Contains(request.Context, "lark-connection") || strings.Contains(request.Context, "lease-secret") || strings.Contains(request.Context, "/lease") {
					t.Errorf("Runner did not receive safe CLI binding: %+v", request.LarkCLI)
				}
				if cli.closes.Load() != 0 {
					t.Error("CLI lease closed before Runner finished")
				}
				if test.runtimeError != "" {
					return errors.New(test.runtimeError)
				}
				return emit(agentbotv1.Event{Sequence: 1, Kind: "completed", Text: "done"})
			}}
			worker := nativeCLIWorker(t, repository, runtime, cli)
			accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{RuntimeID: "codex", WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "read a Lark message", IdempotencyKey: "native-cli-" + test.name, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
			if err != nil {
				t.Fatal(err)
			}
			processed, _ := worker.ProcessOne(t.Context())
			if !processed || cli.opens.Load() != 1 {
				t.Fatalf("native CLI preparation: processed=%t opens=%d", processed, cli.opens.Load())
			}
			wantCalls, wantCloses, wantStatus := 1, int32(1), workspaceagent.TurnSucceeded
			if test.openError {
				wantCalls, wantCloses = 0, 0
			}
			if test.openError || test.runtimeError != "" {
				wantStatus = workspaceagent.TurnFailed
			}
			detail, err := repository.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
			if err != nil || runnerCalls != wantCalls || cli.closes.Load() != wantCloses || len(detail.Turns) != 1 || detail.Turns[0].Status != wantStatus {
				t.Fatalf("native CLI cleanup: err=%v calls=%d closes=%d turns=%+v", err, runnerCalls, cli.closes.Load(), detail.Turns)
			}
		})
	}
}

func nativeCLIWorker(t *testing.T, repository workspaceagent.Repository, runtime workspaceagent.AgentSessionRuntime, cli workspaceagent.LarkCLIResolver) *workspaceagent.Worker {
	t.Helper()
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{RequireAgentSessions: true, AgentSessions: runtime, LarkCLI: cli, Repository: repository, Runtime: &workerRuntime{}, Principals: workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, APIKey: "model-secret"}}, WorkerID: "native-cli-test", LeaseTTL: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return worker
}

func (s *nativeSessionFixture) RunAgentSession(ctx context.Context, p iam.Principal, r agentbotv1.RunRequest, e func(agentbotv1.Event) error) error {
	return s.run(ctx, p, r, e)
}
func (s *nativeSessionFixture) RespondAgentSessionPermission(context.Context, iam.Principal, agentbotv1.PermissionResponse) error {
	s.permissionCalls++
	return nil
}

func TestWorkerRoutesAgentToDevelopmentEnvironmentAndKeepsAssistantRuntime(t *testing.T) {
	for _, kind := range []workspaceagent.ConversationType{workspaceagent.ConversationTypeAgentSession, workspaceagent.ConversationTypeAssistantChat} {
		t.Run(string(kind), func(t *testing.T) {
			repository := chattest.NewMemoryRepository()
			service, _ := workspaceagent.New(repository)
			assistant := &workerRuntime{}
			nativeCalled := false
			native := &nativeSessionFixture{run: func(ctx context.Context, p iam.Principal, r agentbotv1.RunRequest, emit func(agentbotv1.Event) error) error {
				nativeCalled = true
				if p.SubjectID != "user-a" || r.RuntimeID != "codex" || r.WorkspaceID != "workspace-a" || r.ConversationID == "" || r.TurnID == "" || r.Model.APIKey != "fixture-secret" || r.Model.ContextWindowTokens != 128000 || r.ActionMode != "automatic" || r.WorkMode != "plan" {
					t.Fatal("lost frozen owner/session/model/policy binding")
				}
				if err := emit(agentbotv1.Event{Sequence: 1, Kind: "configuration", Configuration: &agentbotv1.SessionConfiguration{WorkModes: []agentbotv1.WorkModeOption{{ID: "default", Name: "Default"}, {ID: "plan", Name: "Plan"}}, CurrentWorkMode: "plan"}}); err != nil {
					return err
				}
				if err := emit(agentbotv1.Event{Sequence: 2, Kind: "message", Text: "native fixture-secret"}); err != nil {
					return err
				}
				return emit(agentbotv1.Event{Sequence: 3, Kind: "completed", Text: "native fixture-secret", InputTokens: 7, OutputTokens: 3})
			}}
			worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{RequireAgentSessions: true, AgentSessions: native, Repository: repository, Runtime: assistant, Principals: workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, Model: testModelLock.ModelID, APIKey: "fixture-secret", Capabilities: modelv1.Capabilities{ContextWindowTokens: 128000}}}, WorkerID: "native-route", LeaseTTL: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			runtimeID := ""
			workMode := workspaceagent.WorkModeDefault
			if kind == workspaceagent.ConversationTypeAgentSession {
				runtimeID = "codex"
				workMode = workspaceagent.WorkModePlan
			}
			accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{RuntimeID: runtimeID, WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: kind, Text: "change the file", IdempotencyKey: "route", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, WorkMode: workMode})
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := worker.ProcessOne(t.Context()); err != nil || !ok {
				t.Fatalf("process=%v %v", ok, err)
			}
			detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
			if err != nil || detail.Turns[0].Status != workspaceagent.TurnSucceeded {
				t.Fatalf("detail=%+v err=%v", detail.Turns, err)
			}
			if nativeCalled != (kind == workspaceagent.ConversationTypeAgentSession) || (assistant.request.UserMessage != "") != (kind == workspaceagent.ConversationTypeAssistantChat) {
				t.Fatal("Agent and Assistant execution routes mixed")
			}
			data, _ := json.Marshal(detail)
			if strings.Contains(string(data), "fixture-secret") {
				t.Fatal("native model credential entered durable events or messages")
			}
			if kind != workspaceagent.ConversationTypeAgentSession {
				return
			}
			found := false
			for _, stored := range detail.Events {
				var event agentbotv1.Event
				if stored.Type == workspaceagent.EventAgentACP && json.Unmarshal(stored.Data, &event) == nil && event.Kind == "configuration" && event.Configuration != nil && event.Configuration.CurrentWorkMode == "plan" {
					found = true
				}
			}
			if !found {
				t.Fatal("native configuration snapshot was not persisted for Console replay")
			}
		})
	}
}

func TestNativeAgentSessionInjectsCurrentTurnCollaborationPrompt(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	collaborationPrompt := "COLLABORATION_PROMPT_FOR_CURRENT_TURN"
	tool, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{
		Kind: agentruntime.RuntimeToolQuery, Name: "role_agent_members", Version: "v1", Description: "List confirmed members.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024,
	}}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	bridge := &localCapabilityBridge{}
	var captured agentbotv1.RunRequest
	native := &nativeSessionFixture{run: func(_ context.Context, _ iam.Principal, request agentbotv1.RunRequest, emit func(agentbotv1.Event) error) error {
		captured = request
		return emit(agentbotv1.Event{Sequence: 1, Kind: "completed", Text: "done"})
	}}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{
		RequireAgentSessions: true, AgentSessions: native, RequireSessionCapabilities: true, SessionCapabilities: bridge,
		CollaborationTools: capabilityToolResolver{tools: tool, prompt: collaborationPrompt},
		Repository:         repository, Runtime: &workerRuntime{}, Principals: workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}},
		PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses}}, WorkerID: "native-collaboration", LeaseTTL: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{RuntimeID: "codex", WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "coordinate", IdempotencyKey: "native-collaboration", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed {
		t.Fatalf("ProcessOne() = %v, %v", processed, processErr)
	}
	if captured.TurnID != accepted.Turn.ID || captured.ConversationID != accepted.Conversation.ID || !strings.Contains(captured.Context, collaborationPrompt) {
		t.Fatalf("native request lost current-turn collaboration prompt: %#v", captured)
	}
	if len(captured.MCPServers) != 1 || len(businessTools(t, bridge.tools)) != 1 || localTool(bridge.tools, "role_agent_members__v1").Definition().ProviderName() != "role_agent_members__v1" {
		t.Fatalf("native request lost collaboration MCP tools: request=%#v tools=%#v", captured.MCPServers, bridge.tools)
	}
}

func TestWorkerMissingNativeRuntimeFailsClosed(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	assistant := &workerRuntime{}
	worker, _ := workspaceagent.NewWorker(workspaceagent.WorkerConfig{RequireAgentSessions: true, Repository: repository, Runtime: assistant, Principals: workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses}}, WorkerID: "native-required"})
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "edit", IdempotencyKey: "missing", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = worker.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	detail, _ := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if assistant.request.UserMessage != "" || detail.Turns[0].Status != workspaceagent.TurnFailed || detail.Turns[0].FailureCode != "agent_session_runtime_unavailable" {
		t.Fatalf("did not fail closed: %+v", detail.Turns)
	}
}

func TestNativeBootstrapHistoryRespectsExplicitContextReset(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	var requests []agentbotv1.RunRequest
	native := &nativeSessionFixture{run: func(_ context.Context, _ iam.Principal, request agentbotv1.RunRequest, emit func(agentbotv1.Event) error) error {
		requests = append(requests, request)
		return emit(agentbotv1.Event{Sequence: 1, Kind: "completed", Text: "previous-result"})
	}}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{RequireAgentSessions: true, AgentSessions: native, Repository: repository, Runtime: &workerRuntime{}, Principals: workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses}}, WorkerID: "native-context"})
	if err != nil {
		t.Fatal(err)
	}
	conversationID := ""
	for index, text := range []string{"old-request", "new-request", "after-clear"} {
		if index == 2 {
			detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", conversationID)
			if err != nil {
				t.Fatal(err)
			}
			resetAt := time.Now().UTC()
			for _, message := range detail.Messages {
				if !message.CreatedAt.Before(resetAt) {
					resetAt = message.CreatedAt.Add(time.Nanosecond)
				}
			}
			// 边界明确晚于旧消息，避免快速 fixture 在同一时钟刻度相等。
			if err := repository.CleanContext(t.Context(), "user-a", "workspace-a", conversationID, "clear", resetAt); err != nil {
				t.Fatal(err)
			}
		}
		accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{RuntimeID: "codex", ConversationID: conversationID, WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: text, IdempotencyKey: text, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
		if err != nil {
			t.Fatal(err)
		}
		conversationID = accepted.Conversation.ID
		if _, err := worker.ProcessOne(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(requests) != 3 || requests[0].InitialContext != "" || !strings.Contains(requests[1].InitialContext, "old-request") || !strings.Contains(requests[1].InitialContext, "previous-result") || strings.Contains(requests[1].InitialContext, "new-request") || requests[2].InitialContext != "" || requests[2].ContextBoundary == "" {
		t.Fatal("native bootstrap lost history or crossed clear-context boundary")
	}
}

func TestNativePermissionRequiresOwnerActiveTurnAndPublishedOption(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{})
	runtime := &nativeSessionFixture{}
	_ = app.SetConversationWorkspace(runtime)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "edit", IdempotencyKey: "permission", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "permission", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(agentbotv1.Event{Sequence: 1, Kind: "permission", Permission: &agentbotv1.Permission{ID: "permission-1", Options: []agentbotv1.PermissionOption{{ID: "allow-once", Kind: "allow_once"}}}})
	lease, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventAgentACP, Data: data}})
	if err != nil {
		t.Fatal(err)
	}
	owner := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	input := agentbotv1.PermissionResponse{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID, RequestID: "permission-1", OptionID: "allow-once"}
	if err = app.RespondAgentSessionPermission(t.Context(), iam.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}, input); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("foreign reply=%v", err)
	}
	input.OptionID = "invented"
	if err = app.RespondAgentSessionPermission(t.Context(), owner, input); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("invented option=%v", err)
	}
	input.OptionID = "allow-once"
	if err = app.RespondAgentSessionPermission(t.Context(), owner, input); err != nil {
		t.Fatal(err)
	}
	if runtime.permissionCalls != 1 {
		t.Fatal(runtime.permissionCalls)
	}
	_, _, err = repository.Cancel(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID, accepted.Turn.ID, lease.Turn.Revision, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err = app.RespondAgentSessionPermission(t.Context(), owner, input); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("terminal turn reply=%v", err)
	}
	if runtime.permissionCalls != 1 {
		t.Fatal("terminal turn reached native permission endpoint")
	}
}
