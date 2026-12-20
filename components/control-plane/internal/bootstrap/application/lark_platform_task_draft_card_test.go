package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestLarkDraftCardViewProjection(t *testing.T) {
	t.Parallel()
	catalog := newStubDraftCatalog()
	drafts := newTestTaskDrafts(catalog, &recordingTaskCreator{})
	_, principal := newLarkBackendIdentity(t)
	session, _, err := drafts.Open(t.Context(), principal, botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0]})
	if err != nil {
		t.Fatal(err)
	}
	view := drafts.cardView(t.Context(), principal, session, larkDraftCard{})
	if view.State != imgateway.TaskDraftEditing || view.DraftID != "draft-1" || view.Revision != 1 || view.WorkspaceID != principal.WorkspaceIDs[0] || view.Total != 7 || view.Done != 3 {
		t.Fatalf("view = %#v", view)
	}
	if view.Git.Current != "GitHub" || len(view.Git.Options) != 3 || !view.Git.Options[2].Blocked || view.Git.Options[0].Blocked {
		t.Fatalf("git = %#v", view.Git)
	}
	if len(view.Repository.Options) != 2 || view.Repository.Disabled || !view.Branch.Disabled || !strings.Contains(view.Branch.Notice, "请先选择代码仓库") {
		t.Fatalf("repository = %#v branch = %#v", view.Repository, view.Branch)
	}
	if view.Flow.Current != "智能编排" || !view.FlowVersion.Disabled || view.FlowVersion.Current != "自动（智能编排）" {
		t.Fatalf("flow = %#v version = %#v", view.Flow, view.FlowVersion)
	}
	if view.Model.Current != "claude · Gateway A" || !view.Model.Options[2].Blocked {
		t.Fatalf("model = %#v", view.Model)
	}
	if !slices.Contains(view.Missing, "任务名") || !slices.Contains(view.Summary, "执行目标：沙盒池") {
		t.Fatalf("missing = %v summary = %v", view.Missing, view.Summary)
	}

	session, _ = applyDraft(t, drafts, principal, session, larkFieldRepository, "", "org/app")
	session, _ = applyDraft(t, drafts, principal, session, larkFieldFlow, "", "delivery")
	view = drafts.cardView(t.Context(), principal, session, larkDraftCard{SearchField: larkFieldRepository, Keyword: "pay", Cleared: []string{"模型"}, Notice: "提示"})
	if len(view.Inputs) != 3 || !view.Inputs[1].ReadOnly || view.Inputs[1].Value != "org/app" || view.Inputs[0].Name != "goal" || !view.Inputs[0].Required {
		t.Fatalf("inputs = %#v", view.Inputs)
	}
	if view.Repository.Keyword != "pay" || view.Repository.Total != 1 || len(view.Repository.Options) != 1 || view.Repository.Options[0].Label != "org/payment" || view.Repository.Current != "org/app" {
		t.Fatalf("search = %#v", view.Repository)
	}
	if view.Branch.Current != "main" || view.FlowVersion.Current != "2.0.0" || view.Cleared[0] != "模型" || view.Notice != "提示" {
		t.Fatalf("view = %#v", view)
	}

	catalog.repositoryErr = errors.New("dial tcp 10.0.0.1: secret-host refused")
	view = drafts.cardView(t.Context(), principal, session, larkDraftCard{})
	if !view.Repository.Disabled || !strings.Contains(view.Repository.Notice, "暂时无法读取代码仓库候选") || strings.Contains(view.Repository.Notice, "secret-host") {
		t.Fatalf("repository failure = %#v", view.Repository)
	}
	catalog.repositoryErr = nil

	session, _ = applyDraft(t, drafts, principal, session, larkFieldTitle, "", "修复登录")
	session, _ = applyDraft(t, drafts, principal, session, larkFieldRequirement, "", "登录失败时提示原因")
	session, _ = applyDraft(t, drafts, principal, session, larkFieldInput, "goal", "修复登录提示")
	confirmed, err := drafts.Confirm(t.Context(), principal, session, "draft-1", session.TaskDraft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	view = drafts.cardView(t.Context(), principal, confirmed, larkDraftCard{})
	if view.State != imgateway.TaskDraftConfirming || len(view.Missing) != 0 || view.Git.Options != nil || len(view.Summary) == 0 {
		t.Fatalf("confirming view = %#v", view)
	}
}

