package botchannel

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestEngineHelpAndUnknownNeverProcessModel(t *testing.T) {
	store, backend, sender := newEngineFakes()
	engine := testEngine(t, store, backend, sender)

	store.claimJob = testJob("help", "/help")
	if worked, err := engine.StepJob(t.Context()); err != nil || !worked {
		t.Fatalf("StepJob(help) = %v, %v", worked, err)
	}
	if backend.resolveCalls != 0 || backend.processCalls != 0 || len(store.finished) != 1 || store.finished[0].reply.Text != HelpText {
		t.Fatalf("help must finish locally: resolve=%d process=%d finished=%#v", backend.resolveCalls, backend.processCalls, store.finished)
	}

	store.claimJob = testJob("unknown", "/not-a-command")
	if worked, err := engine.StepJob(t.Context()); err != nil || !worked {
		t.Fatalf("StepJob(unknown) = %v, %v", worked, err)
	}
	if backend.processCalls != 0 || !strings.Contains(store.finished[1].reply.Text, "未知指令") {
		t.Fatalf("unknown command entered model or missed reply: process=%d reply=%#v", backend.processCalls, store.finished[1].reply)
	}
}

func TestEngineTopicCommandAndExecutionSnapshot(t *testing.T) {
	store, backend, sender := newEngineFakes()
	backend.actor = Actor{UserID: "admin", Admin: true}
	store.policy = Policy{Provider: "lark", TenantID: "tenant", Revision: 3}
	engine := testEngine(t, store, backend, sender)
	store.claimJob = testJob("topic", "/topic on")
	if _, err := engine.StepJob(t.Context()); err != nil {
		t.Fatalf("StepJob(/topic) = %v", err)
	}
	if got := store.finished[0].policy; got == nil || !got.Threaded || got.Revision != 3 || got.UpdatedBy != "admin" {
		t.Fatalf("thread policy CAS input = %#v", got)
	}

	store.finished = nil
	job := testJob("execute", "/assistant")
	store.claimJob = job
	store.policy = Policy{Provider: "lark", TenantID: "tenant"}
	backend.actor = Actor{UserID: "user"}
	backend.result = Result{
		Session:   Session{Provider: "wrong", TenantID: "wrong", ChatID: "wrong", ScopeID: "wrong", UserID: "wrong", Revision: 99, Mode: "changed"},
		Text:      "started",
		Execution: &Execution{Kind: "task", ID: "task-1", StartedAt: time.Now().UTC()},
	}
	if _, err := engine.StepJob(t.Context()); err != nil {
		t.Fatalf("StepJob(execution) = %v", err)
	}
	finished := store.finished[0]
	if finished.session == nil || finished.session.Provider != "lark" || finished.session.TenantID != "tenant" || finished.session.ChatID != job.Event.ChatID || finished.session.ScopeID != job.Event.MessageID || finished.session.UserID != "user" || finished.session.Revision != 0 {
		t.Fatalf("execution overwrote current session identity: %#v", finished.session)
	}
	if finished.followup == nil || finished.followup.Snapshot == nil || finished.followup.Snapshot.UserID != "user" || finished.followup.ReplyTo != job.Event.MessageID {
		t.Fatalf("poll did not preserve original snapshot and reply target: %#v", finished.followup)
	}
}

