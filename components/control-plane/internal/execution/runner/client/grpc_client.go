package runnerclient

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	runnersemantic "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

const runtimeArchiveChunkSize = 64 << 10

const runnerRouteMetadataKey = runnersemantic.RouteMetadataKey

// V1Client is the native HTTP/2 adapter for the Control Plane-owned Runner
// port. It contains no local demo runtime compatibility behaviour.
type V1Client struct {
	connection *grpc.ClientConn
	client     runnerv1.RunnerServiceClient
}

var _ runnerport.Client = (*V1Client)(nil)

type V1Option func(*v1ClientConfig)

type v1ClientConfig struct {
	dialOptions []grpc.DialOption
	routeID     string
}

// WithV1DialOptions appends low-level transport options. Production callers do
// not need it; tests use it to inject bufconn.
func WithV1DialOptions(options ...grpc.DialOption) V1Option {
	return func(config *v1ClientConfig) { config.dialOptions = append(config.dialOptions, options...) }
}

// WithV1RouteID routes every RPC through a Sandbox Provider relay without
// changing the canonical gRPC method path.
func WithV1RouteID(routeID string) V1Option {
	return func(config *v1ClientConfig) { config.routeID = routeID }
}

// NewV1 connects to a direct Runner endpoint. Plain HTTP uses h2c; HTTPS uses
// HTTP/2 with certificate verification.
func NewV1(endpoint, token string, options ...V1Option) (*V1Client, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil || strings.TrimSpace(endpoint) != endpoint || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawPath != "" || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return nil, errors.New("Runner V1 endpoint must be a safe direct HTTP(S) URL without a base path")
	}
	if strings.TrimSpace(token) != token || token == "" {
		return nil, errors.New("runner token is required")
	}
	config := v1ClientConfig{}
	for _, option := range options {
		if option != nil {
			option(&config)
		}
	}
	if config.routeID != "" && (strings.TrimSpace(config.routeID) != config.routeID || len(config.routeID) > 256 || strings.ContainsAny(config.routeID, "\r\n")) {
		return nil, errors.New("Runner V1 relay route ID is invalid")
	}
	var transportCredentials credentials.TransportCredentials
	if parsed.Scheme == "https" {
		transportCredentials = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12, ServerName: parsed.Hostname()})
	} else {
		transportCredentials = insecure.NewCredentials()
	}
	dialOptions := []grpc.DialOption{
		grpc.WithTransportCredentials(transportCredentials),
		grpc.WithPerRPCCredentials(bearerCredential{token: token, routeID: config.routeID}),
		grpc.WithChainUnaryInterceptor(traceUnaryClientInterceptor),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(32 << 20)),
		grpc.WithChainStreamInterceptor(traceStreamClientInterceptor),
	}
	dialOptions = append(dialOptions, config.dialOptions...)
	connection, err := grpc.NewClient("passthrough:///"+parsed.Host, dialOptions...)
	if err != nil {
		return nil, fmt.Errorf("connect Runner V1: %w", err)
	}
	return &V1Client{connection: connection, client: runnerv1.NewRunnerServiceClient(connection)}, nil
}

func (c *V1Client) Close() error {
	if c == nil || c.connection == nil {
		return nil
	}
	return c.connection.Close()
}

func (c *V1Client) Health(ctx context.Context) error {
	response, err := c.client.Health(ctx, &runnerv1.HealthRequest{})
	if err != nil {
		return mapV1Error(ctx.Err(), "health", err)
	}
	if !response.GetServing() {
		return fmt.Errorf("runner is not serving: %s", response.GetReasonCode())
	}
	return nil
}