func TestLarkDraftTextCommandsRefreshSameCard(t *testing.T) {
	t.Parallel()
	backend, principal := newDraftTestBackend(t, newStubDraftCatalog(), &recordingTaskCreator{})
	session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0]}
	cardOf := func(result botchannel.Result) imgateway.TaskDraftView {
		t.Helper()
		if len(result.TaskDrafts) != 1 {
			t.Fatalf("cards = %#v", result.TaskDrafts)
		}
		return result.TaskDrafts[0]
	}
	opened := processDraft(t, backend, principal, session, botchannel.Input{Command: "task", Args: []string{"new"}})
	if card := cardOf(opened); card.State != imgateway.TaskDraftEditing || card.Revision != 1 || len(card.Notes) != 2 || opened.Text != "已新建 Task 草稿，请在草稿卡中填写（修订 1）。" {
		t.Fatalf("open = %q card = %#v", opened.Text, card)
	}
	session = opened.Session
	for _, test := range []struct {
		input botchannel.Input
		text  string
	}{
		{input: botchannel.Input{Text: "需求"}, text: "已更新需求描述，草稿卡已刷新（修订 2）。"},
		{input: botchannel.Input{Command: "draft"}, text: "草稿详情见草稿卡（修订 1，已完成 3/7）。"},
		{input: botchannel.Input{Command: "status"}, text: "草稿详情见草稿卡（修订 1，已完成 3/7）。"},
		{input: botchannel.Input{Command: "draft", Args: []string{"repo"}}, text: "org/payment"},
	} {
		result := processDraft(t, backend, principal, session, test.input)
		card := cardOf(result)
		if card.DraftID != session.TaskDraft.ID || !strings.Contains(result.Text, test.text) || strings.Contains(result.Text, "任务名：") {
			t.Fatalf("%#v text = %q card = %#v", test.input, result.Text, card)
		}
	}
	session = fillDraftByText(t, backend, principal)
	cascaded := processDraft(t, backend, principal, session, botchannel.Input{Command: "draft", Args: []string{"git", "gitlab"}})
	if card := cardOf(cascaded); !strings.Contains(cascaded.Text, "已清空：代码仓库、基础分支") || strings.Join(card.Cleared, "、") != "代码仓库、基础分支" {
		t.Fatalf("cascade = %q card = %#v", cascaded.Text, card)
	}
	confirmation := processDraft(t, backend, principal, session, botchannel.Input{Command: "run"})
	if card := cardOf(confirmation); card.State != imgateway.TaskDraftConfirming || card.Revision != session.TaskDraft.Revision || !strings.Contains(confirmation.Text, fmt.Sprintf("/run confirm %d", session.TaskDraft.Revision)) {
		t.Fatalf("confirm = %q card = %#v", confirmation.Text, card)
	}
	accepted := processDraft(t, backend, principal, confirmation.Session, botchannel.Input{Command: "run", Args: []string{"confirm", fmt.Sprint(session.TaskDraft.Revision)}})
	if card := cardOf(accepted); card.State != imgateway.TaskDraftCreating || accepted.Operation == nil || accepted.Operation.Kind != larkDraftCreateOperation || accepted.Operation.ID != session.TaskDraft.ID {
		t.Fatalf("accepted = %q card = %#v operation = %#v", accepted.Text, card, accepted.Operation)
	}
	submitted, err := backend.AdvanceOperation(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, accepted.Session, *accepted.Operation)
	if err != nil {
		t.Fatal(err)
	}
	if card := cardOf(submitted); card.State != imgateway.TaskDraftSubmitted || card.TaskID != "task-1" || card.Notice != "" {
		t.Fatalf("submitted card = %#v", card)
	}
	if again := processDraft(t, backend, principal, submitted.Session, botchannel.Input{Command: "draft"}); len(again.TaskDrafts) != 0 {
		t.Fatalf("submitted draft card reopened: %#v", again.TaskDrafts)
	}

	reopened := processDraft(t, backend, principal, submitted.Session, botchannel.Input{Command: "task", Args: []string{"new"}}).Session
	kept := processDraft(t, backend, principal, reopened, botchannel.Input{Command: "assistant"})
	if len(kept.TaskDrafts) != 0 || kept.Session.TaskDraft == nil {
		t.Fatalf("assistant must keep draft without card: %#v", kept)
	}
	discarded := processDraft(t, backend, principal, reopened, botchannel.Input{Command: "cancel"})
	if card := cardOf(discarded); card.State != imgateway.TaskDraftDiscarded || card.DraftID != reopened.TaskDraft.ID {
		t.Fatalf("discarded card = %#v", card)
	}
}

