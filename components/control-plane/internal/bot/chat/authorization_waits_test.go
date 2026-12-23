package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
)

func TestAuthorizationWaitTypesHoldNoSecret(t *testing.T) {
	t.Parallel()
	forbidden := []string{"token", "secret", "password", "apikey", "credential"}
	allowedExceptions := map[string]bool{
		"credentialrevisionbefore": true,
		"credentialrevisionafter":  true,
		"credentialrevision":       true,
	}
	for _, sample := range []any{workspaceagent.AuthorizationWaitRecord{}, workspaceagent.ConnectorAuthorizationGrant{}, clibroker.AuthorizationRequired{}} {
		typ := reflect.TypeOf(sample)
		for field := range typ.Fields() {
			lower := strings.ToLower(field.Name)
			if allowedExceptions[lower] {
				continue
			}
			for _, bad := range forbidden {
				if strings.Contains(lower, bad) {
					t.Fatalf("type %s exposes secret-like field %s", typ.Name(), field.Name)
				}
			}
		}
	}
	encoded, _ := json.Marshal(workspaceagent.AuthorizationWaitRecord{WaitID: "w1", UserID: "u1", WorkspaceID: "ws1", ConversationID: "c1", TurnID: "t1", ConnectorKind: "lark", ConnectorID: "conn-1", Provider: "feishu", Reason: "missing_scope", CredentialRevisionBefore: 1, CredentialRevisionAfter: 2, State: "authorized", Revision: 2})
	if strings.Contains(strings.ToLower(string(encoded)), "refresh") || strings.Contains(strings.ToLower(string(encoded)), "secret") {
		t.Fatalf("unexpected secret keys in JSON: %s", encoded)
	}
}

func TestShouldSuspendForAuthorizationAndInferKind(t *testing.T) {
	t.Parallel()
	if !workspaceagent.ShouldSuspendForAuthorization("authorization_required") || !workspaceagent.ShouldSuspendForAuthorization("missing_scope") {
		t.Fatal("user-recoverable OAuth reasons must suspend")
	}
	if workspaceagent.ShouldSuspendForAuthorization("application_scope_missing") || workspaceagent.ShouldSuspendForAuthorization("connection_unavailable") {
		t.Fatal("non-user-OAuth reasons must not suspend")
	}
	if got := workspaceagent.InferConnectorKind(clibroker.AuthorizationRequired{Provider: "github"}); got != workspaceagent.ConnectorKindGit {
		t.Fatalf("github kind = %q", got)
	}
	if got := workspaceagent.InferConnectorKind(clibroker.AuthorizationRequired{Provider: "jira"}); got != workspaceagent.ConnectorKindTracker {
		t.Fatalf("jira kind = %q", got)
	}
	if got := workspaceagent.InferConnectorKind(clibroker.AuthorizationRequired{Provider: "mcp"}); got != workspaceagent.ConnectorKindCustomMCP {
		t.Fatalf("mcp kind = %q", got)
	}
	if got := workspaceagent.InferConnectorKind(clibroker.AuthorizationRequired{Provider: "feishu"}); got != workspaceagent.ConnectorKindLark {
		t.Fatalf("feishu kind = %q", got)
	}
}