func (c *V1Client) StartExecution(ctx context.Context, request runnerport.StartExecutionRequest) (runnerport.StartExecutionResult, error) {
	contract, err := protoStartRequest(request)
	if err != nil {
		return runnerport.StartExecutionResult{}, err
	}
	response, err := c.client.StartExecution(ctx, contract)
	if err != nil {
		return runnerport.StartExecutionResult{}, mapV1Error(ctx.Err(), "start execution", err)
	}
	if response.GetTaskId() == "" || response.GetExecutionGeneration() == 0 {
		return runnerport.StartExecutionResult{}, fmt.Errorf("%w: incomplete start response", runnerport.ErrProtocolViolation)
	}
	return runnerport.StartExecutionResult{TaskID: response.GetTaskId(), ExecutionGeneration: response.GetExecutionGeneration()}, nil
}

func (c *V1Client) GetExecution(ctx context.Context, scope runnerport.ExecutionScope) (runnerport.Execution, error) {
	response, err := c.client.GetExecution(ctx, &runnerv1.GetExecutionRequest{WorkspaceId: scope.WorkspaceID, TaskId: scope.TaskID})
	if err != nil {
		return runnerport.Execution{}, mapV1Error(ctx.Err(), "get execution", err)
	}
	result, err := execution(response.GetExecution())
	if err != nil {
		return result, err
	}
	for _, raw := range response.GetObservationFactsJson() {
		var fact observation.Fact
		if json.Unmarshal(raw, &fact) != nil || fact.Validate() != nil || fact.ExecutionID != scope.TaskID || fact.WorkspaceID != scope.WorkspaceID {
			return runnerport.Execution{}, fmt.Errorf("%w: invalid observation fact", runnerport.ErrProtocolViolation)
		}
		result.ObservationFacts = append(result.ObservationFacts, fact)
	}
	return result, nil
}

func (c *V1Client) WatchExecution(ctx context.Context, request runnerport.WatchExecutionRequest) (runnerport.Subscription, error) {
	stream, err := c.client.WatchExecution(ctx, &runnerv1.WatchExecutionRequest{WorkspaceId: request.WorkspaceID, TaskId: request.TaskID, AfterSequence: request.AfterSequence})
	if err != nil {
		return runnerport.Subscription{}, mapV1Error(ctx.Err(), "watch execution", err)
	}
	first, err := stream.Recv()
	if err != nil {
		return runnerport.Subscription{}, mapV1Error(ctx.Err(), "watch execution", err)
	}
	ack := first.GetAck()
	if ack == nil || strings.TrimSpace(ack.GetSubscriptionId()) == "" {
		return runnerport.Subscription{}, fmt.Errorf("%w: watch did not begin with an acknowledgement", runnerport.ErrProtocolViolation)
	}
	events := make(chan runnerport.Event, 256)
	go func() {
		defer close(events)
		for {
			response, receiveErr := stream.Recv()
			if receiveErr != nil || response.GetAck() != nil || response.GetEvent() == nil {
				return
			}
			converted, convertErr := event(response.GetEvent())
			if convertErr != nil {
				return
			}
			select {
			case events <- converted:
			case <-ctx.Done():
				return
			}
		}
	}()
	return runnerport.Subscription{ID: ack.GetSubscriptionId(), CurrentSequence: ack.GetCurrentSequence(), Events: events}, nil
}

func (c *V1Client) ApplyCommand(ctx context.Context, request runnerport.ApplyCommandRequest) (runnerport.Execution, error) {
	command, err := protoCommand(request.Command)
	if err != nil {
		return runnerport.Execution{}, err
	}
	response, err := c.client.ApplyCommand(ctx, &runnerv1.ApplyCommandRequest{WorkspaceId: request.WorkspaceID, TaskId: request.TaskID, RequestedByUserId: request.RequestedByUserID, IdempotencyKey: request.IdempotencyKey, Command: command})
	if err != nil {
		operation := "apply command"
		if _, ok := request.Command.(runnerport.RespondQuestionCommand); ok {
			operation = "respond question"
		}
		return runnerport.Execution{}, mapV1Error(ctx.Err(), operation, err)
	}
	return execution(response.GetExecution())
}

