package runnerclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	runnerv1semantic "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func TestV1ClientImplementsAuthenticatedRunnerPort(t *testing.T) {
	server := &recordingRunnerV1{}
	client := newTestV1Client(t, server, "runner-secret")
	if err := client.Health(t.Context()); err != nil {
		t.Fatalf("Health() error = %v", err)
	}
	start, err := client.StartExecution(t.Context(), runnerport.StartExecutionRequest{
		Spec:           testFrozenManifestSpec(t),
		IdempotencyKey: "start-1", Publish: runnerport.PublishConfig{GitToken: "git-secret", ProxyToken: "proxy-secret"},
	})
	if err != nil || start.TaskID != "task-1" || start.ExecutionGeneration != 3 {
		t.Fatalf("StartExecution() = %#v, %v", start, err)
	}
	server.mu.Lock()
	startRequest := server.start
	server.mu.Unlock()
	if startRequest.GetIdempotencyKey() != "start-1" || startRequest.GetBootstrap().GetPublish().GetGitToken() != "git-secret" || !strings.HasPrefix(startRequest.GetSpec().GetSpecDigest(), "sha256:") {
		t.Fatalf("start request = %#v", startRequest)
	}
	if startRequest.GetSpec().GetManifestSchema() != executionmanifest.APIVersion || len(startRequest.GetSpec().GetManifestYaml()) == 0 || startRequest.GetSpec().GetManifestSha256() == "" {
		t.Fatalf("Manifest envelope is incomplete: %#v", startRequest.GetSpec())
	}

	execution, err := client.GetExecution(t.Context(), runnerport.ExecutionScope{WorkspaceID: "workspace-1", TaskID: "task-1"})
	if err != nil || execution.Status != runnerport.ExecutionRunning || execution.RuntimeGeneration != 2 || execution.ExecutionGeneration != 3 || len(execution.WorkNodes) != 1 || execution.WorkNodes[0].Status != runnerport.StageRunning || execution.MergeRequest == nil || execution.MergeRequest.Number != 42 || execution.MergeRequest.URL != "https://github.example/acme/repo/pull/42" {
		t.Fatalf("GetExecution() = %#v, %v", execution, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	subscription, err := client.WatchExecution(ctx, runnerport.WatchExecutionRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace-1", TaskID: "task-1"}, AfterSequence: 7})
	if err != nil || subscription.ID != "subscription-1" || subscription.CurrentSequence != 8 {
		t.Fatalf("WatchExecution() = %#v, %v", subscription, err)
	}
	select {
	case event := <-subscription.Events:
		if event.Sequence != 8 || event.Type != runnerport.EventStageStarted || event.Execution == nil || event.Execution.ExecutionGeneration != 3 {
			t.Fatalf("event = %#v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for Runner V1 event")
	}
	cancel()

	content, err := client.ReadEventContent(t.Context(), runnerport.ReadEventContentRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace-1", TaskID: "task-1"}, ContentRef: "content-1", Offset: 4, Limit: 64})
	if err != nil || content.ContentRef != "content-1" || string(content.Content) != "payload" || content.NextOffset != 11 || !content.EOF {
		t.Fatalf("ReadEventContent() = %#v, %v", content, err)
	}
	files, err := client.ListStageFiles(t.Context(), runnerport.ListStageFilesRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace-1", TaskID: "task-1"}, WorkNodeID: "code", Scope: runnerport.StageFileWorkspace})
	if err != nil || len(files.Files) != 1 || files.Files[0].Path != "cmd/main.go" || files.Files[0].MediaType != "text/x-go" || !files.Files[0].Text || files.Revision != "revision-1" {
		t.Fatalf("ListStageFiles() = %#v, %v", files, err)
	}
	chunk, err := client.ReadStageFile(t.Context(), runnerport.ReadStageFileRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace-1", TaskID: "task-1"}, WorkNodeID: "code", Scope: runnerport.StageFileWorkspace, Path: "cmd/main.go", Offset: 2, Limit: 64})
	if err != nil || string(chunk.Content) != "ok" || chunk.NextOffset != 4 || !chunk.EOF || chunk.MediaType != "text/x-go" || !chunk.Text || chunk.Revision != "revision-1" {
		t.Fatalf("ReadStageFile() = %#v, %v", chunk, err)
	}

	commands := []runnerport.Command{
		runnerport.SendMessageCommand{WorkNodeID: "code", Message: "next"},
		runnerport.InterveneCommand{WorkNodeID: "code", Message: "stop"},
		runnerport.StopSessionCommand{WorkNodeID: "code"},
		runnerport.RestartStageCommand{WorkNodeID: "code", Git: runnerport.GitSelection{ConnectorID: "git-1"}, Publish: runnerport.PublishConfig{GitToken: "restart-secret"}},
		runnerport.ResumeStageCommand{WorkNodeID: "code", ExpectedExecutionGeneration: 7, ExpectedAttempt: 3, ExpectedSessionID: "session-exact", ExpectedRuntimeGeneration: 5, Directive: &runnerport.ResumeDirective{ID: "directive-1", TargetWorkNodeID: "code", Text: "fix", CreatedBy: "user-1", CreatedAt: time.Unix(1_800_000_000, 0)}, Git: runnerport.GitSelection{ConnectorID: "git-1"}, Publish: runnerport.PublishConfig{GitToken: "resume-secret"}, ConfirmSideEffects: true},
		runnerport.ApprovalDecisionCommand{ApprovalID: "approval-1", ExpectedExecutionGeneration: 3, Decision: runnerport.ApprovalRequestChanges, Reason: "补充方案"},
		runnerport.PauseCommand{}, runnerport.CancelCommand{Reason: "operator request"},
	}
	for index, command := range commands {
		if _, err := client.ApplyCommand(t.Context(), runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace-1", TaskID: "task-1"}, RequestedByUserID: "user-1", IdempotencyKey: "command-" + string(rune('0'+index)), Command: command}); err != nil {
			t.Fatalf("ApplyCommand(%T) error = %v", command, err)
		}
	}
	server.mu.Lock()
	applied := append([]*runnerv1.ApplyCommandRequest(nil), server.commands...)
	server.mu.Unlock()
	resume := applied[4].GetCommand().GetResumeStage()
	if len(applied) != 8 || applied[0].GetCommand().GetSendMessage().GetMessage() != "next" || applied[1].GetCommand().GetIntervene().GetMessage() != "stop" || applied[2].GetCommand().GetStopSession().GetWorkNodeId() != "code" || applied[3].GetCommand().GetRestartStage().GetPublish().GetGitToken() != "restart-secret" || resume.GetDirective().GetCreatedBy() != "user-1" || resume.GetExpectedExecutionGeneration() != 7 || resume.GetExpectedAttempt() != 3 || resume.GetExpectedSessionId() != "session-exact" || resume.GetExpectedRuntimeGeneration() != 5 || applied[5].GetCommand().GetApprovalDecision().GetDecision() != runnerv1.ApprovalDecision_APPROVAL_DECISION_REQUEST_CHANGES || applied[6].GetCommand().GetPause() == nil || applied[7].GetCommand().GetCancel().GetReason() != "operator request" {
		t.Fatalf("commands = %#v", applied)
	}

	mergeRequest, err := client.PublishMergeRequest(t.Context(), runnerport.PublishMergeRequestRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace-1", TaskID: "task-1"},
		Publish:        runnerport.PublishConfig{GitToken: "current-publish-secret", Provider: "github", ProxyToken: "proxy-secret"},
	})
	if err != nil || mergeRequest.Number != 42 {
		t.Fatalf("PublishMergeRequest() = %#v, %v", mergeRequest, err)
	}
	server.mu.Lock()
	publishRequest := server.publish
	server.mu.Unlock()
	if publishRequest == nil || publishRequest.GetPublish().GetGitToken() != "current-publish-secret" || publishRequest.GetPublish().GetProvider() != "github" {
		t.Fatalf("publish request = %#v", publishRequest)
	}

	verified, err := client.VerifyRuntimeRestore(t.Context(), runnerport.VerifyRuntimeRestoreRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace-1", TaskID: "task-1"}, SnapshotID: "snapshot-1", RuntimeGeneration: 2, ExecutionGeneration: 3})
	if err != nil || verified.ExecutionGeneration != 3 {
		t.Fatalf("VerifyRuntimeRestore() = %#v, %v", verified, err)
	}
}

func TestEventMapsVersionedAgentSessionPayload(t *testing.T) {
	got, err := event(&runnerv1.ExecutionEvent{TaskId: "task-1", Sequence: 9, Type: runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_AGENT_SESSION, WorkNodeId: "code", Attempt: 2, Session: &runnerv1.AgentSessionEvent{SchemaVersion: 1, EventType: "session.assistant_message", SessionId: "session-1", Message: "working", DataJson: []byte(`{"kind":"message"}`), Content: &runnerv1.EventContentReference{Id: "content-1", SizeBytes: 42, Sha256: "sha", PreviewBytes: 12}}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != runnerport.EventAgentSession || got.Session == nil || got.Session.EventType != "session.assistant_message" || got.Session.ContentID != "content-1" || got.Session.ContentSize != 42 || string(got.Session.DataJSON) != `{"kind":"message"}` {
		t.Fatalf("mapped session event = %#v", got)
	}
}

func TestProtoStartRequestCanonicalizesManifestEnvelopeDigest(t *testing.T) {
	request := runnerport.StartExecutionRequest{Spec: testFrozenManifestSpec(t)}
	contract, err := protoStartRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	want, err := runnerv1semantic.DigestFrozenExecutionSpec(contract.GetSpec())
	if err != nil {
		t.Fatal(err)
	}
	if got := contract.GetSpec().GetSpecDigest(); got != want {
		t.Fatalf("canonical spec digest = %q, want %q", got, want)
	}
}

func testFrozenManifestSpec(t *testing.T) runnerport.FrozenExecutionSpec {
	t.Helper()
	frozenAt := time.Unix(1_800_000_000, 0).UTC()
	taskWorkspace := "/workspace/tasks/task-1"
	manifest := executionmanifest.Manifest{
		APIVersion: executionmanifest.APIVersion, Kind: executionmanifest.Kind,
		Metadata: executionmanifest.Metadata{ID: "aem-task-1", Revision: 1, TaskID: "task-1", WorkspaceID: "workspace-1", CreatedByUserID: "user-1", GeneratedAt: frozenAt.Format(time.RFC3339)},
		Spec: executionmanifest.Spec{
			Platform: executionmanifest.Platform{Observability: executionmanifest.Observability{Mode: executionmanifest.ObservabilityModeFull}},
			Task: executionmanifest.Task{Title: "deliver", Workspace: taskWorkspace,
				Sandbox:    executionmanifest.Sandbox{Services: executionmanifest.SandboxServices{CodeServer: executionmanifest.DeveloperService{ListenAddress: "127.0.0.1", Port: 13337, Workspace: taskWorkspace}, Terminal: executionmanifest.TerminalService{ListenAddress: "127.0.0.1", Port: 17681, Transport: "websocket", WorkingDirectory: taskWorkspace}}},
				Repository: executionmanifest.Repository{RepositoryID: "repo", Provider: "github", CloneURL: "https://github.com/example/repo.git", BaseBranch: "main", DeliveryBranch: "fusion/task-1", CloneBasePath: taskWorkspace + "/repository", Authentication: executionmanifest.Authentication{Type: "bearer", TokenFromSystemEnv: "FUSION_GIT_TOKEN"}}, Requirement: executionmanifest.Requirement{Title: "deliver"}},
			Flow: executionmanifest.Flow{Source: executionmanifest.FlowSource{Kind: "FlowRelease", Name: "generated", Version: "revision-1"}, Policy: executionmanifest.FlowPolicy{Recovery: executionmanifest.RecoveryPolicy{MaxAttemptsPerStage: 1}}, WorkNodes: []executionmanifest.Stage{{ID: "implement", DisplayName: "Implement", Workspace: taskWorkspace + "/worknodes/implement", WorkspaceLayout: executionmanifest.StageWorkspaceLayoutV1, Outputs: []executionmanifest.StageOutput{{Name: "patch", Type: "document", Required: true}}, Agent: executionmanifest.Agent{Model: executionmanifest.Model{Provider: "openai", Name: "gpt-5", Profile: "default", Gateway: executionmanifest.ModelGateway{ID: "gateway", Revision: 1, CredentialRevision: 2, Address: "https://gateway.example/v1", APIKeyFromSystemEnv: "FUSION_LLM_GATEWAY_API_KEY"}}, Runtime: executionmanifest.AgentRuntime{Name: "opencode", Version: "embedded", Profile: executionmanifest.VersionReference{Name: "default", Version: "1.0.0"}, Adapter: executionmanifest.VersionReference{Name: "opencode-adapter", Version: "1.0.0"}, Resolution: executionmanifest.RuntimeResolution{ResolvedBy: "control-plane", Mapping: "embedded", MappingRevision: "1", ModelKey: "openai/gpt-5"}}}, Prompt: "Implement", AttemptBudget: executionmanifest.AttemptBudget{Timeout: "PT45M"}}}},
		},
	}
	content, digest, err := executionmanifest.Encode(manifest)
	if err != nil {
		t.Fatal(err)
	}
	return runnerport.FrozenExecutionSpec{ManifestSchema: executionmanifest.APIVersion, ManifestYAML: content, ManifestSHA256: digest, FrozenAt: frozenAt}
}

func TestV1ClientSendsRelayRouteMetadata(t *testing.T) {
	server := &recordingRunnerV1{}
	client := newTestV1Client(t, server, "runner-secret", WithV1RouteID("route-1"))
	if err := client.Health(t.Context()); err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.routeID != "route-1" {
		t.Fatalf("route metadata = %q", server.routeID)
	}
}

func TestV1ClientStreamsAndVerifiesRuntimeArchive(t *testing.T) {
	server := &recordingRunnerV1{}
	client := newTestV1Client(t, server, "runner-secret")
	exported, err := client.ExportRuntime(t.Context(), runnerport.ExportRuntimeRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace-1", TaskID: "task-1"}, SnapshotID: "snapshot-1"})
	if err != nil {
		t.Fatal(err)
	}
	data, readErr := io.ReadAll(exported.Body)
	closeErr := exported.Body.Close()
	if readErr != nil || closeErr != nil || string(data) != "archive-payload" || exported.Manifest.ExecutionGeneration != 3 {
		t.Fatalf("export = %q manifest=%#v read=%v close=%v", data, exported.Manifest, readErr, closeErr)
	}
	imported, err := client.ImportRuntime(t.Context(), runnerport.ImportRuntimeRequest{SnapshotID: "snapshot-1", SourceManifest: exported.Manifest, TargetRuntimeGeneration: 4, Body: bytes.NewReader(data)})
	if err != nil || !sameRuntimeManifest(imported, exported.Manifest) {
		t.Fatalf("ImportRuntime() = %#v, %v", imported, err)
	}
	server.mu.Lock()
	frames := append([]*runnerv1.ImportRuntimeRequest(nil), server.importFrames...)
	server.mu.Unlock()
	if len(frames) != 2 || string(frames[0].GetData()) != "archive-payload" || frames[0].GetTargetRuntimeGeneration() != 4 || !frames[1].GetFinalChunk() {
		t.Fatalf("import frames = %#v", frames)
	}
}

func TestV1ClientMapsStableErrorDetails(t *testing.T) {
	tests := []struct {
		reason runnerv1.RunnerErrorReason
		want   error
	}{
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_TASK_NOT_FOUND, runnerport.ErrTaskNotFound},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_STAGE_NOT_RUNNING, runnerport.ErrStageNotRunning},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_SESSION_MODEL_UNAVAILABLE, runnerport.ErrSessionModelUnavailable},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_SESSION_CHANGED, runnerport.ErrSessionChanged},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_SESSION_CONTINUATION_UNAVAILABLE, runnerport.ErrSessionContinuationUnavailable},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_SESSION_CONTINUATION_BUSY, runnerport.ErrSessionContinuationBusy},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_STAGE_NOT_RESTARTABLE, runnerport.ErrStageNotRestartable},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_STAGE_NOT_RESUMABLE, runnerport.ErrStageNotResumable},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_RESUME_BLOCKED, runnerport.ErrResumeBlocked},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_SIDE_EFFECT_CONFIRMATION_REQUIRED, runnerport.ErrSideEffectConfirmationRequired},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_EVENT_CONTENT_NOT_FOUND, runnerport.ErrEventContentNotFound},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_STAGE_FILE_NOT_FOUND, runnerport.ErrStageFileNotFound},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_STAGE_FILES_UNAVAILABLE, runnerport.ErrStageFilesUnavailable},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_RUNTIME_ARCHIVE_INVALID, runnerport.ErrRuntimeArchiveInvalid},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_RUNTIME_ARCHIVE_ASSIGNED, runnerport.ErrRuntimeArchiveAssigned},
		{runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_EXECUTION_MANIFEST_INVALID, runnerport.ErrExecutionManifestInvalid},
	}
	for _, test := range tests {
		t.Run(test.reason.String(), func(t *testing.T) {
			value, err := status.New(codes.Internal, "generic safe error").WithDetails(&runnerv1.RunnerErrorDetail{Reason: test.reason})
			if err != nil {
				t.Fatal(err)
			}
			if got := mapV1Error(nil, "operation", value.Err()); !errors.Is(got, test.want) {
				t.Fatalf("mapV1Error() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestV1WatchEstablishmentAndFramesFailClosed(t *testing.T) {
	notFound, _ := status.New(codes.NotFound, "task not found").WithDetails(&runnerv1.RunnerErrorDetail{Reason: runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_TASK_NOT_FOUND})
	client := newTestV1Client(t, &recordingRunnerV1{watchError: notFound.Err()}, "runner-secret")
	if _, err := client.WatchExecution(t.Context(), runnerport.WatchExecutionRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace-1", TaskID: "missing"}}); !errors.Is(err, runnerport.ErrTaskNotFound) {
		t.Fatalf("WatchExecution() error = %v", err)
	}
	for _, kind := range []string{"repeated-ack", "empty-payload"} {
		t.Run(kind, func(t *testing.T) {
			client := newTestV1Client(t, &invalidWatchRunnerV1{kind: kind}, "runner-secret")
			subscription, err := client.WatchExecution(t.Context(), runnerport.WatchExecutionRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace-1", TaskID: "task-1"}})
			if err != nil {
				t.Fatal(err)
			}
			select {
			case _, ok := <-subscription.Events:
				if ok {
					t.Fatal("invalid watch frame was forwarded")
				}
			case <-time.After(time.Second):
				t.Fatal("invalid frame did not close stream")
			}
		})
	}
}

func TestV1ClientRejectsCorruptExportAndUnsafeEndpoint(t *testing.T) {
	client := newTestV1Client(t, &corruptArchiveRunnerV1{}, "runner-secret")
	exported, err := client.ExportRuntime(t.Context(), runnerport.ExportRuntimeRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace-1", TaskID: "task-1"}, SnapshotID: "snapshot-1"})
	if err != nil {
		t.Fatal(err)
	}
	defer exported.Body.Close()
	if _, err := io.ReadAll(exported.Body); !errors.Is(err, runnerport.ErrProtocolViolation) {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if _, err := NewV1("http://runner/runners/route-1", "runner-secret"); err == nil {
		t.Fatal("NewV1() accepted relay base path")
	}
}

func TestV1ClientInjectsTraceContext(t *testing.T) {
	otel.SetTextMapPropagator(propagation.TraceContext{})
	server := &recordingRunnerV1{}
	client := newTestV1Client(t, server, "runner-secret")
	traceID, _ := trace.TraceIDFromHex("0af7651916cd43dd8448eb211c80319c")
	spanID, _ := trace.SpanIDFromHex("b7ad6b7169203331")
	spanContext := trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled, Remote: true})
	if err := client.Health(trace.ContextWithRemoteSpanContext(t.Context(), spanContext)); err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	got := server.traceparent
	server.mu.Unlock()
	if got != "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01" {
		t.Fatalf("traceparent = %q", got)
	}
}

func newTestV1Client(t *testing.T, implementation runnerv1.RunnerServiceServer, token string, options ...V1Option) *V1Client {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(testRunnerServerOptions(token)...)
	runnerv1.RegisterRunnerServiceServer(server, implementation)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	options = append(options, WithV1DialOptions(grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() })))
	client, err := NewV1("http://runner.test", token, options...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func testRunnerServerOptions(token string) []grpc.ServerOption {
	authorize := func(ctx context.Context) error {
		values := metadata.ValueFromIncomingContext(ctx, "authorization")
		if len(values) != 1 {
			return status.Error(codes.Unauthenticated, "runner bearer token is required")
		}
		method, value, found := strings.Cut(values[0], " ")
		value = strings.TrimSpace(value)
		if !found || method != "Bearer" || len(value) != len(token) || subtle.ConstantTimeCompare([]byte(value), []byte(token)) != 1 {
			return status.Error(codes.Unauthenticated, "runner bearer token is invalid")
		}
		return nil
	}
	return []grpc.ServerOption{
		grpc.UnaryInterceptor(func(ctx context.Context, request any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			if err := authorize(ctx); err != nil {
				return nil, err
			}
			return handler(ctx, request)
		}),
		grpc.StreamInterceptor(func(service any, stream grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			if err := authorize(stream.Context()); err != nil {
				return err
			}
			return handler(service, stream)
		}),
	}
}

type recordingRunnerV1 struct {
	runnerv1.UnimplementedRunnerServiceServer
	mu                    sync.Mutex
	start                 *runnerv1.StartExecutionRequest
	publish               *runnerv1.PublishMergeRequestRequest
	commands              []*runnerv1.ApplyCommandRequest
	importFrames          []*runnerv1.ImportRuntimeRequest
	traceparent           string
	routeID               string
	watchError            error
	taskWorkspaceRequest  *runnerv1.TaskWorkspaceRequest
	taskWorkspaceResponse *runnerv1.TaskWorkspaceResponse
	taskWorkspaceError    error
}

func (server *recordingRunnerV1) Health(ctx context.Context, _ *runnerv1.HealthRequest) (*runnerv1.HealthResponse, error) {
	server.mu.Lock()
	values := metadata.ValueFromIncomingContext(ctx, "traceparent")
	if len(values) > 0 {
		server.traceparent = values[0]
	}
	routes := metadata.ValueFromIncomingContext(ctx, runnerRouteMetadataKey)
	if len(routes) > 0 {
		server.routeID = routes[0]
	}
	server.mu.Unlock()
	return &runnerv1.HealthResponse{Serving: true}, nil
}
func (server *recordingRunnerV1) StartExecution(_ context.Context, request *runnerv1.StartExecutionRequest) (*runnerv1.StartExecutionResponse, error) {
	server.mu.Lock()
	server.start = request
	server.mu.Unlock()
	return &runnerv1.StartExecutionResponse{TaskId: "task-1", ExecutionGeneration: 3}, nil
}
func (*recordingRunnerV1) GetExecution(context.Context, *runnerv1.GetExecutionRequest) (*runnerv1.GetExecutionResponse, error) {
	return &runnerv1.GetExecutionResponse{Execution: executionProjection()}, nil
}
func (server *recordingRunnerV1) TaskWorkspace(_ context.Context, request *runnerv1.TaskWorkspaceRequest) (*runnerv1.TaskWorkspaceResponse, error) {
	server.mu.Lock()
	defer server.mu.Unlock()
	server.taskWorkspaceRequest = request
	if server.taskWorkspaceError != nil {
		return nil, server.taskWorkspaceError
	}
	if server.taskWorkspaceResponse != nil {
		return server.taskWorkspaceResponse, nil
	}
	raw, _ := json.Marshal(taskworkspace.Response{Target: taskworkspace.Scope{WorkspaceID: request.GetTarget().GetWorkspaceId(), TaskID: request.GetTarget().GetTaskId(), WorkNodeID: request.GetTarget().GetWorkNodeId(), Attempt: int(request.GetTarget().GetAttempt()), ExecutionGeneration: int(request.GetTarget().GetExecutionGeneration()), RuntimeGeneration: int(request.GetTarget().GetRuntimeGeneration()), SessionID: request.GetTarget().GetSessionId()}, Area: request.GetArea(), Payload: append(json.RawMessage(nil), request.GetPayloadJson()...)})
	return &runnerv1.TaskWorkspaceResponse{DataJson: raw}, nil
}
func (server *recordingRunnerV1) WatchExecution(request *runnerv1.WatchExecutionRequest, stream runnerv1.RunnerService_WatchExecutionServer) error {
	if server.watchError != nil {
		return server.watchError
	}
	if err := stream.Send(&runnerv1.WatchExecutionResponse{Response: &runnerv1.WatchExecutionResponse_Ack{Ack: &runnerv1.WatchExecutionAck{SubscriptionId: "subscription-1", CurrentSequence: request.GetAfterSequence() + 1}}}); err != nil {
		return err
	}
	return stream.Send(&runnerv1.WatchExecutionResponse{Response: &runnerv1.WatchExecutionResponse_Event{Event: &runnerv1.ExecutionEvent{TaskId: request.GetTaskId(), Sequence: request.GetAfterSequence() + 1, Type: runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_STAGE_STARTED, WorkNodeId: "code", Attempt: 2, Projection: executionProjection()}}})
}
func (*recordingRunnerV1) ReadEventContent(context.Context, *runnerv1.ReadEventContentRequest) (*runnerv1.ReadEventContentResponse, error) {
	return &runnerv1.ReadEventContentResponse{Content: []byte("payload"), NextOffset: 11, Eof: true}, nil
}
func (*recordingRunnerV1) ListStageFiles(context.Context, *runnerv1.ListStageFilesRequest) (*runnerv1.ListStageFilesResponse, error) {
	return &runnerv1.ListStageFilesResponse{Revision: "revision-1", Files: []*runnerv1.StageFile{{Path: "cmd/main.go", SizeBytes: 2, Digest: "sha256:file", DigestAlgorithm: "git-object", MediaType: "text/x-go", Text: true}}}, nil
}
func (*recordingRunnerV1) ReadStageFile(context.Context, *runnerv1.ReadStageFileRequest) (*runnerv1.ReadStageFileResponse, error) {
	return &runnerv1.ReadStageFileResponse{Content: []byte("ok"), NextOffset: 4, Eof: true, Revision: "revision-1", File: &runnerv1.StageFile{Path: "cmd/main.go", SizeBytes: 4, Digest: "sha256:file", DigestAlgorithm: "git-object", MediaType: "text/x-go", Text: true}}, nil
}
func (server *recordingRunnerV1) ApplyCommand(_ context.Context, request *runnerv1.ApplyCommandRequest) (*runnerv1.ApplyCommandResponse, error) {
	server.mu.Lock()
	server.commands = append(server.commands, request)
	server.mu.Unlock()
	return &runnerv1.ApplyCommandResponse{Execution: executionProjection()}, nil
}
func (server *recordingRunnerV1) PublishMergeRequest(_ context.Context, request *runnerv1.PublishMergeRequestRequest) (*runnerv1.PublishMergeRequestResponse, error) {
	server.mu.Lock()
	server.publish = request
	server.mu.Unlock()
	return &runnerv1.PublishMergeRequestResponse{MergeRequest: &runnerv1.MergeRequestProjection{Provider: "github", Branch: "fusion/task-1", Url: "https://github.example/TideMind/payments/pull/42", Number: 42}}, nil
}
func (*recordingRunnerV1) VerifyRuntimeRestore(context.Context, *runnerv1.VerifyRuntimeRestoreRequest) (*runnerv1.VerifyRuntimeRestoreResponse, error) {
	return &runnerv1.VerifyRuntimeRestoreResponse{Execution: executionProjection()}, nil
}
func (*recordingRunnerV1) ExportRuntime(request *runnerv1.ExportRuntimeRequest, stream runnerv1.RunnerService_ExportRuntimeServer) error {
	data := []byte("archive-payload")
	if err := stream.Send(&runnerv1.ExportRuntimeResponse{TaskId: request.GetTaskId(), SnapshotId: request.GetSnapshotId(), Sequence: 0, Data: data, Digest: chunkDigest(data), Manifest: testRuntimeManifest(request.GetTaskId(), request.GetWorkspaceId())}); err != nil {
		return err
	}
	hash := sha256.Sum256(data)
	return stream.Send(&runnerv1.ExportRuntimeResponse{TaskId: request.GetTaskId(), SnapshotId: request.GetSnapshotId(), Sequence: 1, Digest: digestHex(hash[:]), FinalChunk: true})
}
func (server *recordingRunnerV1) ImportRuntime(stream runnerv1.RunnerService_ImportRuntimeServer) error {
	var frames []*runnerv1.ImportRuntimeRequest
	for {
		frame, err := stream.Recv()
		if err != nil {
			return err
		}
		frames = append(frames, frame)
		if frame.GetFinalChunk() {
			server.mu.Lock()
			server.importFrames = frames
			server.mu.Unlock()
			first := frames[0]
			return stream.SendAndClose(&runnerv1.ImportRuntimeResponse{TaskId: first.GetTaskId(), SnapshotId: first.GetSnapshotId(), Digest: frame.GetDigest(), Manifest: first.GetSourceManifest()})
		}
	}
}

type corruptArchiveRunnerV1 struct {
	runnerv1.UnimplementedRunnerServiceServer
}

func (*corruptArchiveRunnerV1) ExportRuntime(request *runnerv1.ExportRuntimeRequest, stream runnerv1.RunnerService_ExportRuntimeServer) error {
	return stream.Send(&runnerv1.ExportRuntimeResponse{TaskId: request.GetTaskId(), SnapshotId: request.GetSnapshotId(), Sequence: 0, Data: []byte("corrupt"), Digest: "sha256:bad", Manifest: testRuntimeManifest(request.GetTaskId(), request.GetWorkspaceId())})
}

type invalidWatchRunnerV1 struct {
	runnerv1.UnimplementedRunnerServiceServer
	kind string
}

func (server *invalidWatchRunnerV1) WatchExecution(_ *runnerv1.WatchExecutionRequest, stream runnerv1.RunnerService_WatchExecutionServer) error {
	ack := &runnerv1.WatchExecutionResponse{Response: &runnerv1.WatchExecutionResponse_Ack{Ack: &runnerv1.WatchExecutionAck{SubscriptionId: "subscription-1"}}}
	if err := stream.Send(ack); err != nil {
		return err
	}
	if server.kind == "repeated-ack" {
		return stream.Send(ack)
	}
	return stream.Send(&runnerv1.WatchExecutionResponse{})
}

func executionProjection() *runnerv1.ExecutionProjection {
	return &runnerv1.ExecutionProjection{TaskId: "task-1", WorkspaceId: "workspace-1", Status: runnerv1.ExecutionStatus_EXECUTION_STATUS_RUNNING, RuntimeGeneration: 2, ExecutionGeneration: 3, Worknodes: []*runnerv1.StageProjection{{WorkNodeId: "code", Status: runnerv1.StageStatus_STAGE_STATUS_RUNNING, Attempt: 2}}, MergeRequest: &runnerv1.MergeRequestProjection{Provider: "github", Branch: "fusion/task-1", Url: "https://github.example/acme/repo/pull/42", Number: 42}}
}
func testRuntimeManifest(taskID, workspaceID string) *runnerv1.RuntimeArchiveManifest {
	return &runnerv1.RuntimeArchiveManifest{Version: 1, TaskId: taskID, WorkspaceId: workspaceID, RuntimeGeneration: 2, ExecutionGeneration: 3, CreatedAtUnixMillis: time.Unix(1_800_000_000, 0).UnixMilli()}
}

func TestModelOverrideUsesDistinctWireCommand(t *testing.T) {
	for _, force := range []bool{false, true} {
		command, err := protoCommand(runnerport.SessionModelMessageCommand{WorkNodeID: "code", Message: "next", ExpectedSessionID: "session-1", ExpectedAttempt: 4, ExpectedExecutionGeneration: 9, ExpectedRuntimeGeneration: 6, ModelSelectionJSON: []byte(`{"modelId":"next-model"}`), Force: force})
		if err != nil {
			t.Fatal(err)
		}
		value := command.GetSessionModelMessage()
		if command.GetSendMessage() != nil || command.GetIntervene() != nil || value == nil || value.GetExpectedSessionId() != "session-1" || value.GetExpectedAttempt() != 4 || value.GetExpectedExecutionGeneration() != 9 || value.GetExpectedRuntimeGeneration() != 6 || value.GetForce() != force || string(value.GetModelSelectionJson()) != `{"modelId":"next-model"}` {
			t.Fatalf("model selection can degrade to a legacy command: %v", command)
		}
	}
}