func TestAuthorizationWaitAutoWakeAndOverlay(t *testing.T) {
	t.Parallel()
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{})

	waits := chattest.NewMemoryAuthorizationWaitStore()
	owner := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	coord := &wakingPermissionCoordinator{}
	(*app.SandboxCoordinatorPtrForTest()) = coord
	if err := app.SetAuthorizationWaitStore(waits, stubPrincipals{p: owner}); err != nil {
		t.Fatal(err)
	}

	cli := &reportingCLIResolver{}
	runtime := &nativeSessionFixture{run: func(ctx context.Context, _ identity.Principal, _ native.RunRequest, emit func(native.Event) error) error {
		if err := cli.report(ctx, missingLarkScope()); err != nil {
			return err
		}
		if err := cli.report(ctx, clibroker.AuthorizationRequired{WorkspaceID: "workspace-a", Provider: "feishu", ConnectionID: "connection", Reason: "application_scope_missing"}); err != nil {
			return err
		}
		return emit(native.Event{Sequence: 1, Kind: "completed", Text: "需要授权后继续。"})
	}}
	worker := nativeCLIWorker(t, repository, runtime, cli)
	worker.ConfigPtrForTest().AuthorizationWaits = waits

	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		RuntimeID: "pi", WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession,
		Text: "创建飞书文档", IdempotencyKey: "auth-wait-1", PersonalMemorySnapshotID: "snapshot",
		PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
	})
	if err != nil {
		t.Fatal(err)
	}
	if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed {
		t.Fatalf("processed=%t err=%v", processed, processErr)
	}

	listed, err := waits.ListByConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil || len(listed) != 1 || listed[0].State != workspaceagent.AuthorizationWaitStatePending || listed[0].ConnectorKind != workspaceagent.ConnectorKindLark {
		t.Fatalf("unexpected waits persisted: %+v err=%v", listed, err)
	}

	// 新连接器 ID（Lark/Feishu 每次授权签发新 connection-... ID）仍可通过 user+workspace+provider 匹配并唤醒冷沙箱。
	err = app.ReconcileConnectorAuthorization(t.Context(), workspaceagent.ConnectorAuthorizationGrant{
		UserID:             "user-a",
		WorkspaceID:        "workspace-a",
		ConnectorKind:      workspaceagent.ConnectorKindLark,
		ConnectorID:        "connection-new-2",
		Provider:           "feishu",
		CredentialRevision: 1,
	})
	if err != nil {
		t.Fatalf("ReconcileConnectorAuthorization failed: %v", err)
	}
	if coord.ensureCalls != 1 {
		t.Fatalf("expected cold sandbox wake once, got %d", coord.ensureCalls)
	}
	detail, err := app.GetConversation(t.Context(), owner, "workspace-a", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Turns) != 2 {
		t.Fatalf("expected continuation turn after OAuth grant, got %d turns", len(detail.Turns))
	}
	foundAuthorizedOverlay := false
	for _, ev := range detail.Events {
		if ev.Type != workspaceagent.EventType(clibroker.AuthorizationRequiredEventType) {
			continue
		}
		var parsed clibroker.AuthorizationRequired
		if json.Unmarshal(ev.Data, &parsed) == nil && parsed.WaitID == listed[0].WaitID && parsed.WaitState == workspaceagent.AuthorizationWaitStateAuthorized {
			foundAuthorizedOverlay = true
		}
	}
	if !foundAuthorizedOverlay {
		t.Fatalf("expected authorized wait overlay event, got events: %+v", detail.Events)
	}

	// 重复回调不得重复创建续跑 Turn。
	if err := app.ReconcileConnectorAuthorization(t.Context(), workspaceagent.ConnectorAuthorizationGrant{
		UserID: "user-a", WorkspaceID: "workspace-a", ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "connection-new-2", Provider: "feishu", CredentialRevision: 1,
	}); err != nil {
		t.Fatal(err)
	}
	detail2, _ := app.GetConversation(t.Context(), owner, "workspace-a", accepted.Conversation.ID)
	if len(detail2.Turns) != 2 {
		t.Fatalf("duplicate OAuth grant created extra turns: %d", len(detail2.Turns))
	}
}

func TestAuthorizationWaitRevokedPrincipalCancelsInsteadOfResuming(t *testing.T) {
	t.Parallel()
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{})

	waits := chattest.NewMemoryAuthorizationWaitStore()
	revoked := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{}}
	if err := app.SetAuthorizationWaitStore(waits, stubPrincipals{p: revoked}); err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		RuntimeID: "pi", WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession,
		Text: "sync jira", IdempotencyKey: "auth-wait-revoked", PersonalMemorySnapshotID: "snapshot",
		PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := waits.RecordPending(t.Context(), workspaceagent.AuthorizationWaitRecord{
		UserID: "user-a", WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID,
		ConversationType: workspaceagent.ConversationTypeAgentSession, TurnID: accepted.Turn.ID, RuntimeID: "pi",
		ConnectorKind: workspaceagent.ConnectorKindTracker, ConnectorID: "jira-acme", Provider: "jira", Reason: "authorization_required",
	}); err != nil {
		t.Fatal(err)
	}
	err = app.ReconcileConnectorAuthorization(t.Context(), workspaceagent.ConnectorAuthorizationGrant{
		UserID: "user-a", WorkspaceID: "workspace-a", ConnectorKind: workspaceagent.ConnectorKindTracker, ConnectorID: "jira-acme", CredentialRevision: 2,
	})
	if !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for revoked principal, got %v", err)
	}
	rows, _ := waits.ListByConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if len(rows) != 1 || rows[0].State != workspaceagent.AuthorizationWaitStateCancelled {
		t.Fatalf("expected revoked wait cancelled, got %+v", rows)
	}
}