func (c *V1Client) ReadEventContent(ctx context.Context, request runnerport.ReadEventContentRequest) (runnerport.EventContentChunk, error) {
	response, err := c.client.ReadEventContent(ctx, &runnerv1.ReadEventContentRequest{WorkspaceId: request.WorkspaceID, TaskId: request.TaskID, ContentRef: request.ContentRef, Offset: request.Offset, Limit: request.Limit})
	if err != nil {
		return runnerport.EventContentChunk{}, mapV1Error(ctx.Err(), "read event content", err)
	}
	size := int64(0)
	if response.GetEof() {
		size = response.GetNextOffset()
	}
	return runnerport.EventContentChunk{ContentRef: request.ContentRef, Offset: request.Offset, Content: append([]byte(nil), response.GetContent()...), NextOffset: response.GetNextOffset(), Size: size, EOF: response.GetEof()}, nil
}

func (c *V1Client) ListStageFiles(ctx context.Context, request runnerport.ListStageFilesRequest) (runnerport.StageFileList, error) {
	scope, err := protoStageFileScope(request.Scope)
	if err != nil {
		return runnerport.StageFileList{}, err
	}
	response, err := c.client.ListStageFiles(ctx, &runnerv1.ListStageFilesRequest{WorkspaceId: request.WorkspaceID, TaskId: request.TaskID, WorkNodeId: request.WorkNodeID, Scope: scope})
	if err != nil {
		return runnerport.StageFileList{}, mapV1Error(ctx.Err(), "list worknode files", err)
	}
	result := runnerport.StageFileList{WorkNodeID: request.WorkNodeID, Scope: request.Scope, Revision: response.GetRevision(), Files: make([]runnerport.StageFile, 0, len(response.GetFiles()))}
	for _, file := range response.GetFiles() {
		if file != nil {
			result.Files = append(result.Files, runnerport.StageFile{Path: file.GetPath(), SizeBytes: file.GetSizeBytes(), Directory: file.GetDirectory(), Digest: file.GetDigest(), DigestAlgorithm: file.GetDigestAlgorithm(), MediaType: file.GetMediaType(), Text: file.GetText()})
		}
	}
	return result, nil
}

func (c *V1Client) ReadStageFile(ctx context.Context, request runnerport.ReadStageFileRequest) (runnerport.StageFileChunk, error) {
	scope, err := protoStageFileScope(request.Scope)
	if err != nil {
		return runnerport.StageFileChunk{}, err
	}
	response, err := c.client.ReadStageFile(ctx, &runnerv1.ReadStageFileRequest{WorkspaceId: request.WorkspaceID, TaskId: request.TaskID, WorkNodeId: request.WorkNodeID, Scope: scope, Path: request.Path, Offset: request.Offset, Limit: request.Limit})
	if err != nil {
		return runnerport.StageFileChunk{}, mapV1Error(ctx.Err(), "read worknode file", err)
	}
	file := response.GetFile()
	chunk := runnerport.StageFileChunk{WorkNodeID: request.WorkNodeID, Scope: request.Scope, Path: request.Path, Revision: response.GetRevision(), Offset: request.Offset, Content: append([]byte(nil), response.GetContent()...), NextOffset: response.GetNextOffset(), EOF: response.GetEof()}
	if file != nil {
		chunk.Path = file.GetPath()
		chunk.SizeBytes = file.GetSizeBytes()
		chunk.Digest = file.GetDigest()
		chunk.DigestAlgorithm = file.GetDigestAlgorithm()
		chunk.MediaType = file.GetMediaType()
		chunk.Text = file.GetText()
	}
	return chunk, nil
}