func TestLarkDraftFormValidationUsesDraftRules(t *testing.T) {
	t.Parallel()
	backend, principal := newDraftTestBackend(t, newStubDraftCatalog(), &recordingTaskCreator{})
	session := fillDraftByText(t, backend, principal)
	draft := session.TaskDraft
	action := func(name, fields string, inputs map[string]string) imgateway.CardAction {
		return imgateway.CardAction{Action: name, Control: &imgateway.ControlAction{DraftID: draft.ID, Revision: draft.Revision, Field: fields, Inputs: inputs}}
	}
	for _, test := range []struct {
		name   string
		action imgateway.CardAction
		want   string
	}{
		{"清空任务名", action("task_draft_text", "title,requirement", map[string]string{"requirement": "x"}), "任务名不能为空"},
		{"需求超长", action("task_draft_text", "requirement", map[string]string{"requirement": strings.Repeat("需", larkDraftRequirementLimit+1)}), "最多"},
		{"整数参数", action("task_draft_inputs", "param_2", map[string]string{"param_2": "三次"}), "十进制整数"},
		{"派生参数", action("task_draft_inputs", "param_1", map[string]string{"param_1": "x"}), "已过期"},
		{"合法表单", action("task_draft_text", "title,requirement", map[string]string{"title": "新标题"}), ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := backend.ValidateTaskDraftAction(session, test.action)
			var rejection *imgateway.ActionRejection
			if test.want == "" {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if !errors.As(err, &rejection) || !errors.Is(err, imgateway.ErrInvalid) || !strings.Contains(rejection.Message, test.want) {
				t.Fatalf("err = %v, want %q", err, test.want)
			}
		})
	}
	stale := action("task_draft_text", "title", map[string]string{"title": ""})
	stale.Control.Revision--
	if err := backend.ValidateTaskDraftAction(session, stale); err != nil {
		t.Fatalf("stale form must pass through for refresh: %v", err)
	}
}

// draftCardStore 是端到端测试用的内存渠道存储：按事件 ID 幂等入队，按 Session revision 做 CAS，
// 同一 Reply ID 按卡片版本原位覆盖，并模拟已投递的外部消息 ID。与 postgres.go 一致：
// 完成事务内按 ID 幂等写入后续任务；RetryJob 让任务等待退避，resume 模拟退避到期后可再次领取。
type draftCardStore struct {
	botchannel.Store
	session botchannel.Session
	jobs    []botchannel.Job
	delayed []botchannel.Job
	events  map[string]bool
	replies map[string]botchannel.Reply
	retried []string
}

func (s *draftCardStore) resume() {
	s.jobs, s.delayed = append(s.jobs, s.delayed...), nil
}

func (s *draftCardStore) Enqueue(_ context.Context, event botchannel.Event) error {
	if s.events[event.EventID] {
		return nil
	}
	s.events[event.EventID] = true
	s.jobs = append(s.jobs, botchannel.Job{ID: event.EventID, Event: event})
	return nil
}
func (s *draftCardStore) HasControlReceipt(_ context.Context, id string) (bool, error) {
	return s.events[id], nil
}
func (s *draftCardStore) ClaimJob(context.Context, string, string, string, time.Time, time.Duration) (*botchannel.Job, error) {
	if len(s.jobs) == 0 {
		return nil, nil
	}
	job := s.jobs[0]
	s.jobs = s.jobs[1:]
	return &job, nil
}
func (s *draftCardStore) LoadPolicy(context.Context, string, string) (botchannel.Policy, error) {
	return botchannel.Policy{}, nil
}
func (s *draftCardStore) ResolveRoute(context.Context, botchannel.Event, botchannel.Policy) (botchannel.Route, error) {
	return botchannel.Route{ScopeID: "root", RootID: "root"}, nil
}
func (s *draftCardStore) LoadSession(context.Context, botchannel.Session) (botchannel.Session, error) {
	return s.session, nil
}
func (s *draftCardStore) PublishProgress(context.Context, botchannel.Job, botchannel.Reply) error {
	return nil
}
func (s *draftCardStore) RetryJob(_ context.Context, job botchannel.Job, _ time.Time, _ string) error {
	s.retried = append(s.retried, job.ID)
	job.Attempts++
	s.delayed = append(s.delayed, job)
	return nil
}
func (s *draftCardStore) FinishJob(_ context.Context, _ botchannel.Job, session *botchannel.Session, _ *botchannel.Policy, reply *botchannel.Reply, followup *botchannel.Job) error {
	if session != nil {
		if session.Revision != s.session.Revision {
			return botchannel.ErrConflict
		}
		next := *session
		next.Revision++
		s.session = next
	}
	if followup != nil && !s.events[followup.ID] {
		s.events[followup.ID] = true
		s.jobs = append(s.jobs, *followup)
	}
	if reply == nil {
		return nil
	}
	for _, related := range append(reply.Related, *reply) {
		if related.Text == "" {
			continue
		}
		existing, ok := s.replies[related.ID]
		if ok && existing.View != nil && existing.View.TaskDraft != nil && related.View.TaskDraft.Version < existing.View.TaskDraft.Version {
			continue
		}
		related.ExternalMessageID = "message-" + related.ID
		s.replies[related.ID] = related
	}
	return nil
}
func (s *draftCardStore) FindReply(_ context.Context, id string) (botchannel.Reply, error) {
	reply, ok := s.replies[id]
	if !ok {
		return botchannel.Reply{}, botchannel.ErrNotFound
	}
	return reply, nil
}