func TestEngineReplyFailuresDoNotReprocessAndRevocationStopsDelivery(t *testing.T) {
	store, backend, sender := newEngineFakes()
	engine := testEngine(t, store, backend, sender)
	reply := Reply{ID: "reply", Event: testEvent("reply-event", "chat", "sender"), Text: "result"}
	store.claimReply = &reply
	sender.err = errors.New("network")
	if worked, err := engine.StepReply(t.Context()); !worked || err == nil {
		t.Fatalf("StepReply(retry) = %v, %v", worked, err)
	}
	if backend.processCalls != 0 || store.retryReplyCalls != 1 || store.finishReplyCalls != 0 {
		t.Fatalf("reply retry changed execution: process=%d retry=%d finish=%d", backend.processCalls, store.retryReplyCalls, store.finishReplyCalls)
	}

	store.claimReply = &Reply{ID: "revoked", Event: reply.Event, Session: &Session{UserID: "user"}, Text: "private"}
	backend.actor = Actor{UserID: "user"}
	backend.canDeliverErr = ErrUnauthorized
	sender.err = nil
	if worked, err := engine.StepReply(t.Context()); !worked || err != nil {
		t.Fatalf("StepReply(revoked) = %v, %v", worked, err)
	}
	if sender.calls != 1 || store.finishReplyCalls != 1 {
		t.Fatalf("revoked reply was delivered: sends=%d finish=%d", sender.calls, store.finishReplyCalls)
	}
}

func TestEngineGroupOwnsItsResourceCommandsAndParseBoundaries(t *testing.T) {
	store, backend, sender := newEngineFakes()
	backend.actor = Actor{UserID: "user"}
	engine := testEngine(t, store, backend, sender)
	job := testJob("group", "/workspace private")
	job.Event.Group = true
	store.claimJob = job
	if _, err := engine.StepJob(t.Context()); err != nil {
		t.Fatalf("StepJob(group) = %v", err)
	}
	if backend.processCalls != 1 || len(store.finished) != 1 || store.finished[0].session == nil || store.finished[0].session.UserID != "user" || !store.finished[0].session.Group {
		t.Fatalf("group command did not keep speaker session: process=%d finished=%#v", backend.processCalls, store.finished)
	}

	for _, text := range []string{"```\n/help\n```", "引用：/help", "普通 /help 文本"} {
		input, err := Parse(text)
		if err != nil || input.Command != "" {
			t.Fatalf("Parse(%q) = %#v, %v; want ordinary text", text, input, err)
		}
	}
	input, err := Parse(`/skill-load "skill one" 'v 1'`)
	if err != nil || input.Command != "skill-load" || len(input.Args) != 2 || input.Args[0] != "skill one" || input.Args[1] != "v 1" {
		t.Fatalf("Parse(quoted) = %#v, %v", input, err)
	}
	if _, err = Parse("/help\nmore"); err == nil {
		t.Fatal("Parse(multiline command) accepted")
	}
}

// TestParseTaskDraftCommandArguments 固定草稿指令的参数上限：/draft 最多“字段 名称 值”三项，
// /run 最多“confirm 修订号”两项；超出时拒绝而不是截断，避免错误地写入部分值。
func TestParseTaskDraftCommandArguments(t *testing.T) {
	for _, test := range []struct {
		text    string
		command string
		args    []string
		ok      bool
	}{
		{`/draft`, "draft", nil, true},
		{`/draft title "修复 登录"`, "draft", []string{"title", "修复 登录"}, true},
		{`/draft input goal "a b"`, "draft", []string{"input", "goal", "a b"}, true},
		{`/draft title 修复 登录 问题`, "draft", nil, false},
		{`/run confirm 3`, "run", []string{"confirm", "3"}, true},
		{`/run confirm 3 extra`, "run", nil, false},
		{`/task new`, "task", []string{"new"}, true},
		{`/status now`, "status", nil, false},
	} {
		input, err := Parse(test.text)
		if (err == nil) != test.ok {
			t.Fatalf("Parse(%q) error = %v, want ok=%v", test.text, err, test.ok)
		}
		if test.ok && strings.Join(input.Args, "|") != strings.Join(test.args, "|") {
			t.Fatalf("Parse(%q) args = %q, want %q", test.text, input.Args, test.args)
		}
		if test.ok && input.Command != test.command {
			t.Fatalf("Parse(%q) command = %q, want %q", test.text, input.Command, test.command)
		}
		if test.ok && !KnownCommand(input.Command) {
			t.Fatalf("KnownCommand(%q) = false", input.Command)
		}
	}
}