func (c *V1Client) ReadTaskDiff(ctx context.Context, request runnerport.ReadTaskDiffRequest) (runnerport.TaskDiffChunk, error) {
	if request.WorkNodeID == "" || request.Offset < 0 || request.Limit < 1 {
		return runnerport.TaskDiffChunk{}, fmt.Errorf("%w: invalid task diff request", runnerport.ErrInvalidRequest)
	}
	response, err := c.client.ReadTaskDiff(ctx, &runnerv1.ReadTaskDiffRequest{WorkspaceId: request.WorkspaceID, TaskId: request.TaskID, WorkNodeId: request.WorkNodeID, Offset: request.Offset, Limit: request.Limit})
	if err != nil {
		return runnerport.TaskDiffChunk{}, mapV1Error(ctx.Err(), "read task diff", err)
	}
	if response.GetBaseRevision() == "" || response.GetRevision() == "" || response.GetNextOffset() < request.Offset {
		return runnerport.TaskDiffChunk{}, fmt.Errorf("%w: invalid task diff response", runnerport.ErrProtocolViolation)
	}
	return runnerport.TaskDiffChunk{WorkNodeID: request.WorkNodeID, BaseRevision: response.GetBaseRevision(), Revision: response.GetRevision(), Offset: request.Offset, Content: append([]byte(nil), response.GetContent()...), NextOffset: response.GetNextOffset(), EOF: response.GetEof()}, nil
}

func (c *V1Client) PublishMergeRequest(ctx context.Context, request runnerport.PublishMergeRequestRequest) (runnerport.MergeRequest, error) {
	if request.WorkspaceID == "" || request.TaskID == "" || strings.TrimSpace(request.Publish.GitToken) == "" {
		return runnerport.MergeRequest{}, fmt.Errorf("%w: task scope and publish credential are required", runnerport.ErrInvalidRequest)
	}
	response, err := c.client.PublishMergeRequest(ctx, &runnerv1.PublishMergeRequestRequest{
		WorkspaceId: request.WorkspaceID,
		TaskId:      request.TaskID,
		Publish:     protoPublish(request.Publish),
	})
	if err != nil {
		return runnerport.MergeRequest{}, mapV1Error(ctx.Err(), "publish merge request", err)
	}
	result := response.GetMergeRequest()
	if result == nil || result.GetProvider() == "" || result.GetBranch() == "" || result.GetUrl() == "" || result.GetNumber() < 1 {
		return runnerport.MergeRequest{}, fmt.Errorf("%w: invalid merge request response", runnerport.ErrProtocolViolation)
	}
	return runnerport.MergeRequest{Provider: result.GetProvider(), Branch: result.GetBranch(), URL: result.GetUrl(), Number: int(result.GetNumber())}, nil
}

func (c *V1Client) ExportRuntime(ctx context.Context, request runnerport.ExportRuntimeRequest) (runnerport.ExportedRuntime, error) {
	if request.SnapshotID == "" {
		return runnerport.ExportedRuntime{}, fmt.Errorf("%w: snapshot ID is required", runnerport.ErrInvalidRequest)
	}
	streamCtx, cancel := context.WithCancel(ctx)
	stream, err := c.client.ExportRuntime(streamCtx, &runnerv1.ExportRuntimeRequest{WorkspaceId: request.WorkspaceID, TaskId: request.TaskID, SnapshotId: request.SnapshotID})
	if err != nil {
		cancel()
		return runnerport.ExportedRuntime{}, mapV1Error(ctx.Err(), "export runtime", err)
	}
	first, err := stream.Recv()
	if err != nil {
		cancel()
		return runnerport.ExportedRuntime{}, mapV1Error(ctx.Err(), "export runtime", err)
	}
	manifest, err := runtimeManifest(first.GetManifest())
	if err != nil || first.GetSequence() != 0 || first.GetTaskId() != request.TaskID || first.GetSnapshotId() != request.SnapshotID || manifest.WorkspaceID != request.WorkspaceID {
		cancel()
		if err == nil {
			err = fmt.Errorf("%w: invalid first export frame", runnerport.ErrProtocolViolation)
		}
		return runnerport.ExportedRuntime{}, err
	}
	reader, writer := io.Pipe()
	go c.copyRuntimeExport(streamCtx, cancel, stream, first, writer)
	return runnerport.ExportedRuntime{SnapshotID: request.SnapshotID, Manifest: manifest, Body: &cancelReadCloser{PipeReader: reader, cancel: cancel}}, nil
}

