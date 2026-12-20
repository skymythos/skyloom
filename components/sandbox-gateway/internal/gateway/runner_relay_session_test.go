package gateway

import (
	"context"
	"testing"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type sessionRelayRunner struct {
	runnerv1.UnimplementedRunnerServiceServer
	request              proto.Message
	response             proto.Message
	authorization, route string
	err                  error
}

func (s *sessionRelayRunner) capture(ctx context.Context, q proto.Message) {
	s.request = proto.Clone(q)
	s.authorization = metadata.ValueFromIncomingContext(ctx, "authorization")[0]
	s.route = metadata.ValueFromIncomingContext(ctx, RunnerRouteMetadataKey)[0]
}
func (s *sessionRelayRunner) TaskWorkspace(ctx context.Context, q *runnerv1.TaskWorkspaceRequest) (*runnerv1.TaskWorkspaceResponse, error) {
	s.capture(ctx, q)
	response := &runnerv1.TaskWorkspaceResponse{DataJson: []byte(`{"resolved":true}`)}
	s.response = response
	return response, s.err
}
func (s *sessionRelayRunner) ReadSessionComposer(ctx context.Context, q *runnerv1.ReadSessionComposerRequest) (*runnerv1.ReadSessionComposerResponse, error) {
	s.capture(ctx, q)
	response := &runnerv1.ReadSessionComposerResponse{DataJson: []byte(`{"runtime":"pi"}`)}
	s.response = response
	return response, s.err
}
func (s *sessionRelayRunner) GetCommandResult(ctx context.Context, q *runnerv1.GetCommandResultRequest) (*runnerv1.GetCommandResultResponse, error) {
	s.capture(ctx, q)
	response := &runnerv1.GetCommandResultResponse{Status: runnerv1.CommandResultStatus_COMMAND_RESULT_STATUS_COMPLETED}
	s.response = response
	return response, s.err
}

func TestRunnerRelayTaskSessionMethodsPreserveScopeAndAuthorization(t *testing.T) {
	workspace := &runnerv1.TaskWorkspaceRequest{Target: &runnerv1.TaskWorkspaceScope{WorkspaceId: "ws", TaskId: "task", WorkNodeId: "read", Attempt: 2, ExecutionGeneration: 3, RuntimeGeneration: 4, SessionId: "session"}, Area: "code", Operation: "resolve", PayloadJson: []byte(`{}`), RequestedByUserId: "owner"}
	composer := &runnerv1.ReadSessionComposerRequest{WorkspaceId: "ws", TaskId: "task", WorkNodeId: "read", ExpectedSessionId: "session", RequestedByUserId: "owner", Kind: "configuration"}
	command := &runnerv1.GetCommandResultRequest{WorkspaceId: "ws", TaskId: "task", IdempotencyKey: "resume-command", RequestedByUserId: "owner"}
	for _, tc := range []struct {
		name    string
		request proto.Message
		call    func(*RunnerRelay, context.Context) (proto.Message, error)
	}{
		{"workspace", workspace, func(r *RunnerRelay, c context.Context) (proto.Message, error) { return r.TaskWorkspace(c, workspace) }},
		{"composer", composer, func(r *RunnerRelay, c context.Context) (proto.Message, error) {
			return r.ReadSessionComposer(c, composer)
		}},
		{"receipt", command, func(r *RunnerRelay, c context.Context) (proto.Message, error) { return r.GetCommandResult(c, command) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []string{"forward", "rejected credential", "upstream failure"} {
				t.Run(mode, func(t *testing.T) {
					upstream := &sessionRelayRunner{}
					relay := newRunnerRelayFixture(t, upstream)
					bearer := "runner-secret"
					if mode == "rejected credential" {
						bearer = "wrong"
					}
					if mode == "upstream failure" {
						upstream.err = status.Error(codes.FailedPrecondition, "workspace:stale_scope")
					}
					response, err := tc.call(relay, diffRelayContext(t, bearer))
					if mode == "rejected credential" {
						if status.Code(err) != codes.PermissionDenied || upstream.request != nil {
							t.Fatalf("credential accepted: %v", err)
						}
						return
					}
					if !proto.Equal(upstream.request, tc.request) || upstream.authorization != "Bearer runner-secret" || upstream.route != "provider-route-7" {
						t.Fatal("request scope, actor or route changed")
					}
					if mode == "upstream failure" {
						if status.Code(err) != codes.FailedPrecondition || status.Convert(err).Message() != "workspace:stale_scope" {
							t.Fatal(err)
						}
						return
					}
					if err != nil || !proto.Equal(response, upstream.response) {
						t.Fatalf("relay failed: %v", err)
					}
				})
			}
		})
	}
}