func TestCanonicalCommandAndParseBoundaries(t *testing.T) {
	for input, want := range map[string]string{
		" /DEV-MACHINE ": "dev-machine",
		"/TASK":          "task",
		"automations":    "automations",
		"/CONVERSATIONS": "conversations",
		"topic":          "topic",
	} {
		if got := CanonicalCommand(input); got != want || !KnownCommand(input) {
			t.Errorf("command %q normalized to %q, want known %q", input, got, want)
		}
	}
	for _, test := range []struct {
		text    string
		command string
		args    []string
		ok      bool
	}{
		{`/dev-machine "my dev machine"`, "dev-machine", []string{"my dev machine"}, true},
		{`/dev-machine one two`, "dev-machine", nil, false},
		{`/task "new task"`, "task", []string{"new task"}, true},
		{`/task new extra`, "task", nil, false},
		{`/automations "run one"`, "automations", []string{"run one"}, true},
		{`/automations one two`, "automations", nil, false},
		{`/topic status`, "topic", []string{"status"}, true},
		{`/conversations "saved conversation"`, "conversations", []string{"saved conversation"}, true},
		{`/conversations one two`, "conversations", nil, false},
	} {
		input, err := Parse(test.text)
		if (err == nil) != test.ok {
			t.Errorf("Parse(%q) error = %v, want ok=%v", test.text, err, test.ok)
			continue
		}
		if test.ok && (input.Command != test.command || strings.Join(input.Args, "|") != strings.Join(test.args, "|")) {
			t.Errorf("Parse(%q) = %#v", test.text, input)
		}
	}
	if _, err := Parse("/topic on\nmore"); err == nil {
		t.Fatal("Parse accepted multiline command")
	}
}

func TestEngineRemovedCommandsNeverProcessOrChangePolicy(t *testing.T) {
	for _, command := range []string{"personal-dev", "fusion-bot", "fusion-task", "fusion-agents", "thread", "sessions"} {
		t.Run(command, func(t *testing.T) {
			store, backend, sender := newEngineFakes()
			engine := testEngine(t, store, backend, sender)
			store.claimJob = testJob(command, "/"+command+" target")
			if _, err := engine.StepJob(t.Context()); err != nil {
				t.Fatal(err)
			}
			if KnownCommand(command) || backend.processCalls != 0 || len(store.finished) != 1 {
				t.Fatalf("removed command entered execution: resolve=%d process=%d finished=%#v", backend.resolveCalls, backend.processCalls, store.finished)
			}
			result := store.finished[0]
			if result.policy != nil || result.session != nil || result.reply == nil || !strings.Contains(result.reply.Text, "未知指令") {
				t.Fatalf("removed command changed state: %#v", result)
			}
			if strings.Contains(HelpText, "\n/"+command+" ") {
				t.Fatalf("help still advertises removed command %q", command)
			}
		})
	}
}

type engineStore struct {
	Store
	progress         []Reply
	progressErr      error
	claimJob         *Job
	claimReply       *Reply
	policy           Policy
	session          Session
	loadSessionErr   error
	route            Route
	finished         []finishedJob
	retriedJobs      []Job
	retryReplyCalls  int
	finishReplyCalls int
}

func (s *engineStore) PublishProgress(_ context.Context, _ Job, reply Reply) error {
	s.progress = append(s.progress, *cloneReply(&reply))
	return s.progressErr
}
func (s *engineStore) RetryJob(_ context.Context, job Job, _ time.Time, _ string) error {
	s.retriedJobs = append(s.retriedJobs, job)
	return nil
}

type finishedJob struct {
	session  *Session
	policy   *Policy
	reply    *Reply
	followup *Job
}