func (c *V1Client) copyRuntimeExport(ctx context.Context, cancel context.CancelFunc, stream runnerv1.RunnerService_ExportRuntimeClient, first *runnerv1.ExportRuntimeResponse, writer *io.PipeWriter) {
	defer cancel()
	hash := sha256.New()
	expected := uint64(0)
	frame := first
	for {
		if frame.GetTaskId() != first.GetTaskId() || frame.GetSnapshotId() != first.GetSnapshotId() || frame.GetSequence() != expected {
			writer.CloseWithError(fmt.Errorf("%w: export identity or sequence changed", runnerport.ErrProtocolViolation))
			return
		}
		if frame.GetFinalChunk() {
			if len(frame.GetData()) != 0 || frame.GetDigest() != digestHex(hash.Sum(nil)) {
				writer.CloseWithError(fmt.Errorf("%w: invalid export final digest", runnerport.ErrProtocolViolation))
				return
			}
			if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
				if err == nil {
					err = fmt.Errorf("%w: frame followed final export frame", runnerport.ErrProtocolViolation)
				}
				writer.CloseWithError(mapV1Error(ctx.Err(), "export runtime", err))
				return
			}
			writer.Close()
			return
		}
		if len(frame.GetData()) == 0 || frame.GetDigest() != chunkDigest(frame.GetData()) {
			writer.CloseWithError(fmt.Errorf("%w: invalid export chunk digest", runnerport.ErrProtocolViolation))
			return
		}
		hash.Write(frame.GetData())
		if _, err := writer.Write(frame.GetData()); err != nil {
			writer.CloseWithError(err)
			return
		}
		expected++
		var err error
		frame, err = stream.Recv()
		if err != nil {
			writer.CloseWithError(mapV1Error(ctx.Err(), "export runtime", err))
			return
		}
		if expected > 0 && frame.GetManifest() != nil {
			writer.CloseWithError(fmt.Errorf("%w: export manifest repeated", runnerport.ErrProtocolViolation))
			return
		}
	}
}

func (c *V1Client) ImportRuntime(ctx context.Context, request runnerport.ImportRuntimeRequest) (runnerport.RuntimeArchiveManifest, error) {
	if request.Body == nil || request.SnapshotID == "" || request.TargetRuntimeGeneration == 0 || !validRuntimeManifest(request.SourceManifest) {
		return runnerport.RuntimeArchiveManifest{}, runnerport.ErrRuntimeArchiveInvalid
	}
	stream, err := c.client.ImportRuntime(ctx)
	if err != nil {
		return runnerport.RuntimeArchiveManifest{}, mapV1Error(ctx.Err(), "import runtime", err)
	}
	hash := sha256.New()
	sequence := uint64(0)
	buffer := make([]byte, runtimeArchiveChunkSize)
	for {
		n, readErr := io.ReadFull(request.Body, buffer)
		if n > 0 {
			data := append([]byte(nil), buffer[:n]...)
			frame := &runnerv1.ImportRuntimeRequest{Sequence: sequence, Data: data, Digest: chunkDigest(data)}
			if sequence == 0 {
				setImportIdentity(frame, request)
			}
			if err := stream.Send(frame); err != nil {
				return runnerport.RuntimeArchiveManifest{}, mapV1Error(ctx.Err(), "import runtime", err)
			}
			hash.Write(data)
			sequence++
		}
		if errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
			break
		}
		if readErr != nil {
			return runnerport.RuntimeArchiveManifest{}, fmt.Errorf("read runtime archive: %w", readErr)
		}
	}
	final := &runnerv1.ImportRuntimeRequest{Sequence: sequence, Digest: digestHex(hash.Sum(nil)), FinalChunk: true}
	if sequence == 0 {
		setImportIdentity(final, request)
	}
	if err := stream.Send(final); err != nil {
		return runnerport.RuntimeArchiveManifest{}, mapV1Error(ctx.Err(), "import runtime", err)
	}
	response, err := stream.CloseAndRecv()
	if err != nil {
		return runnerport.RuntimeArchiveManifest{}, mapV1Error(ctx.Err(), "import runtime", err)
	}
	manifest, err := runtimeManifest(response.GetManifest())
	if err != nil {
		return runnerport.RuntimeArchiveManifest{}, err
	}
	if response.GetTaskId() != request.SourceManifest.TaskID || response.GetSnapshotId() != request.SnapshotID || response.GetDigest() != final.GetDigest() || !sameRuntimeManifest(manifest, request.SourceManifest) {
		return runnerport.RuntimeArchiveManifest{}, fmt.Errorf("%w: import response identity mismatch", runnerport.ErrProtocolViolation)
	}
	return manifest, nil
}