func TestPostgresAuthorizationWaitStoreLifecycle(t *testing.T) {
	pg, _, ws, user := newPostgresFixture(t, "auth-wait-store")
	store, err := workspaceagent.NewPostgresAuthorizationWaitStore(pg.PoolForTest())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	rec, err := store.RecordPending(t.Context(), workspaceagent.AuthorizationWaitRecord{
		UserID: user, WorkspaceID: ws, ConversationID: "conv-pg-1", TurnID: "turn-pg-1",
		ConnectorKind: workspaceagent.ConnectorKindGit, ConnectorID: "github-com", Provider: "github",
		Reason: "authorization_required", ExpiresAt: now.Add(time.Hour), CreatedAt: now,
	})
	if err != nil || rec.WaitID == "" || rec.State != workspaceagent.AuthorizationWaitStatePending {
		t.Fatalf("RecordPending = (%+v, %v)", rec, err)
	}
	matched, err := store.MatchAndAuthorize(t.Context(), workspaceagent.ConnectorAuthorizationGrant{
		UserID: user, ConnectorKind: workspaceagent.ConnectorKindGit, ConnectorID: "github-com", CredentialRevision: 1, GrantedAt: now.Add(time.Second),
	})
	if err != nil || len(matched) != 1 || matched[0].State != workspaceagent.AuthorizationWaitStateAuthorized || matched[0].Revision != 2 {
		t.Fatalf("MatchAndAuthorize = (%+v, %v)", matched, err)
	}
	if err := store.SetContinuationTurn(t.Context(), matched[0].WaitID, matched[0].Revision, "cont-turn-1"); err != nil {
		t.Fatalf("SetContinuationTurn: %v", err)
	}
	rows, err := store.ListByConversation(t.Context(), user, ws, "conv-pg-1")
	if err != nil || len(rows) != 1 || rows[0].ContinuationTurnID != "cont-turn-1" {
		t.Fatalf("ListByConversation = (%+v, %v)", rows, err)
	}
}

