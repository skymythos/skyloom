package agentconversation

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func fixture(id string) api.Accept {
	now := time.Now().UTC()
	return api.Accept{CreateConversation: true, Conversation: api.Conversation{ID: id, UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", Title: "中文会话", RuntimeID: "codex", ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}, Message: api.Message{ID: id + "-message", ConversationID: id, TurnID: id + "-turn", Role: "user", Text: "你好 🌍", CreatedAt: now}, Turn: api.Turn{ID: id + "-turn", ConversationID: id, WorkspaceID: "workspace", UserID: "owner", MessageID: id + "-message", RequestSHA256: digest(id), Model: json.RawMessage(`{"gatewayId":"test","modelId":"test"}`), CreatedAt: now}, Job: json.RawMessage(`{}`), InitialEvent: api.Event{Type: "turn.accepted", Data: json.RawMessage(`{"status":"queued"}`)}}
}
func TestAcceptMessageActionModeIsAtomicAndIdempotent(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	first := fixture("mode-conversation")
	first.Conversation.ActionMode = "confirm_each"
	a, _, err := s.Accept(t.Context(), first, "first")
	if err != nil {
		t.Fatal(err)
	}
	mode, err := s.TurnActionMode(t.Context(), a.Conversation.WorkspaceID, a.Conversation.ID, a.Turn.ID)
	if err != nil || mode != "confirm_each" {
		t.Fatalf("accepted snapshot: %q %v", mode, err)
	}
	if _, err = s.TurnActionMode(t.Context(), "foreign-workspace", a.Conversation.ID, a.Turn.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign snapshot: %v", err)
	}
	q := mainInputCandidate(a.Conversation, "second")
	q.ActionMode = "automatic"
	second, fresh, err := s.Accept(t.Context(), q, "second")
	if err != nil || !fresh || second.Conversation.ActionMode != "automatic" || second.Conversation.ActionModeRevision != 2 {
		t.Fatalf("second: %+v %v %v", second, fresh, err)
	}
	var fingerprint string
	if err = s.db.QueryRowContext(t.Context(), `SELECT digest FROM requests WHERE workspace=? AND key='second'`, a.Conversation.WorkspaceID).Scan(&fingerprint); err != nil || fingerprint != q.Turn.RequestSHA256 {
		t.Fatalf("legacy fingerprint changed: %q %v", fingerprint, err)
	}
	q.ActionMode = "smart_approval"
	if _, _, err = s.Accept(t.Context(), q, "second"); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed retry: %v", err)
	}
	q.ActionMode = "automatic"
	if replay, fresh, err := s.Accept(t.Context(), q, "second"); err != nil || fresh || replay.Turn.ID != second.Turn.ID {
		t.Fatalf("retry: %+v %v %v", replay, fresh, err)
	}
	failed := mainInputCandidate(second.Conversation, "failed")
	failed.ActionMode, failed.Turn.RetrySourceTurnID = "confirm_each", first.Turn.ID
	if _, _, err = s.Accept(t.Context(), failed, "failed"); !errors.Is(err, ErrConflict) {
		t.Fatalf("failed retry: %v", err)
	}
	inherited := mainInputCandidate(a.Conversation, "inherited")
	third, _, err := s.Accept(t.Context(), inherited, "inherited")
	if err != nil || third.Conversation.ActionMode != "automatic" || third.Conversation.ActionModeRevision != 2 {
		t.Fatalf("omitted mode overwrote current: %+v %v", third, err)
	}
	server := &Server{store: s}
	request, err := server.prepareClaimedRequest(t.Context(), native.RunRequest{WorkspaceID: a.Conversation.WorkspaceID, ConversationID: a.Conversation.ID, TurnID: a.Turn.ID, ActionMode: "confirm_each"})
	if err != nil || request.ActionMode != "confirm_each" {
		t.Fatalf("queued first gained permission: %+v %v", request, err)
	}
}

func TestPreparedConversationFirstMessageAcceptsActionMode(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("prepared-mode")
	c := q.Conversation
	c.EnvironmentGeneration = 7
	if _, err := s.Prepare(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	q.CreateConversation, q.ActionMode = false, "smart_approval"
	a, _, err := s.Accept(t.Context(), q, "first-prepared")
	if err != nil || a.Conversation.ActionMode != "smart_approval" || a.Conversation.ActionModeRevision != 2 {
		t.Fatalf("prepared first: %+v %v", a, err)
	}
}

func TestBusyMainInputRejectsModeChangeWithoutMutation(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, _ := mainInputFixture(t, s)
	q := mainInputCandidate(c, "changed-mode")
	q.ActionMode = "confirm_each"
	if _, _, err := s.AcceptMainInput(t.Context(), q, "changed-mode"); !errors.Is(err, ErrMainInputConfiguration) {
		t.Fatalf("busy mode change: %v", err)
	}
	detail, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || detail.Conversation.ActionMode != c.ActionMode || detail.Conversation.ActionModeRevision != c.ActionModeRevision || len(detail.Messages) != 1 || len(detail.Turns) != 1 {
		t.Fatalf("failed request changed state: %+v %v", detail, err)
	}
}

func openTest(t *testing.T) *Store {
	t.Helper()
	s := openTestFromTemplate(t)
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	s.SetProjectMemoryBackend(backend)
	t.Cleanup(func() { s.Close() })
	return s
}

func TestOpenWrongOwnerDoesNotMigrateExistingDatabase(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	path := filepath.Join(root, "conversations.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE metadata (key TEXT PRIMARY KEY, value TEXT NOT NULL); INSERT INTO metadata(key,value) VALUES('owner','another-owner')`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(root, "owner"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("wrong owner: %v", err)
	}
	readonly, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer readonly.Close()
	var tables int
	if err = readonly.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 1 {
		t.Fatalf("wrong owner changed schema: %d tables", tables)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err = os.Stat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("wrong owner created journal %s: %v", suffix, err)
		}
	}
}

func TestStorePrepareCreatesAnEmptyIdempotentConversation(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	now := time.Now().UTC()
	value := api.Conversation{ID: "prepared", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", Title: "新会话", RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 7, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	first, err := s.Prepare(context.Background(), value)
	if err != nil || first.ID != value.ID {
		t.Fatalf("prepare = %#v, %v", first, err)
	}
	second, err := s.Prepare(context.Background(), value)
	if err != nil || second.ID != value.ID {
		t.Fatalf("prepare replay = %#v, %v", second, err)
	}
	detail, err := s.Detail(context.Background(), "workspace", value.ID)
	if err != nil || len(detail.Messages) != 0 || len(detail.Turns) != 0 || len(detail.Events) != 0 {
		t.Fatalf("empty detail = %#v, %v", detail, err)
	}
	changed := value
	changed.RuntimeID = "claude"
	if _, err = s.Prepare(context.Background(), changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting replay error = %v", err)
	}
}

func TestStorePreparedConversationTitlesItsFirstMessageWithoutOverwritingRename(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := context.Background()
	now := time.Now().UTC()
	prepared := api.Conversation{ID: "prepared-title", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", Title: "新会话", RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 7, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	if _, err := s.Prepare(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	first := fixture(prepared.ID)
	first.CreateConversation = false
	first.Conversation = prepared
	first.Message.Text = "请为新的协作会话自动生成一个足够清晰的标题，并截断超过四十个字符的输入内容"
	if accepted, fresh, err := s.Accept(ctx, first, "prepared-title-first"); err != nil || !fresh || accepted.Conversation.Title != firstMessageTitle(first.Message.Text) {
		t.Fatalf("first acceptance = %#v, fresh=%v, err=%v", accepted, fresh, err)
	}

	capTitled := prepared
	capTitled.ID = "prepared-capability-title"
	if _, err := s.Prepare(ctx, capTitled); err != nil {
		t.Fatal(err)
	}
	withCap := fixture(capTitled.ID)
	withCap.CreateConversation = false
	withCap.Conversation = capTitled
	withCap.Message.Text = "[apigo-weekly](fusion-capability://mcp/mcp-weekly/0.0.0-save.1) 帮我生成本周周报"
	if accepted, fresh, err := s.Accept(ctx, withCap, "prepared-cap-title-first"); err != nil || !fresh || accepted.Conversation.Title != "apigo-weekly 帮我生成本周周报" {
		t.Fatalf("capability title = %q, err=%v", accepted.Conversation.Title, err)
	}

	manual := prepared
	manual.ID = "prepared-renamed"
	if _, err := s.Prepare(ctx, manual); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rename(ctx, manual.WorkspaceID, manual.ID, "用户命名的协作会话"); err != nil {
		t.Fatal(err)
	}
	renamed := fixture(manual.ID)
	renamed.CreateConversation = false
	renamed.Conversation = manual
	renamed.Message.Text = "不应覆盖用户命名"
	if accepted, fresh, err := s.Accept(ctx, renamed, "prepared-renamed-first"); err != nil || !fresh || accepted.Conversation.Title != "用户命名的协作会话" {
		t.Fatalf("renamed acceptance = %#v, fresh=%v, err=%v", accepted, fresh, err)
	}
}
func TestStoreAtomicAcceptIsolationAndRestart(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	q := fixture("conversation")
	a, fresh, err := s.Accept(ctx, q, "key")
	if err != nil || !fresh {
		t.Fatalf("accept: %v %v", fresh, err)
	}
	q.Turn.ID = "other-turn"
	q.Message.ID = "other-message"
	q.Turn.MessageID = q.Message.ID
	q.Message.TurnID = q.Turn.ID
	replay, fresh, err := s.Accept(ctx, q, "key")
	if err != nil || fresh || replay.Turn.ID != a.Turn.ID {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	q.Turn.RequestSHA256 = digest("changed")
	if _, _, err = s.Accept(ctx, q, "key"); !errors.Is(err, ErrConflict) {
		t.Fatalf("idempotency: %v", err)
	}
	if _, err = s.Detail(ctx, "other", a.Conversation.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("workspace: %v", err)
	}
	if err = s.Start(ctx, "workspace", a.Conversation.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	event := native.Event{Sequence: 1, Kind: "message", Text: "正常中文 🌍"}
	if err = s.AppendNative(ctx, "workspace", a.Conversation.ID, a.Turn.ID, event); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(ctx, "workspace", a.Conversation.ID, a.Turn.ID, event); err != nil {
		t.Fatal(err)
	}
	event.Text = "changed"
	if err = s.AppendNative(ctx, "workspace", a.Conversation.ID, a.Turn.ID, event); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err = s.AppendNative(ctx, "workspace", a.Conversation.ID, a.Turn.ID, native.Event{Sequence: 2, Kind: "completed", Text: "完成 🌍"}); err != nil {
		t.Fatal(err)
	}
	if err = s.ExportJournal(ctx); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	detail, err := s.Detail(ctx, "workspace", a.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Messages) != 2 || detail.Messages[1].Text != "完成 🌍" || detail.Turns[0].Status != "succeeded" || len(detail.Events) != 7 {
		t.Fatalf("restart: %+v", detail)
	}
	if _, err = Open(root, "other-owner"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("owner reassignment: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(root, "events.ndjson"))
	if err != nil || len(b) == 0 {
		t.Fatalf("journal: %v", err)
	}
}
func TestConcurrentAcceptAndRecoveryNeverReplay(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := context.Background()
	q := fixture("concurrent")
	var wg sync.WaitGroup
	var mu sync.Mutex
	freshCount := 0
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, fresh, err := s.Accept(ctx, q, "same")
			if err != nil {
				t.Error(err)
			}
			if fresh {
				mu.Lock()
				freshCount++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if freshCount != 1 {
		t.Fatalf("fresh=%d", freshCount)
	}
	if err := s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	d, err := s.Detail(ctx, "workspace", q.Conversation.ID)
	if err != nil || d.Turns[0].Status != "queued" || !d.Queue.Paused {
		t.Fatalf("recover: %+v %v", d, err)
	}
	if _, _, err = s.Cancel(ctx, "workspace", q.Conversation.ID, q.Turn.ID, d.Turns[0].Revision); err != nil {
		t.Fatal(err)
	}
	if err = s.Delete(ctx, "workspace", q.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	items, err := s.List(ctx, "workspace")
	if err != nil || len(items) != 0 {
		t.Fatal("deleted conversation listed")
	}
}

type blockingExecutor struct {
	started chan struct{}
	release chan struct{}
}

type credentialLeakingExecutor struct{}

func (credentialLeakingExecutor) Run(_ context.Context, q native.RunRequest, emit func(native.Event) error) error {
	credential := q.GitCredentials[0]
	basic := base64.StdEncoding.EncodeToString([]byte(credential.Username + ":" + credential.Token))
	return emit(native.Event{Sequence: 1, Kind: "completed", Text: credential.Token + " " + basic + " " + url.QueryEscape(credential.Token)})
}
func (credentialLeakingExecutor) Permission(context.Context, native.PermissionResponse) error {
	return nil
}

func (e *blockingExecutor) Run(ctx context.Context, q native.RunRequest, emit func(native.Event) error) error {
	close(e.started)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-e.release:
	}
	return emit(native.Event{Sequence: 1, Kind: "completed", Text: "中文 " + q.Model.APIKey})
}
func (e *blockingExecutor) Permission(context.Context, native.PermissionResponse) error { return nil }
func TestRPCScopeDetachedExecutionAndSecretRedaction(t *testing.T) {
	store := openTest(t)
	executor := &blockingExecutor{started: make(chan struct{}), release: make(chan struct{})}
	server, err := NewServer(context.Background(), store, 7, executor)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	q := fixture("detached")
	request := api.Request{Operation: "accept", WorkspaceID: "workspace", IdempotencyKey: "key", Accept: &q, Native: &native.RunRequest{WorkspaceID: "workspace", ConversationID: q.Conversation.ID, TurnID: q.Turn.ID, RuntimeID: "codex", RuntimeGeneration: 7, TimeoutSeconds: 10, Model: native.Model{APIKey: "never-save-secret"}}}
	if _, err = server.Call(context.Background(), &request); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7")))
	result, err := server.Call(ctx, &request)
	if err != nil || result.Error != "" {
		t.Fatalf("accept: %+v %v", result, err)
	}
	cancel()
	select {
	case <-executor.started:
	case <-time.After(time.Second):
		t.Fatal("not started")
	}
	close(executor.release)
	testConvPollUntil(t, 3*time.Second, 10*time.Millisecond, func() bool {
		d, e := store.Detail(context.Background(), "workspace", q.Conversation.ID)
		if e == nil && len(d.Messages) == 2 {
			if d.Messages[1].Text != "中文 [REDACTED]" {
				t.Fatal(d.Messages)
			}
			return true
		}
		return false
	}, func() {
		t.Fatal("request cancellation terminated detached turn")
	})
}

func TestRPCFinalPersistenceGateRedactsGitCredentialsFromSQLiteAndJournal(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	store, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server, err := NewServer(context.Background(), store, 7, credentialLeakingExecutor{})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	accepted := fixture("git-credential-redaction")
	token := "git token/+="
	request := api.Request{Operation: "accept", WorkspaceID: "workspace", IdempotencyKey: "key", Accept: &accepted, Native: &native.RunRequest{WorkspaceID: "workspace", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID, RuntimeID: "codex", RuntimeGeneration: 7, TimeoutSeconds: 10, Model: native.Model{APIKey: "model-secret"}, GitCredentials: []native.GitCredential{{ScopeURL: "https://git.example/team/repo", Username: "octo", Token: token, Identity: "credential-revision-7"}}}}
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	if response, err := server.Call(ctx, &request); err != nil || response.Error != "" {
		t.Fatalf("accept: %+v %v", response, err)
	}
	testConvPollUntil(t, 3*time.Second, 10*time.Millisecond, func() bool {
		detail, err := store.Detail(context.Background(), "workspace", accepted.Conversation.ID)
		if err == nil && len(detail.Messages) == 2 {
			if detail.Messages[1].Text != "[REDACTED] [REDACTED] [REDACTED]" {
				t.Fatalf("persisted message = %q", detail.Messages[1].Text)
			}
			return true
		}
		return false
	}, func() {
		t.Fatal("credential-redacted terminal event was not persisted")
	})
	if err := store.ExportJournal(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(root, "conversations.sqlite"), filepath.Join(root, "events.ndjson")} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, leaked := range []string{token, base64.StdEncoding.EncodeToString([]byte("octo:" + token)), url.QueryEscape(token)} {
			if strings.Contains(string(raw), leaked) {
				t.Fatalf("%s contains credential material %q", path, leaked)
			}
		}
	}
}

func TestStoreAllowsSwitchingRuntimeBeforeFirstTurnAndLocksAfterwards(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := context.Background()
	now := time.Now().UTC()
	prepared := api.Conversation{ID: "prepared-switch", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", Title: "新会话", RuntimeID: "pi", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 7, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	if _, err := s.Prepare(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	first := fixture(prepared.ID)
	first.CreateConversation = false
	first.Conversation = prepared
	first.Conversation.RuntimeID = "codex"
	accepted, _, err := s.Accept(ctx, first, "switch-before-first-turn")
	if err != nil {
		t.Fatalf("switch runtime before first turn failed: %v", err)
	}
	if accepted.Conversation.RuntimeID != "codex" {
		t.Fatalf("runtime = %q want codex", accepted.Conversation.RuntimeID)
	}
	detail, err := s.Detail(ctx, "workspace", prepared.ID)
	if err != nil || detail.Conversation.RuntimeID != "codex" {
		t.Fatalf("persisted conversation runtime = %q err=%v", detail.Conversation.RuntimeID, err)
	}
	second := fixture(prepared.ID)
	second.CreateConversation = false
	second.Conversation = accepted.Conversation
	second.Conversation.RuntimeID = "claude"
	second.Turn.ID = prepared.ID + "-turn-2"
	second.Message.ID = prepared.ID + "-message-2"
	second.Message.TurnID = second.Turn.ID
	second.Turn.MessageID = second.Message.ID
	second.Turn.RequestSHA256 = digest(prepared.ID + "-2")
	if _, _, err := s.Accept(ctx, second, "switch-after-first-turn"); !errors.Is(err, ErrConflict) {
		t.Fatalf("switch runtime after turn error = %v want ErrConflict", err)
	}
}

func TestStoreAllowsDeletingPausedQueuedAndParkedConversationsButRejectsActive(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := t.Context()

	active := fixture("conv-active-delete")
	accepted, _, err := s.Accept(ctx, active, "conv-active-delete-1")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Delete(ctx, accepted.Conversation.WorkspaceID, accepted.Conversation.ID); !errors.Is(err, ErrActive) {
		t.Fatalf("unpaused queued delete error = %v want ErrActive", err)
	}

	if _, err = s.db.ExecContext(ctx, `INSERT INTO queue_controls(conversation,revision,paused,editing) VALUES(?,1,1,'')`, accepted.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.Delete(ctx, accepted.Conversation.WorkspaceID, accepted.Conversation.ID); err != nil {
		t.Fatalf("paused queued delete error = %v want nil", err)
	}
	if _, err = s.Detail(ctx, accepted.Conversation.WorkspaceID, accepted.Conversation.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted detail = %v want ErrNotFound", err)
	}

	parked := fixture("conv-parked-delete")
	parkedAccepted, _, err := s.Accept(ctx, parked, "conv-parked-delete-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE turns SET status='running' WHERE id=?`, parkedAccepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.Delete(ctx, parkedAccepted.Conversation.WorkspaceID, parkedAccepted.Conversation.ID); !errors.Is(err, ErrActive) {
		t.Fatalf("unparked running delete error = %v want ErrActive", err)
	}
	nowUnix := time.Now().UTC().Unix()
	if _, err = s.db.ExecContext(ctx, `INSERT INTO permission_requests(id,conversation,turn,workspace,state,wait_state,created_at,document) VALUES(?,?,?,?,'pending','waiting',?,'{}')`,
		"perm-1", parkedAccepted.Conversation.ID, parkedAccepted.Turn.ID, parkedAccepted.Conversation.WorkspaceID, nowUnix); err != nil {
		t.Fatal(err)
	}
	if err = s.Delete(ctx, parkedAccepted.Conversation.WorkspaceID, parkedAccepted.Conversation.ID); err != nil {
		t.Fatalf("permission-parked running delete error = %v want nil", err)
	}
}

func canonicalTemp(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}