func setImportIdentity(frame *runnerv1.ImportRuntimeRequest, request runnerport.ImportRuntimeRequest) {
	frame.TaskId = request.SourceManifest.TaskID
	frame.SnapshotId = request.SnapshotID
	frame.SourceManifest = protoRuntimeManifest(request.SourceManifest)
	frame.TargetRuntimeGeneration = request.TargetRuntimeGeneration
}

func (c *V1Client) VerifyRuntimeRestore(ctx context.Context, request runnerport.VerifyRuntimeRestoreRequest) (runnerport.Execution, error) {
	response, err := c.client.VerifyRuntimeRestore(ctx, &runnerv1.VerifyRuntimeRestoreRequest{WorkspaceId: request.WorkspaceID, TaskId: request.TaskID, SnapshotId: request.SnapshotID, RuntimeGeneration: request.RuntimeGeneration, ExecutionGeneration: request.ExecutionGeneration})
	if err != nil {
		return runnerport.Execution{}, mapV1Error(ctx.Err(), "verify runtime restore", err)
	}
	return execution(response.GetExecution())
}

type bearerCredential struct {
	token   string
	routeID string
}

func (credential bearerCredential) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	result := map[string]string{"authorization": "Bearer " + credential.token}
	if credential.routeID != "" {
		result[runnerRouteMetadataKey] = credential.routeID
	}
	return result, nil
}

func (bearerCredential) RequireTransportSecurity() bool { return false }

func traceUnaryClientInterceptor(ctx context.Context, method string, request, reply any, connection *grpc.ClientConn, invoke grpc.UnaryInvoker, options ...grpc.CallOption) error {
	return invoke(withTraceMetadata(ctx), method, request, reply, connection, options...)
}

func traceStreamClientInterceptor(ctx context.Context, description *grpc.StreamDesc, connection *grpc.ClientConn, method string, streamer grpc.Streamer, options ...grpc.CallOption) (grpc.ClientStream, error) {
	return streamer(withTraceMetadata(ctx), description, connection, method, options...)
}

func withTraceMetadata(ctx context.Context) context.Context {
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	for key, value := range carrier {
		ctx = metadata.AppendToOutgoingContext(ctx, key, value)
	}
	return ctx
}

type cancelReadCloser struct {
	*io.PipeReader
	cancel context.CancelFunc
}

func (reader *cancelReadCloser) Close() error {
	reader.cancel()
	return reader.PipeReader.Close()
}

func chunkDigest(data []byte) string {
	value := sha256.Sum256(data)
	return digestHex(value[:])
}

func digestHex(value []byte) string { return "sha256:" + hex.EncodeToString(value) }