func TestAuthorizationWaitSupersedesPriorTurnsAndDedupesResume(t *testing.T) {
	t.Parallel()
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{})

	waits := chattest.NewMemoryAuthorizationWaitStore()
	owner := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	if err := app.SetAuthorizationWaitStore(waits, stubPrincipals{p: owner}); err != nil {
		t.Fatal(err)
	}
	first, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		RuntimeID: "pi", WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession,
		Text: "查飞书群", IdempotencyKey: "auth-dedupe-1", PersonalMemorySnapshotID: "snapshot",
		PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := waits.RecordPending(t.Context(), workspaceagent.AuthorizationWaitRecord{
		UserID: "user-a", WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, TurnID: first.Turn.ID,
		ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-1", Provider: "feishu", Reason: "missing_scope",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := waits.RecordPending(t.Context(), workspaceagent.AuthorizationWaitRecord{
		UserID: "user-a", WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, TurnID: "turn-2",
		ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-2", Provider: "feishu", Reason: "missing_scope",
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.ReconcileConnectorAuthorization(t.Context(), workspaceagent.ConnectorAuthorizationGrant{
		UserID: "user-a", WorkspaceID: "workspace-a", ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-3", Provider: "feishu", CredentialRevision: 2,
	}); err != nil {
		t.Fatal(err)
	}
	detail, err := app.GetConversation(t.Context(), owner, "workspace-a", first.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Turns) != 2 {
		t.Fatalf("expected exactly 1 continuation turn (total 2), got %d", len(detail.Turns))
	}
}

func TestAuthorizationWaitCancelledWhenUserSubmitsNewTurn(t *testing.T) {
	t.Parallel()
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{})

	waits := chattest.NewMemoryAuthorizationWaitStore()
	owner := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	if err := app.SetAuthorizationWaitStore(waits, stubPrincipals{p: owner}); err != nil {
		t.Fatal(err)
	}
	first, err := app.SubmitTurn(t.Context(), owner, workspaceagent.SubmitTurnRequest{
		RuntimeID: "pi", WorkspaceID: "workspace-a", ConversationType: workspaceagent.ConversationTypeAgentSession,
		Text: "先查飞书", IdempotencyKey: "auth-cancel-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := waits.RecordPending(t.Context(), workspaceagent.AuthorizationWaitRecord{
		UserID: "user-a", WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, TurnID: first.Turn.ID,
		ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-1", Provider: "feishu", Reason: "missing_scope",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.SubmitTurn(t.Context(), owner, workspaceagent.SubmitTurnRequest{
		RuntimeID: "pi", WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, ConversationType: workspaceagent.ConversationTypeAgentSession,
		Text: "换个问题继续", IdempotencyKey: "auth-cancel-2",
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.ReconcileConnectorAuthorization(t.Context(), workspaceagent.ConnectorAuthorizationGrant{
		UserID: "user-a", WorkspaceID: "workspace-a", ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-2", Provider: "feishu", CredentialRevision: 2,
	}); err != nil {
		t.Fatal(err)
	}
	detail, err := app.GetConversation(t.Context(), owner, "workspace-a", first.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Turns) != 2 {
		t.Fatalf("expected user turn to cancel stale auth wait without auto-resume, got %d turns", len(detail.Turns))
	}
}

func TestAuthorizationWaitSkipsAutoResumeWhenQueuePausedOrActiveContinuationExists(t *testing.T) {
	t.Parallel()
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{})

	waits := chattest.NewMemoryAuthorizationWaitStore()
	owner := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	if err := app.SetAuthorizationWaitStore(waits, stubPrincipals{p: owner}); err != nil {
		t.Fatal(err)
	}
	// 1. 队列已暂停时，OAuth 回调不应静默往暂停队列追加自动续跑 Turn。
	pausedConv, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		RuntimeID: "pi", WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession,
		Text: "查询飞书群", IdempotencyKey: "auth-paused-1", PersonalMemorySnapshotID: "snapshot",
		PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.ControlQueue(t.Context(), owner, workspaceagent.QueueControlRequest{
		WorkspaceID: "workspace-a", ConversationID: pausedConv.Conversation.ID,
		QueueControl: api.QueueControl{Action: "pause", ExpectedQueueRevision: 1},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := waits.RecordPending(t.Context(), workspaceagent.AuthorizationWaitRecord{
		UserID: "user-a", WorkspaceID: "workspace-a", ConversationID: pausedConv.Conversation.ID, TurnID: pausedConv.Turn.ID,
		ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-paused", Provider: "feishu", Reason: "missing_scope",
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.ReconcileConnectorAuthorization(t.Context(), workspaceagent.ConnectorAuthorizationGrant{
		UserID: "user-a", WorkspaceID: "workspace-a", ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-paused", Provider: "feishu", CredentialRevision: 2,
	}); err != nil {
		t.Fatal(err)
	}
	pausedDetail, err := app.GetConversation(t.Context(), owner, "workspace-a", pausedConv.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pausedDetail.Turns) != 1 {
		t.Fatalf("expected paused queue to skip auto-resume continuation, got %d turns", len(pausedDetail.Turns))
	}

	// 2. 已有活跃同类续跑 Turn 时，不重复追加；且续跑 Turn 再次命中相同授权缺口时不再写入新 pending wait。
	activeConv, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		RuntimeID: "pi", WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession,
		Text: "查询飞书群 2", IdempotencyKey: "auth-active-1", PersonalMemorySnapshotID: "snapshot",
		PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := waits.RecordPending(t.Context(), workspaceagent.AuthorizationWaitRecord{
		UserID: "user-a", WorkspaceID: "workspace-a", ConversationID: activeConv.Conversation.ID, TurnID: activeConv.Turn.ID,
		ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-active", Provider: "feishu", Reason: "missing_scope",
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.ReconcileConnectorAuthorization(t.Context(), workspaceagent.ConnectorAuthorizationGrant{
		UserID: "user-a", WorkspaceID: "workspace-a", ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-active", Provider: "feishu", CredentialRevision: 2,
	}); err != nil {
		t.Fatal(err)
	}
	activeDetail, err := app.GetConversation(t.Context(), owner, "workspace-a", activeConv.Conversation.ID)
	if err != nil || len(activeDetail.Turns) != 2 {
		t.Fatalf("expected 1 continuation turn, got %d (%v)", len(activeDetail.Turns), err)
	}
	continuationTurn := activeDetail.Turns[1]
	repeated := workspaceagent.RecordPendingConnectorWaitWithStore(t.Context(), waits, continuationTurn, workspaceagent.ConversationTypeAgentSession, "", "pi", clibroker.AuthorizationRequired{
		WorkspaceID: "workspace-a", ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-active", Provider: "feishu", Reason: "missing_scope",
	})
	if repeated.WaitID != "" {
		t.Fatalf("expected repeated continuation failure to stop registering new pending wait, got waitId=%q", repeated.WaitID)
	}
	// 即使其他路径插入了一条新的 pending wait，只要前一条同类续跑仍在排队/运行中也不应重复触发。
	if _, err := waits.RecordPending(t.Context(), workspaceagent.AuthorizationWaitRecord{
		UserID: "user-a", WorkspaceID: "workspace-a", ConversationID: activeConv.Conversation.ID, TurnID: "another-turn",
		ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-active-2", Provider: "feishu", Reason: "authorization_required",
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.ReconcileConnectorAuthorization(t.Context(), workspaceagent.ConnectorAuthorizationGrant{
		UserID: "user-a", WorkspaceID: "workspace-a", ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-active-2", Provider: "feishu", CredentialRevision: 3,
	}); err != nil {
		t.Fatal(err)
	}
	afterActive, err := app.GetConversation(t.Context(), owner, "workspace-a", activeConv.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterActive.Turns) != 2 {
		t.Fatalf("expected active continuation turn to prevent duplicate continuation, got %d turns", len(afterActive.Turns))
	}
	// 跨 Reason 再次命中同一连接器授权缺口（missing_scope -> authorization_required）也不应再登记新 pending 等待。
	crossReason := workspaceagent.RecordPendingConnectorWaitWithStore(t.Context(), waits, continuationTurn, workspaceagent.ConversationTypeAgentSession, "", "pi", clibroker.AuthorizationRequired{
		WorkspaceID: "workspace-a", ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-active", Provider: "feishu", Reason: "authorization_required",
	})
	if crossReason.WaitID != "" {
		t.Fatalf("expected cross-reason repeated continuation failure not to register wait, got %q", crossReason.WaitID)
	}
}

type failingReadRepo struct {
	*chattest.MemoryRepository
	getErr error
}

func (r *failingReadRepo) GetConversation(_ context.Context, _, _, _ string) (workspaceagent.ConversationDetail, error) {
	return workspaceagent.ConversationDetail{}, r.getErr
}

func TestShouldSkipContinuationResumeFailsClosedOnConversationReadError(t *testing.T) {
	t.Parallel()
	repo := &failingReadRepo{MemoryRepository: chattest.NewMemoryRepository(), getErr: errors.New("db temporarily unavailable")}
	service, _ := workspaceagent.New(repo)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{})
	waits := chattest.NewMemoryAuthorizationWaitStore()
	owner := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	if err := app.SetAuthorizationWaitStore(waits, stubPrincipals{p: owner}); err != nil {
		t.Fatal(err)
	}
	if _, err := waits.RecordPending(t.Context(), workspaceagent.AuthorizationWaitRecord{
		UserID: "user-a", WorkspaceID: "workspace-a", ConversationID: "conv-err", TurnID: "t1",
		ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-1", Provider: "feishu", Reason: "missing_scope",
	}); err != nil {
		t.Fatal(err)
	}
	err := app.ReconcileConnectorAuthorization(t.Context(), workspaceagent.ConnectorAuthorizationGrant{
		UserID: "user-a", WorkspaceID: "workspace-a", ConnectorKind: workspaceagent.ConnectorKindLark, ConnectorID: "conn-1", Provider: "feishu", CredentialRevision: 2,
	})
	if err == nil {
		t.Fatal("expected ReconcileConnectorAuthorization to return error when GetConversation fails")
	}
}