type draftCardSender struct{}

func (draftCardSender) SendBotReply(context.Context, botchannel.Reply) error { return nil }

// draftCardBackend 只替换飞书身份解析，其余全部走真实的平台 Bot 后端与草稿服务。
type draftCardBackend struct {
	*larkPlatformBackend
	users      map[string]string
	resolveErr error
}

func (backend *draftCardBackend) Resolve(_ context.Context, event botchannel.Event) (botchannel.Actor, error) {
	if backend.resolveErr != nil {
		return botchannel.Actor{}, backend.resolveErr
	}
	user, ok := backend.users[event.SenderID]
	if !ok {
		return botchannel.Actor{}, errors.Join(botchannel.ErrUnauthorized, conversation.ErrForbidden)
	}
	return botchannel.Actor{UserID: user}, nil
}

type draftCardHarness struct {
	t       *testing.T
	store   *draftCardStore
	backend *draftCardBackend
	engine  *botchannel.Engine
	actions imgateway.CardActionHandler
	clicks  int
}

func newDraftCardHarness(t *testing.T, creator *recordingTaskCreator) (*draftCardHarness, iam.Principal) {
	t.Helper()
	platform, principal := newDraftTestBackend(t, newStubDraftCatalog(), creator)
	store := &draftCardStore{events: map[string]bool{}, replies: map[string]botchannel.Reply{}, session: botchannel.Session{
		Provider: "lark", TenantID: "tenant", ChatID: "chat", ScopeID: "root", UserID: principal.SubjectID, Mode: larkModeAssistant, WorkspaceID: principal.WorkspaceIDs[0], Revision: 1,
	}}
	h := &draftCardHarness{t: t, store: store}
	h.start(platform, map[string]string{"sender": principal.SubjectID, "intruder": "someone-else"})
	return h, principal
}