func (s *engineStore) ClaimJob(context.Context, string, string, string, time.Time, time.Duration) (*Job, error) {
	job := s.claimJob
	s.claimJob = nil
	return job, nil
}
func (s *engineStore) LoadPolicy(context.Context, string, string) (Policy, error) {
	return s.policy, nil
}
func (s *engineStore) ResolveRoute(_ context.Context, event Event, _ Policy) (Route, error) {
	if s.route.RootID != "" {
		return s.route, nil
	}
	return Route{ScopeID: event.MessageID, RootID: event.MessageID, Threaded: true}, nil
}
func (s *engineStore) LoadSession(context.Context, Session) (Session, error) {
	return s.session, s.loadSessionErr
}
func (s *engineStore) FinishJob(_ context.Context, _ Job, session *Session, policy *Policy, reply *Reply, followup *Job) error {
	s.finished = append(s.finished, finishedJob{session: cloneSession(session), policy: clonePolicy(policy), reply: cloneReply(reply), followup: cloneJob(followup)})
	return nil
}
func (s *engineStore) ClaimReply(context.Context, string, string, string, time.Time, time.Duration) (*Reply, error) {
	reply := s.claimReply
	s.claimReply = nil
	return reply, nil
}
func (s *engineStore) RetryReply(context.Context, Reply, time.Time, string) error {
	s.retryReplyCalls++
	return nil
}
func (s *engineStore) FinishReply(context.Context, Reply) error { s.finishReplyCalls++; return nil }

type engineBackend struct {
	processFn     func(context.Context, Actor, Session, Input) (Result, error)
	actor         Actor
	resolveErr    error
	resolveCalls  int
	processCalls  int
	result        Result
	processErr    error
	canDeliverErr error
	pollResult    PollResult
	polledSession Session
}

func (b *engineBackend) Resolve(context.Context, Event) (Actor, error) {
	b.resolveCalls++
	if b.resolveErr != nil {
		return Actor{}, b.resolveErr
	}
	return b.actor, nil
}
func (b *engineBackend) Process(ctx context.Context, actor Actor, session Session, input Input) (Result, error) {
	b.processCalls++
	if b.processFn != nil {
		return b.processFn(ctx, actor, session, input)
	}
	return b.result, b.processErr
}
func (b *engineBackend) Poll(_ context.Context, _ Actor, session Session, _ Execution) (PollResult, error) {
	b.polledSession = session
	return b.pollResult, nil
}
func (b *engineBackend) CanDeliver(context.Context, Actor, Session) error { return b.canDeliverErr }

type engineSender struct {
	calls int
	err   error
}

func (s *engineSender) SendBotReply(context.Context, Reply) error { s.calls++; return s.err }

