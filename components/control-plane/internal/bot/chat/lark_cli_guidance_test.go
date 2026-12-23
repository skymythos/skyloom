package workspaceagent_test

import (
	"context"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
)

type testCLILeaseResolver struct {
	opens, closes int
	authorize     func(context.Context) error
	report        func(context.Context, clibroker.AuthorizationRequired) error
}

func (r *testCLILeaseResolver) OpenLarkCLI(ctx context.Context, _ iam.Principal, _ workspaceagent.Turn, authorize func(context.Context) error) ([]agentbotv1.LarkCLIConnection, func(), error) {
	if err := authorize(ctx); err != nil {
		return nil, nil, err
	}
	r.opens++
	r.authorize = authorize
	r.report = workspaceagent.LarkAuthorizationReporter(ctx)
	return []agentbotv1.LarkCLIConnection{{ID: "connection", Provider: "lark", Token: "lease-token-73616", URL: "http://127.0.0.1/lease"}}, func() { r.closes++ }, nil
}

type emptyCLILeaseResolver struct{ closes int }

func (r *emptyCLILeaseResolver) OpenLarkCLI(_ context.Context, _ iam.Principal, _ workspaceagent.Turn, _ func(context.Context) error) ([]agentbotv1.LarkCLIConnection, func(), error) {
	return nil, func() { r.closes++ }, nil
}

func TestNativeSessionWithoutLarkConnectionOffersAuthorization(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	cli := &emptyCLILeaseResolver{}
	runnerCalls := 0
	runtime := &nativeSessionFixture{run: func(_ context.Context, _ iam.Principal, request agentbotv1.RunRequest, emit func(agentbotv1.Event) error) error {
		runnerCalls++
		if len(request.LarkCLI) != 0 || !strings.Contains(request.Context, "[前往授权](/w/workspace-a/connectors?type=enterprise)") {
			t.Errorf("missing authorization guidance or fabricated CLI binding: %q", request.Context)
		}
		return emit(agentbotv1.Event{Sequence: 1, Kind: "completed", Text: "请前往授权后继续"})
	}}
	worker := nativeCLIWorker(t, repository, runtime, cli)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{RuntimeID: "codex", WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "帮我写个文档到飞书", IdempotencyKey: "native-cli-guidance", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	processed, err := worker.ProcessOne(t.Context())
	if err != nil || !processed || runnerCalls != 1 || cli.closes != 1 {
		t.Fatalf("missing-connection turn: processed=%t calls=%d closes=%d err=%v", processed, runnerCalls, cli.closes, err)
	}
	detail, err := repository.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil || len(detail.Turns) != 1 || detail.Turns[0].Status != workspaceagent.TurnSucceeded {
		t.Fatalf("missing connection prevented the authorization reply: detail=%+v err=%v", detail, err)
	}
}