func (h *draftCardHarness) start(platform *larkPlatformBackend, users map[string]string) {
	h.t.Helper()
	h.backend = &draftCardBackend{larkPlatformBackend: platform, users: users}
	engine, err := botchannel.NewEngine(h.store, h.backend, draftCardSender{}, "lark", "tenant", "worker", "")
	if err != nil {
		h.t.Fatal(err)
	}
	actions, err := botchannel.NewReplyActions(h.store, h.backend, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	h.engine, h.actions = engine, actions
}

// restart 模拟进程重启：丢弃引擎与后端实例，只保留持久存储与按幂等键去重的 Task 服务。
func (h *draftCardHarness) restart() {
	h.t.Helper()
	h.start(&larkPlatformBackend{larkPlatformBackendDependencies: h.backend.larkPlatformBackendDependencies}, h.backend.users)
	h.store.resume()
	h.drain()
}

func (h *draftCardHarness) drain() {
	h.t.Helper()
	for len(h.store.jobs) > 0 {
		_, _ = h.engine.StepJob(h.t.Context())
	}
}

func (h *draftCardHarness) text(text string) {
	h.t.Helper()
	h.clicks++
	id := fmt.Sprintf("text-%d", h.clicks)
	if err := h.store.Enqueue(h.t.Context(), botchannel.Event{Provider: "lark", TenantID: "tenant", ChatID: "chat", EventID: id, MessageID: id, SenderID: "sender", Text: text}); err != nil {
		h.t.Fatal(err)
	}
	h.drain()
}

// card 返回当前草稿（或最近收口草稿）卡片的最新持久快照。
func (h *draftCardHarness) card(draftID string) botchannel.Reply {
	h.t.Helper()
	for _, reply := range h.store.replies {
		if reply.View != nil && reply.View.TaskDraft != nil && reply.View.TaskDraft.DraftID == draftID {
			return reply
		}
	}
	h.t.Fatalf("no card for draft %s", draftID)
	return botchannel.Reply{}
}

func (h *draftCardHarness) click(sender string, card botchannel.Reply, action string, control imgateway.ControlAction) error {
	h.t.Helper()
	h.clicks++
	view := card.View.TaskDraft
	control.DraftID = view.DraftID
	if control.Revision == 0 {
		control.Revision = view.Revision
	}
	if control.ViewVersion == 0 {
		control.ViewVersion = view.Version
	}
	err := h.actions.HandleCardAction(h.t.Context(), imgateway.CardActionEvent{
		Provider: "lark", TenantID: "tenant", ExternalChatID: "chat", ExternalMessageID: card.ExternalMessageID, SenderExternalID: sender,
		EventID: fmt.Sprintf("click-%d", h.clicks), Action: imgateway.CardAction{Action: action, ReplyID: card.ID, Control: &control},
	})
	h.drain()
	return err
}

func TestLarkDraftCardCallbacksEndToEnd(t *testing.T) {
	t.Parallel()
	creator := &recordingTaskCreator{}
	h, _ := newDraftCardHarness(t, creator)
	h.text("/task new")
	draftID := h.store.session.TaskDraft.ID
	card := h.card(draftID)
	view := card.View.TaskDraft
	if view.State != imgateway.TaskDraftEditing || view.Revision != 1 || view.Git.Current != "GitHub" || view.Version != h.store.session.Revision {
		t.Fatalf("opened card = %#v session revision %d", view, h.store.session.Revision)
	}

	if err := h.click("sender", card, "task_draft_select", imgateway.ControlAction{Field: "repo", Value: "https://github.com/org/app.git"}); err != nil {
		t.Fatal(err)
	}
	card = h.card(draftID)
	if card.View.TaskDraft.Revision != 2 || card.View.TaskDraft.Branch.Current != "main" || !slices.Contains(card.View.TaskDraft.Notes, "已默认选中基础分支 main。") {
		t.Fatalf("repo card = %#v", card.View.TaskDraft)
	}
	stale := card

	if err := h.click("sender", card, "task_draft_select", imgateway.ControlAction{Field: "git", Value: "gitlab"}); err != nil {
		t.Fatal(err)
	}
	card = h.card(draftID)
	if card.View.TaskDraft.Revision != 3 || strings.Join(card.View.TaskDraft.Cleared, "、") != "代码仓库、基础分支" || card.View.TaskDraft.Repository.Current != "" {
		t.Fatalf("cascade card = %#v", card.View.TaskDraft)
	}

	if err := h.click("sender", stale, "task_draft_select", imgateway.ControlAction{Field: "git", Value: "github"}); err != nil {
		t.Fatal(err)
	}
	card = h.card(draftID)
	if card.View.TaskDraft.Revision != 3 || h.store.session.TaskDraft.GitConnectorID != "gitlab" || !strings.Contains(card.View.TaskDraft.Notice, "草稿已更新到修订 3") {
		t.Fatalf("old revision must refresh card without change: %#v", card.View.TaskDraft)
	}

	jobs := len(h.store.events)
	if err := h.click("intruder", card, "task_draft_select", imgateway.ControlAction{Field: "git", Value: "github"}); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatalf("non-owner err = %v", err)
	}
	if err := h.click("sender", card, "task_draft_select", imgateway.ControlAction{Field: "git", Value: "unknown"}); !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatalf("out-of-candidate err = %v", err)
	}
	if len(h.store.events) != jobs {
		t.Fatal("rejected clicks were enqueued")
	}

	for _, change := range []imgateway.ControlAction{{Field: "git", Value: "github"}} {
		if err := h.click("sender", h.card(draftID), "task_draft_select", change); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.click("sender", h.card(draftID), "task_draft_select", imgateway.ControlAction{Field: "repo", Value: "https://github.com/org/app.git"}); err != nil {
		t.Fatal(err)
	}
	card = h.card(draftID)
	if err := h.click("sender", card, "task_draft_text", imgateway.ControlAction{Field: "title,requirement", Inputs: map[string]string{"title": "修复登录", "requirement": "登录失败时给出明确提示"}}); err != nil {
		t.Fatal(err)
	}
	card = h.card(draftID)
	if card.View.TaskDraft.Title != "修复登录" || len(card.View.TaskDraft.Missing) != 0 {
		t.Fatalf("text card = %#v", card.View.TaskDraft)
	}

	before := card.View.TaskDraft.Version
	err := h.click("sender", card, "task_draft_text", imgateway.ControlAction{Field: "title,requirement", Inputs: map[string]string{"requirement": "x"}})
	var rejection *imgateway.ActionRejection
	if !errors.As(err, &rejection) || !strings.Contains(rejection.Message, "任务名不能为空") || h.card(draftID).View.TaskDraft.Version != before {
		t.Fatalf("invalid form must only toast: err=%v", err)
	}

	if err := h.click("sender", card, "task_draft_run", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}
	card = h.card(draftID)
	confirmedRevision := card.View.TaskDraft.Revision
	if card.View.TaskDraft.State != imgateway.TaskDraftConfirming {
		t.Fatalf("run card = %#v", card.View.TaskDraft)
	}
	oldConfirm := card

	h.text("新的需求")
	card = h.card(draftID)
	if card.View.TaskDraft.State != imgateway.TaskDraftEditing || card.View.TaskDraft.Revision != confirmedRevision+1 {
		t.Fatalf("edit after confirm = %#v", card.View.TaskDraft)
	}
	if err := h.click("sender", oldConfirm, "task_draft_confirm", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}
	if len(creator.requests) != 0 || !strings.Contains(h.card(draftID).View.TaskDraft.Notice, "草稿已更新") {
		t.Fatalf("stale confirm created task: %d %#v", len(creator.requests), h.card(draftID).View.TaskDraft)
	}

	if err := h.click("sender", h.card(draftID), "task_draft_run", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}
	card = h.card(draftID)
	if err := h.click("sender", card, "task_draft_back", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}
	if back := h.card(draftID).View.TaskDraft; back.State != imgateway.TaskDraftEditing || back.Revision != card.View.TaskDraft.Revision || h.store.session.TaskDraft.PendingConfirmRevision != 0 {
		t.Fatalf("back = %#v", back)
	}
	if err := h.click("sender", h.card(draftID), "task_draft_run", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}
	card = h.card(draftID)
	if err := h.click("sender", card, "task_draft_confirm", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}
	submitted := h.card(draftID)
	if submitted.View.TaskDraft.State != imgateway.TaskDraftSubmitted || submitted.View.TaskDraft.TaskID != "task-1" || h.store.session.TargetID != "task-1" || len(creator.requests) != 1 {
		t.Fatalf("submitted = %#v creates = %d", submitted.View.TaskDraft, len(creator.requests))
	}
	wantKey := fmt.Sprintf("lark-draft-%s-r%d", draftID, card.View.TaskDraft.Revision)
	if creator.requests[0].IdempotencyKey != wantKey {
		t.Fatalf("key = %s want %s", creator.requests[0].IdempotencyKey, wantKey)
	}

	if err := h.click("sender", card, "task_draft_confirm", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}
	if err := h.click("sender", card, "task_draft_confirm", imgateway.ControlAction{ViewVersion: card.View.TaskDraft.Version + 100}); err != nil {
		t.Fatal(err)
	}
	if again := h.card(draftID).View.TaskDraft; again.TaskID != "task-1" || len(creator.requests) != 1 || h.store.session.TargetID != "task-1" {
		t.Fatalf("repeated confirm = %#v creates = %d", again, len(creator.requests))
	}
}