func newEngineFakes() (*engineStore, *engineBackend, *engineSender) {
	return &engineStore{loadSessionErr: ErrNotFound}, &engineBackend{actor: Actor{UserID: "user"}}, &engineSender{}
}
func testEngine(t *testing.T, store *engineStore, backend *engineBackend, sender *engineSender) *Engine {
	t.Helper()
	engine, err := NewEngine(store, backend, sender, "lark", "tenant", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	return engine
}
func testJob(id, text string) *Job {
	return &Job{ID: id, Event: Event{Provider: "lark", TenantID: "tenant", ChatID: "chat", EventID: id, MessageID: id + "-message", SenderID: "sender", Text: text}}
}
func cloneSession(value *Session) *Session {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
func clonePolicy(value *Policy) *Policy {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
func cloneReply(value *Reply) *Reply {
	if value == nil {
		return nil
	}
	copy := *value
	copy.Session = cloneSession(value.Session)
	return &copy
}
func cloneJob(value *Job) *Job {
	if value == nil {
		return nil
	}
	copy := *value
	copy.Snapshot = cloneSession(value.Snapshot)
	return &copy
}

func TestLateCompletionKeepsOriginalTargetWithoutChangingCurrentSession(t *testing.T) {
	store, backend, sender := newEngineFakes()
	engine := testEngine(t, store, backend, sender)
	store.session = Session{UserID: "user", Mode: "assistant", ConversationID: "new"}
	job := testJob("old-poll", "old text")
	job.ReplyTo = "old-root"
	job.Threaded = true
	job.Snapshot = &Session{UserID: "user", Mode: "fusion-bot", ConversationID: "old"}
	job.Execution = &Execution{ID: "old-turn"}
	store.claimJob = job
	backend.pollResult = PollResult{Done: true, Text: "旧执行已完成"}
	if _, err := engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	done := store.finished[0]
	if done.session != nil || backend.polledSession.ConversationID != "old" || done.reply.ReplyTo != "old-root" || !done.reply.Threaded {
		t.Fatalf("changed original result target: %+v", done)
	}
}
func TestDeliveryAuthorizationOutageIsRetriedNotTreatedAsRevocation(t *testing.T) {
	store, backend, sender := newEngineFakes()
	engine := testEngine(t, store, backend, sender)
	store.claimReply = &Reply{ID: "reply", Event: testEvent("e", "chat", "sender"), Session: &Session{UserID: "user"}, Text: "private"}
	backend.canDeliverErr = errors.New("database unavailable")
	if _, err := engine.StepReply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if sender.calls != 0 || store.finishReplyCalls != 0 || store.retryReplyCalls != 1 {
		t.Fatalf("outage lost reply: %+v", store)
	}
}

type operationEngineBackend struct {
	*engineBackend
	advanced   []Execution
	advanceErr error
	abandoned  []Execution
	expire     bool
	expireAsks int
}

func (b *operationEngineBackend) ExpireOperation(session Session, _ Execution) (Result, bool) {
	b.expireAsks++
	session.Mode = "expired"
	return Result{Session: session}, b.expire
}

func (b *operationEngineBackend) AdvanceOperation(_ context.Context, _ Actor, session Session, operation Execution) (Result, error) {
	b.advanced = append(b.advanced, operation)
	session.Mode = "advanced"
	return Result{Session: session}, b.advanceErr
}
func (b *operationEngineBackend) AbandonOperation(session Session, operation Execution) Result {
	b.abandoned = append(b.abandoned, operation)
	session.Mode = "abandoned"
	return Result{Session: session}
}

// TestEngineOperationFollowupIsDurableAndRetried 固定持久操作复用执行后续任务：接受结果时在同一完成事务写入操作任务，
// 推进时按当前 Session CAS 收口；依赖故障不论尝试次数都退避重试，身份撤销时只调用 Abandon。
func TestEngineOperationFollowupIsDurableAndRetried(t *testing.T) {
	store, base, sender := newEngineFakes()
	backend := &operationEngineBackend{engineBackend: base}
	engine, err := NewEngine(store, backend, sender, "lark", "tenant", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	job := testJob("confirm", "/run confirm 3")
	store.claimJob = job
	base.result = Result{Session: Session{Mode: "fusion-task"}, Text: "已确认", Operation: &Execution{Kind: "task-draft-create", ID: "draft-1", WorkspaceID: "ws"}}
	if _, err := engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	followup := store.finished[0].followup
	if followup == nil || followup.Execution == nil || !followup.Execution.Operation || followup.Execution.ID != "draft-1" || followup.Snapshot == nil || followup.Snapshot.UserID != "user" || followup.ID == job.ID {
		t.Fatalf("operation followup = %#v", followup)
	}
	if reply := store.finished[0].reply; reply == nil || reply.Streaming {
		t.Fatalf("operation reply must not stream: %#v", reply)
	}

	store.finished = nil
	store.claimJob = testJob("both", "/run confirm 3")
	base.result.Execution = &Execution{Kind: "task", ID: "task-1"}
	if _, err := engine.StepJob(t.Context()); !errors.Is(err, ErrConflict) || len(store.finished) != 0 || len(store.retriedJobs) != 1 {
		t.Fatalf("execution and operation together = %v finished %d", err, len(store.finished))
	}

	store.retriedJobs, store.loadSessionErr = nil, nil
	store.session = Session{UserID: "user", Revision: 4, Mode: "fusion-task"}
	store.claimJob = cloneJob(followup)
	if _, err := engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	if done := store.finished[0]; done.session == nil || done.session.Mode != "advanced" || done.session.Revision != 4 || done.followup != nil || len(backend.advanced) != 1 {
		t.Fatalf("advance = %#v", done)
	}

	store.finished = nil
	backend.advanceErr = errors.New("task service timeout")
	retrying := cloneJob(followup)
	retrying.Attempts = 9
	store.claimJob = retrying
	if _, err := engine.StepJob(t.Context()); err == nil || len(store.finished) != 0 || len(store.retriedJobs) != 1 {
		t.Fatalf("dependency failure must be retried without final text: err=%v finished=%#v", err, store.finished)
	}

	backend.advanceErr = nil
	for _, revoke := range []func(){
		func() { base.resolveErr = ErrUnauthorized },
		func() { base.resolveErr, base.actor = nil, Actor{UserID: "someone-else"} },
	} {
		store.finished = nil
		revoke()
		store.claimJob = cloneJob(followup)
		if _, err := engine.StepJob(t.Context()); err != nil {
			t.Fatal(err)
		}
		if done := store.finished[0]; done.session == nil || done.session.Mode != "abandoned" || done.session.UserID != "user" {
			t.Fatalf("abandon = %#v", done)
		}
	}
	if len(backend.abandoned) != 2 || len(backend.advanced) != 2 {
		t.Fatalf("advanced = %d abandoned = %d", len(backend.advanced), len(backend.abandoned))
	}
}

// TestEngineOperationTimeoutCoversEveryRetryPath 固定超时判断在引擎层：会话读取后的身份解析故障与推进失败
// 都先询问 ExpireOperation；未超时继续退避，已超时以会话所有人结束任务且不调用 AdvanceOperation。
// 会话读取失败无法持久化收束，只能退避；普通执行轮询不受影响。
func TestEngineOperationTimeoutCoversEveryRetryPath(t *testing.T) {
	store, base, sender := newEngineFakes()
	backend := &operationEngineBackend{engineBackend: base}
	engine, err := NewEngine(store, backend, sender, "lark", "tenant", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	store.loadSessionErr = nil
	store.session = Session{UserID: "user", Revision: 2, Mode: "fusion-task"}
	operation := testJob("operation", "")
	operation.Snapshot = &Session{UserID: "user"}
	operation.Execution = &Execution{Kind: "task-draft-create", ID: "draft-1", Operation: true}

	for _, test := range []struct {
		name       string
		prepare    func()
		expire     bool
		finished   bool
		advanced   int
		expireAsks int
	}{
		{name: "身份解析故障未超时继续退避", prepare: func() { base.resolveErr = errors.New("identity down") }, expireAsks: 1},
		{name: "身份解析故障已超时结束且不推进", prepare: func() { base.resolveErr = errors.New("identity down") }, expire: true, finished: true, expireAsks: 1},
		{name: "推进失败已超时结束", prepare: func() { base.resolveErr, backend.advanceErr = nil, errors.New("task service down") }, expire: true, finished: true, advanced: 1, expireAsks: 1},
		{name: "身份恢复后未超时正常完成", prepare: func() { base.resolveErr, backend.advanceErr = nil, nil }, finished: true, advanced: 1},
		{name: "会话读取失败只能退避", prepare: func() { store.loadSessionErr = errors.New("database down") }, expire: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			store.finished, store.retriedJobs = nil, nil
			backend.advanced, backend.expireAsks, backend.expire = nil, 0, test.expire
			test.prepare()
			store.claimJob = cloneJob(operation)
			_, err := engine.StepJob(t.Context())
			if test.finished != (err == nil) || test.finished != (len(store.finished) == 1) || test.finished == (len(store.retriedJobs) == 1) {
				t.Fatalf("err = %v finished = %d retried = %d", err, len(store.finished), len(store.retriedJobs))
			}
			if len(backend.advanced) != test.advanced || backend.expireAsks != test.expireAsks {
				t.Fatalf("advanced = %d expire asks = %d", len(backend.advanced), backend.expireAsks)
			}
			if test.expire && test.finished {
				if done := store.finished[0]; done.session == nil || done.session.Mode != "expired" || done.session.UserID != "user" || done.session.Revision != 2 {
					t.Fatalf("expired finish = %#v", done.session)
				}
			}
		})
	}

	store.finished, store.retriedJobs, store.loadSessionErr = nil, nil, nil
	backend.expire, backend.expireAsks = true, 0
	base.resolveErr = errors.New("identity down")
	poll := testJob("poll", "")
	poll.Snapshot = &Session{UserID: "user"}
	poll.Execution = &Execution{Kind: "task", ID: "task-1"}
	store.claimJob = poll
	if _, err := engine.StepJob(t.Context()); err == nil || backend.expireAsks != 0 || len(store.retriedJobs) != 1 {
		t.Fatalf("execution poll retry semantics changed: err=%v asks=%d", err, backend.expireAsks)
	}
}

func TestParseRejectsDestructiveCommandExtraArguments(t *testing.T) {
	if _, err := Parse("/clear other-session"); err == nil {
		t.Fatal("unexpected destructive argument accepted")
	}
	input, err := Parse("/workspace\tworkspace-one")
	if err != nil || len(input.Args) != 1 || input.Args[0] != "workspace-one" {
		t.Fatalf("tab args: %+v %v", input, err)
	}
}

func TestEngineCommandReceiptKeepsStoredHistoryAuthorityWithoutReusingIt(t *testing.T) {
	store, backend, sender := newEngineFakes()
	engine := testEngine(t, store, backend, sender)
	session := Session{Mode: "assistant", UserID: "user", History: []Message{{Role: "assistant", Text: "earlier private resource"}}, PlatformAuthority: &PlatformAuthority{Fingerprint: "snapshot"}}
	if err := engine.finishResult(t.Context(), *testJob("metadata", "/status"), Actor{UserID: "user"}, session, Result{Session: session, Text: "current mode"}, false); err != nil {
		t.Fatal(err)
	}
	done := store.finished[0]
	if done.session.PlatformAuthority == nil || len(done.session.History) != 1 {
		t.Fatalf("stored history lost authority: %#v", done.session)
	}
	if done.reply.Session.PlatformAuthority != nil {
		t.Fatalf("metadata inherited unrelated resource authority: %#v", done.reply)
	}
}

func TestEngineProgressPersistsCurrentReadAuthority(t *testing.T) {
	store, backend, sender := newEngineFakes()
	engine := testEngine(t, store, backend, sender)
	backend.processFn = func(ctx context.Context, _ Actor, s Session, input Input) (Result, error) {
		if err := input.ProgressWithAuthority(ctx, "visible resource", PlatformAuthority{Fingerprint: "current", Reads: []PlatformReadCheck{{OperationID: "read", DataSHA256: "hash"}}}); err != nil {
			return Result{}, err
		}
		return Result{Session: s, Text: "done"}, nil
	}
	session := Session{Mode: "assistant", UserID: "user"}
	if err := engine.processInput(t.Context(), *testJob("stream", "hello"), Actor{UserID: "user"}, session, Input{Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	if len(store.progress) != 2 || store.progress[1].Session.PlatformAuthority == nil || store.progress[1].Session.PlatformAuthority.Fingerprint != "current" {
		t.Fatalf("progress proof=%#v", store.progress)
	}
	if session.PlatformAuthority != nil {
		t.Fatal("progress mutated prior session snapshot")
	}
}