// confirmDraftCard 通过文本填好草稿并点击「创建并执行」「确认创建」，返回草稿 ID 与确认时的修订号。
func confirmDraftCard(t *testing.T, h *draftCardHarness) (string, uint64) {
	t.Helper()
	h.text("/task new")
	draftID := h.store.session.TaskDraft.ID
	h.text("/draft title 修复登录")
	h.text("登录失败时给出明确提示")
	h.text("/draft repo org/app")
	if err := h.click("sender", h.card(draftID), "task_draft_run", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}
	card := h.card(draftID)
	if card.View.TaskDraft.State != imgateway.TaskDraftConfirming {
		t.Fatalf("card = %#v", card.View.TaskDraft)
	}
	if err := h.click("sender", card, "task_draft_confirm", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}
	return draftID, card.View.TaskDraft.Revision
}

func TestLarkDraftCardCreateRetriesAndRecoversAfterRestart(t *testing.T) {
	t.Parallel()
	creator := &recordingTaskCreator{err: context.DeadlineExceeded}
	h, _ := newDraftCardHarness(t, creator)
	draftID, revision := confirmDraftCard(t, h)
	creating := h.card(draftID)
	draft := h.store.session.TaskDraft
	wantKey := fmt.Sprintf("lark-draft-%s-r%d", draftID, revision)
	if creating.View.TaskDraft.State != imgateway.TaskDraftCreating || draft.Creation == nil || draft.Creation.IdempotencyKey != wantKey || draft.SubmittedTaskID != "" {
		t.Fatalf("creating card = %#v draft = %#v", creating.View.TaskDraft, draft)
	}
	if len(creator.requests) != 1 || len(h.store.retried) != 1 || len(h.store.delayed) != 1 || !h.store.delayed[0].Execution.Operation {
		t.Fatalf("dependency failure must keep operation for retry: creates=%d retried=%v", len(creator.requests), h.store.retried)
	}

	h.text("/draft title 新标题")
	h.text("/cancel")
	if h.store.session.TaskDraft == nil || h.store.session.TaskDraft.Title != "修复登录" || h.store.session.TaskDraft.Revision != revision || !larkDraftCreating(*h.store.session.TaskDraft) {
		t.Fatalf("creating draft must stay read-only: %#v", h.store.session.TaskDraft)
	}
	if err := h.click("sender", h.card(draftID), "task_draft_refresh", imgateway.ControlAction{}); !errors.Is(err, imgateway.ErrConflict) {
		t.Fatalf("creating card accepted action: %v", err)
	}

	h.store.resume()
	h.drain()
	if len(creator.requests) != 2 || len(h.store.delayed) != 1 || h.card(draftID).View.TaskDraft.State != imgateway.TaskDraftCreating {
		t.Fatalf("second failure = creates %d delayed %d", len(creator.requests), len(h.store.delayed))
	}

	creator.err = nil
	h.restart()
	submitted := h.card(draftID).View.TaskDraft
	if submitted.State != imgateway.TaskDraftSubmitted || submitted.TaskID != "task-1" || h.store.session.TargetID != "task-1" || h.store.session.TaskDraft.Creation != nil {
		t.Fatalf("recovered card = %#v session = %#v", submitted, h.store.session)
	}
	for _, request := range creator.requests {
		if request.IdempotencyKey != wantKey {
			t.Fatalf("recovery used key %s want %s", request.IdempotencyKey, wantKey)
		}
	}
	if len(creator.requests) != 3 || len(h.store.jobs) != 0 || len(h.store.delayed) != 0 {
		t.Fatalf("operation must converge: creates=%d jobs=%d delayed=%d", len(creator.requests), len(h.store.jobs), len(h.store.delayed))
	}
}

func TestLarkDraftCardCreateTimeoutThenReconfirmReturnsSameTask(t *testing.T) {
	t.Parallel()
	creator := &recordingTaskCreator{err: context.DeadlineExceeded}
	h, _ := newDraftCardHarness(t, creator)
	clock := time.Unix(40, 0).UTC()
	h.backend.Now = func() time.Time { return clock }
	draftID, revision := confirmDraftCard(t, h)
	wantKey := fmt.Sprintf("lark-draft-%s-r%d", draftID, revision)

	clock = clock.Add(10 * time.Minute)
	h.store.resume()
	h.drain()
	if view := h.card(draftID).View.TaskDraft; view.State != imgateway.TaskDraftCreating || len(h.store.delayed) != 1 || len(creator.requests) != 2 {
		t.Fatalf("before timeout = %#v delayed %d creates %d", view, len(h.store.delayed), len(creator.requests))
	}

	clock = clock.Add(larkDraftCreateTimeout)
	h.restart()
	timedOut := h.card(draftID)
	if view := timedOut.View.TaskDraft; view.State != imgateway.TaskDraftTimedOut || !strings.Contains(view.Notice, "SkyMythos 控制台") || len(h.store.delayed) != 0 || len(h.store.jobs) != 0 {
		t.Fatalf("timed out = %#v delayed %d jobs %d", view, len(h.store.delayed), len(h.store.jobs))
	}
	if err := h.click("sender", timedOut, "task_draft_refresh", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}

	creator.err, creator.byKey = nil, map[string]string{wantKey: "task-created-before-timeout"}
	if err := h.click("sender", h.card(draftID), "task_draft_confirm", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}
	done := h.card(draftID).View.TaskDraft
	if done.State != imgateway.TaskDraftSubmitted || done.TaskID != "task-created-before-timeout" || h.store.session.TargetID != "task-created-before-timeout" {
		t.Fatalf("reconfirmed = %#v", done)
	}
	for _, request := range creator.requests {
		if request.IdempotencyKey != wantKey {
			t.Fatalf("key = %s want %s", request.IdempotencyKey, wantKey)
		}
	}
}

// TestLarkDraftCardIdentityOutageCountsTowardTimeout 固定身份解析在推进前持续失败时同样计入等待上限：
// 未超时退避且不调用 Create；超时后结束操作任务，草稿转为“结果未确认”，卡片不含任何 TaskID。
func TestLarkDraftCardIdentityOutageCountsTowardTimeout(t *testing.T) {
	t.Parallel()
	creator := &recordingTaskCreator{err: context.DeadlineExceeded}
	h, _ := newDraftCardHarness(t, creator)
	clock := time.Unix(40, 0).UTC()
	h.backend.Now = func() time.Time { return clock }
	draftID, _ := confirmDraftCard(t, h)
	h.backend.resolveErr = errors.New("identity service unavailable")

	clock = clock.Add(larkDraftCreateTimeout - time.Minute)
	h.store.resume()
	h.drain()
	if view := h.card(draftID).View.TaskDraft; view.State != imgateway.TaskDraftCreating || len(h.store.delayed) != 1 || len(creator.requests) != 1 {
		t.Fatalf("before timeout = %#v delayed %d creates %d", view, len(h.store.delayed), len(creator.requests))
	}

	clock = clock.Add(time.Minute)
	h.store.resume()
	h.drain()
	view := h.card(draftID).View.TaskDraft
	draft := h.store.session.TaskDraft
	if view.State != imgateway.TaskDraftTimedOut || view.TaskID != "" || !strings.Contains(view.Notice, "SkyMythos 控制台") || draft.Creation.State != botchannel.TaskDraftTimedOut || draft.SubmittedTaskID != "" {
		t.Fatalf("timed out = %#v draft = %#v", view, draft)
	}
	if len(creator.requests) != 1 || len(h.store.jobs) != 0 || len(h.store.delayed) != 0 {
		t.Fatalf("identity outage must end without Create: creates %d jobs %d delayed %d", len(creator.requests), len(h.store.jobs), len(h.store.delayed))
	}
}

func TestLarkDraftCardIdentityRecoversBeforeTimeout(t *testing.T) {
	t.Parallel()
	creator := &recordingTaskCreator{err: context.DeadlineExceeded}
	h, _ := newDraftCardHarness(t, creator)
	clock := time.Unix(40, 0).UTC()
	h.backend.Now = func() time.Time { return clock }
	draftID, _ := confirmDraftCard(t, h)
	h.backend.resolveErr = errors.New("identity service unavailable")
	clock = clock.Add(10 * time.Minute)
	h.store.resume()
	h.drain()
	h.backend.resolveErr, creator.err = nil, nil
	clock = clock.Add(10 * time.Minute)
	h.store.resume()
	h.drain()
	if view := h.card(draftID).View.TaskDraft; view.State != imgateway.TaskDraftSubmitted || view.TaskID != "task-1" || len(creator.requests) != 2 {
		t.Fatalf("recovered = %#v creates %d", view, len(creator.requests))
	}
}

func TestLarkDraftCardBusinessRejectionAllowsEditing(t *testing.T) {
	t.Parallel()
	creator := &recordingTaskCreator{err: taskpolicy.ErrDisabled}
	h, _ := newDraftCardHarness(t, creator)
	draftID, revision := confirmDraftCard(t, h)
	failed := h.card(draftID)
	view := failed.View.TaskDraft
	if view.State != imgateway.TaskDraftFailed || !strings.Contains(view.Notice, "禁用") || strings.Contains(view.Notice, taskpolicy.ErrDisabled.Error()) {
		t.Fatalf("failed card = %#v", view)
	}
	if len(creator.requests) != 1 || len(h.store.retried) != 0 || len(h.store.delayed) != 0 {
		t.Fatalf("business rejection must terminate: creates=%d retried=%v", len(creator.requests), h.store.retried)
	}
	if err := h.click("sender", failed, "task_draft_confirm", imgateway.ControlAction{}); !errors.Is(err, imgateway.ErrConflict) {
		t.Fatalf("failed card accepted confirm: %v", err)
	}
	if err := h.click("sender", failed, "task_draft_back", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}
	back := h.card(draftID).View.TaskDraft
	if back.State != imgateway.TaskDraftEditing || back.Revision != revision || h.store.session.TaskDraft.Creation != nil {
		t.Fatalf("back = %#v", back)
	}
	h.text("/draft title 修复登录提示")
	creator.err = nil
	if err := h.click("sender", h.card(draftID), "task_draft_run", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}
	card := h.card(draftID)
	if err := h.click("sender", card, "task_draft_confirm", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}
	if done := h.card(draftID).View.TaskDraft; done.State != imgateway.TaskDraftSubmitted || done.TaskID != "task-1" || creator.requests[1].IdempotencyKey != fmt.Sprintf("lark-draft-%s-r%d", draftID, card.View.TaskDraft.Revision) {
		t.Fatalf("resubmitted = %#v requests = %#v", done, creator.requests)
	}
}

func TestLarkDraftCardAbandonsCreateWhenIdentityRevoked(t *testing.T) {
	t.Parallel()
	creator := &recordingTaskCreator{err: context.DeadlineExceeded}
	h, _ := newDraftCardHarness(t, creator)
	draftID, _ := confirmDraftCard(t, h)
	delete(h.backend.users, "sender")
	h.store.resume()
	h.drain()
	view := h.card(draftID).View.TaskDraft
	if view.State != imgateway.TaskDraftFailed || !strings.Contains(view.Notice, "SkyMythos 控制台") || len(creator.requests) != 1 || len(h.store.delayed) != 0 {
		t.Fatalf("abandoned card = %#v creates = %d", view, len(creator.requests))
	}
}

func TestLarkDraftCardDiscardClosesCard(t *testing.T) {
	t.Parallel()
	h, _ := newDraftCardHarness(t, &recordingTaskCreator{})
	h.text("/task new")
	draftID := h.store.session.TaskDraft.ID
	if err := h.click("sender", h.card(draftID), "task_draft_discard", imgateway.ControlAction{}); err != nil {
		t.Fatal(err)
	}
	card := h.card(draftID)
	if card.View.TaskDraft.State != imgateway.TaskDraftDiscarded || h.store.session.TaskDraft != nil {
		t.Fatalf("discarded = %#v", card.View.TaskDraft)
	}
	if err := h.click("sender", card, "task_draft_refresh", imgateway.ControlAction{}); !errors.Is(err, imgateway.ErrConflict) {
		t.Fatalf("closed card accepted action: %v", err)
	}
}
