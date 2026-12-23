package botchannel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// Engine 在数据库租约内处理一条输入。外部执行与回复分开恢复，回复失败不重跑模型。
type Engine struct {
	store                             Store
	backend                           Backend
	sender                            Sender
	provider, tenant, owner, loginURL string
	resolveLoginURL                   func(context.Context) (string, error)
}

func NewEngine(store Store, backend Backend, sender Sender, provider, tenant, owner, loginURL string) (*Engine, error) {
	if store == nil || backend == nil || sender == nil || provider == "" || tenant == "" || owner == "" {
		return nil, errors.New("invalid bot engine dependencies")
	}
	return &Engine{store: store, backend: backend, sender: sender, provider: provider, tenant: tenant, owner: owner, loginURL: loginURL}, nil
}

// SetLoginURLResolver 设置消息生成时读取的控制台地址，必须在启动 worker 前调用。
func (engine *Engine) SetLoginURLResolver(resolve func(context.Context) (string, error)) {
	engine.resolveLoginURL = resolve
}

func (engine *Engine) RunJobs(ctx context.Context, onError func(error)) {
	engine.run(ctx, engine.StepJob, onError)
}
func (engine *Engine) RunReplies(ctx context.Context, onError func(error)) {
	engine.run(ctx, engine.StepReply, onError)
}
func (engine *Engine) run(ctx context.Context, step func(context.Context) (bool, error), onError func(error)) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		worked, err := step(ctx)
		if err != nil && ctx.Err() == nil && onError != nil {
			onError(err)
		}
		delay := 500 * time.Millisecond
		if worked && err == nil {
			delay = 10 * time.Millisecond
		}
		timer.Reset(delay)
	}
}

// StepJob 给单个输入120秒预算，小于持久租约；完成结果与会话版本原子提交。
func (engine *Engine) StepJob(parent context.Context) (bool, error) {
	job, err := engine.store.ClaimJob(parent, engine.provider, engine.tenant, engine.owner, time.Now().UTC(), 150*time.Second)
	if errors.Is(err, ErrNotFound) || err == nil && job == nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(parent, 120*time.Second)
	defer cancel()
	err = engine.process(ctx, *job)
	if err == nil {
		return true, nil
	}
	if parent.Err() != nil {
		return true, err
	}
	if job.Execution == nil && !durableControlJob(*job) && job.Attempts >= 5 {
		finishErr := engine.finishText(parent, *job, nil, nil, "处理暂时失败，未能确认执行结果。请先使用 /result 查询当前执行，再决定是否重试。")
		if finishErr == nil {
			return true, err
		}
	}
	// 完成事务失败可能已有外部执行；相同输入重试时 Backend 必须复用幂等键。
	retryErr := engine.store.RetryJob(parent, *job, time.Now().UTC().Add(backoff(job.Attempts)), "processing_failed")
	return true, errors.Join(err, retryErr)
}

func (engine *Engine) process(ctx context.Context, job Job) error {
	if job.Execution != nil && job.Execution.Operation {
		return engine.advance(ctx, job)
	}
	if job.Execution != nil {
		actor, err := engine.backend.Resolve(ctx, job.Event)
		if errors.Is(err, ErrUnauthorized) {
			return engine.store.FinishJob(ctx, job, nil, nil, nil, nil)
		}
		if err != nil {
			return err
		}
		return engine.poll(ctx, actor, job)
	}
	if job.Event.ControlAction != nil {
		return engine.processControl(ctx, job)
	}
	if job.Event.ReplyAction != nil {
		return engine.processReplyAction(ctx, job)
	}
	policy, err := engine.store.LoadPolicy(ctx, job.Event.Provider, job.Event.TenantID)
	if err != nil {
		return err
	}
	if parsed, _ := Parse(job.Event.Text); parsed.Command == "automation" {
		policy.Threaded = true
	}
	route := Route{ScopeID: job.ReplyTo, RootID: job.ReplyTo, Threaded: job.Threaded}
	if route.RootID == "" {
		route, err = engine.store.ResolveRoute(ctx, job.Event, policy)
		if err != nil {
			return err
		}
	}
	job.ReplyTo, job.Threaded = route.RootID, route.Threaded
	if job.Event.UnsupportedContent {
		return engine.finishText(ctx, job, nil, nil, "当前仅支持文字消息，请发送文字说明；图片、音视频和文件尚未接入。")
	}
	input, parseErr := Parse(job.Event.Text)
	input.IdempotencyKey = stableID("input", job.ID)
	input.PlatformBotID = job.Event.PlatformBotID
	if parseErr != nil {
		return engine.finishText(ctx, job, nil, nil, parseErr.Error())
	}
	if input.Command == "help" {
		return engine.finishText(ctx, job, nil, nil, HelpText)
	}
	if input.Command == "login" {
		hint, hintErr := engine.loginHint(ctx)
		if hintErr != nil {
			return hintErr
		}
		return engine.finishText(ctx, job, nil, nil, "请在 SkyMythos 控制台登录并绑定飞书账号。"+hint)
	}
	actor, err := engine.backend.Resolve(ctx, job.Event)
	if err != nil && !errors.Is(err, ErrUnauthorized) {
		return err
	}
	if err != nil {
		hint, hintErr := engine.loginHint(ctx)
		if hintErr != nil {
			return hintErr
		}
		return engine.finishText(ctx, job, nil, nil, "尚未完成平台账号绑定，或当前账号不可用。请登录 SkyMythos 控制台检查飞书绑定后重试。"+hint)
	}
	if input.Command == "topic" {
		return engine.topic(ctx, job, actor, policy, input)
	}
	key := Session{Group: job.Event.Group, Provider: job.Event.Provider, TenantID: job.Event.TenantID, ChatID: job.Event.ChatID, ScopeID: route.ScopeID, UserID: actor.UserID, Mode: "assistant"}
	session, err := engine.store.LoadSession(ctx, key)
	if errors.Is(err, ErrNotFound) {
		session = key
	} else if err != nil {
		return err
	}
	session.Group = job.Event.Group
	if !KnownCommand(input.Command) {
		return engine.finishText(ctx, job, &session, nil, "未知指令 /"+input.Command+"。输入 /help 查看可用指令；指令不会作为模型请求执行。")
	}
	return engine.processInput(ctx, job, actor, session, input)
}

// processInput 复用普通输入的进度、会话 CAS 和最终回复原子提交。
func (engine *Engine) processInput(ctx context.Context, job Job, actor Actor, session Session, input Input) error {
	if input.Command == "" {
		input.ReplyID = engine.reply(job, &session, "正在思考…").ID
		if err := engine.prepareProgress(ctx, job, session, &input); err != nil {
			return err
		}
	}
	input.Event = &job.Event
	result, err := engine.backend.Process(ctx, actor, session, input)
	if errors.Is(err, ErrUnauthorized) {
		return engine.finishText(ctx, job, nil, nil, "当前资源权限已变化。请使用 /workspace 重新选择，或 /assistant 返回平台助手。")
	}
	if err != nil {
		return err
	}
	if result.Acknowledge && (result.Execution != nil || result.Operation != nil) {
		if sender, ok := engine.sender.(AcknowledgementSender); ok {
			ack := Reply{Event: job.Event, Session: &result.Session, ReplyTo: job.Event.MessageID, Streaming: result.Operation != nil}
			if err := sender.Acknowledge(ctx, ack); err != nil {
				slog.Warn("Bot execution acknowledgement failed", "job", job.ID, "error", err)
			}
		}
	}
	return engine.finishResult(ctx, job, actor, session, result, input.Command == "")
}

func (engine *Engine) finishResult(ctx context.Context, job Job, actor Actor, session Session, result Result, newAnswer bool) error {
	if err := engine.versionAssistantResult(ctx, &result); err != nil {
		return err
	}
	// 后端只能改变业务状态，不得改写主体、渠道或并发版本。
	next := result.Session
	next.Group = session.Group
	next.Provider, next.TenantID, next.ChatID, next.ScopeID, next.UserID, next.Revision = session.Provider, session.TenantID, session.ChatID, session.ScopeID, session.UserID, session.Revision
	if result.Execution != nil {
		next.LastExecution = result.Execution
	}
	if !sameConversationBoundary(next, session) {
		next.ContextEpoch = session.ContextEpoch + 1
	}
	if newAnswer {
		next.AnswerEpoch = session.AnswerEpoch + 1
	}
	replySession := next
	if !newAnswer && result.Assistant == nil {
		// 指令的即时回执不重放旧助手正文；存储的历史仍保留原读取证明供下一轮校验。
		replySession.PlatformAuthority = nil
	}
	reply := engine.reply(job, &replySession, result.Text)
	if reply != nil {
		reply.PlainText = result.PlainText
	}
	if result.ReplyTo != "" {
		job.ReplyTo, job.Threaded = result.ReplyTo, result.Threaded
		if reply != nil {
			reply.ReplyTo, reply.Threaded = result.ReplyTo, result.Threaded
		}
	}
	if reply != nil && result.Assistant != nil {
		reply.ID = result.ReplyID
		if next.AssistantTurn != nil {
			reply.Event.Text = next.AssistantTurn.OriginalText
		}
		reply.View = &imgateway.ConversationView{Assistant: result.Assistant}
		reply.Streaming = result.Assistant.State == "running"
	}
	var poll *Job
	if result.Execution != nil && !result.Execution.ExternalDelivery {
		if result.Operation != nil {
			return ErrConflict
		}
		if reply != nil {
			reply.Streaming = true
		}
		poll = &Job{ID: stableID("poll", job.ID), Event: job.Event, Snapshot: &next, Execution: result.Execution, ReplyTo: job.ReplyTo, Threaded: job.Threaded}
	}
	if result.Operation != nil {
		operation := *result.Operation
		operation.Operation = true
		poll = &Job{ID: stableID("operation", job.ID+"\x00"+operation.Kind+"\x00"+operation.ID), Event: job.Event, Snapshot: &next, Execution: &operation, ReplyTo: job.ReplyTo, Threaded: job.Threaded}
	}
	var err error
	// 后台操作的收束可能发生在身份无法解析时，只投递 Backend 返回的卡片，不追加会话投影。
	if projectsConversation(job, result) {
		reply, err = engine.attachConversation(ctx, actor, job, next, result.Execution, reply, next.Revision+1)
	}
	if err != nil {
		if result.Execution == nil && len(result.QuestionUpdates) == 0 {
			return err
		}
		// 执行或问题响应已经在领域持久化，展示查询失败不能丢掉其恢复 poll。
		// 后续轮询重新读取完整投影；投递前仍单独核验当前身份与权限。
		reply = engine.reply(job, &next, result.Text)
		if reply != nil {
			reply.Streaming = result.Execution != nil
		}
	}
	if len(result.QuestionUpdates) > 0 {
		if reply == nil {
			reply = &Reply{}
		}
		for i := range result.QuestionUpdates {
			q := result.QuestionUpdates[i]
			identity := next.Provider + "\x00" + next.TenantID + "\x00" + next.ChatID + "\x00" + next.ScopeID + "\x00" + next.UserID
			snapshot := next
			snapshot.Revision++
			snapshot.LastExecution = &Execution{Kind: "workspace-turn", ID: q.TurnID, WorkspaceID: next.WorkspaceID, ConversationID: next.ConversationID}
			reply.Related = append(reply.Related, Reply{ID: stableID("question", identity+"\x00"+q.ID), Event: job.Event, Session: &snapshot, Text: q.Message, ReplyTo: job.ReplyTo, Threaded: job.Threaded, View: &imgateway.ConversationView{Question: &q}})
		}
	}
	reply = appendCardReplies(job, next, reply, result)
	return engine.store.FinishJob(ctx, job, savedSession(&next, result), nil, reply, poll)
}

// advance 推进会话提交后登记的后台操作。依赖故障返回错误，由 StepJob 按执行任务的退避无限重试；
// 收束结果与当前会话按 revision CAS 原子提交，与其他输入并发冲突时同样重试。
func (engine *Engine) advance(ctx context.Context, job Job) error {
	backend, ok := engine.backend.(OperationBackend)
	if !ok || job.Snapshot == nil {
		return engine.store.FinishJob(ctx, job, nil, nil, nil, nil)
	}
	session, err := engine.store.LoadSession(ctx, *job.Snapshot)
	if errors.Is(err, ErrNotFound) {
		return engine.store.FinishJob(ctx, job, nil, nil, nil, nil)
	}
	if err != nil {
		return err
	}
	// 会话读取失败时无法持久化任何收束，只能退避；读取成功后的每条重试路径都先交给 ExpireOperation 判断超时。
	actor, err := engine.backend.Resolve(ctx, job.Event)
	var result Result
	switch {
	case err != nil && !errors.Is(err, ErrUnauthorized):
	case err == nil && actor.UserID == session.UserID:
		result, err = engine.advanceOperationProgress(ctx, job, actor, session, backend)
	default:
		err = ErrUnauthorized
	}
	if errors.Is(err, ErrUnauthorized) {
		actor, result, err = Actor{UserID: session.UserID}, backend.AbandonOperation(session, *job.Execution), nil
	}
	if err != nil {
		expired, ok := backend.ExpireOperation(session, *job.Execution)
		if !ok {
			return err
		}
		actor, result = Actor{UserID: session.UserID}, expired
	}
	return engine.finishResult(ctx, job, actor, session, result, false)
}

func (engine *Engine) poll(ctx context.Context, actor Actor, job Job) error {
	if job.Snapshot == nil || job.Snapshot.UserID != actor.UserID {
		return engine.store.FinishJob(ctx, job, nil, nil, nil, nil)
	}
	if err := engine.backend.CanDeliver(ctx, actor, *job.Snapshot); err != nil {
		if !errors.Is(err, ErrUnauthorized) {
			return err
		}
		return engine.store.FinishJob(ctx, job, nil, nil, nil, nil)
	}
	result, err := engine.backend.Poll(ctx, actor, *job.Snapshot, *job.Execution)
	if errors.Is(err, ErrUnauthorized) {
		return engine.store.FinishJob(ctx, job, nil, nil, nil, nil)
	}
	if err != nil {
		return err
	}
	reply := engine.reply(job, job.Snapshot, result.Text)
	if reply != nil && (job.Execution.Kind == "agents-run") {
		reply.PlainText = true
	}
	if reply != nil {
		reply.Streaming = !result.Done
	}
	current, loadErr := engine.store.LoadSession(ctx, *job.Snapshot)
	if loadErr != nil && !errors.Is(loadErr, ErrNotFound) {
		return loadErr
	}
	if loadErr == nil && sameConversationBoundary(current, *job.Snapshot) {
		reply, err = engine.attachConversation(ctx, actor, job, current, job.Execution, reply, current.Revision)
		if err != nil {
			return err
		}
	} else if backend, ok := engine.backend.(ConversationBackend); ok && job.Snapshot.Mode == "fusion-bot" {
		// 目标已切换时仍保留旧轮次的冻结摘要，但不再发布旧目标的控制入口。
		views, err := backend.ProjectConversation(ctx, actor, *job.Snapshot, job.Execution)
		if err != nil {
			return err
		}
		if reply != nil && views.Answer != nil {
			reply.View = &imgateway.ConversationView{Answer: views.Answer}
		}
	}
	if !result.Done {
		if reply != nil {
			if err := engine.store.PublishProgress(ctx, job, *reply); err != nil {
				return err
			}
		}
		return engine.store.RetryJob(ctx, job, time.Now().UTC().Add(2*time.Second), "")
	}
	return engine.store.FinishJob(ctx, job, nil, nil, reply, nil)
}

func (engine *Engine) topic(ctx context.Context, job Job, actor Actor, policy Policy, input Input) error {
	if len(input.Args) == 0 || len(input.Args) == 1 && input.Args[0] == "status" {
		return engine.finishText(ctx, job, nil, nil, fmt.Sprintf("IM 回复话题模式：%s。适用于此 Bot 下所有模式、私聊和群聊；已有会话及任务保留原回复位置。", onOff(policy.Threaded)))
	}
	if len(input.Args) != 1 || input.Args[0] != "on" && input.Args[0] != "off" {
		return engine.finishText(ctx, job, nil, nil, "用法：/topic on、/topic off 或 /topic status。")
	}
	if !actor.Admin {
		return engine.finishText(ctx, job, nil, nil, "只有平台配置管理员可以修改 IM 回复话题模式。")
	}
	enabled := input.Args[0] == "on"
	if policy.Threaded == enabled {
		return engine.finishText(ctx, job, nil, nil, "IM 回复话题模式已是 "+onOff(enabled)+"。")
	}
	policy.Threaded, policy.UpdatedBy = enabled, actor.UserID
	return engine.finishText(ctx, job, nil, &policy, "已将 IM 回复话题模式设为 "+onOff(enabled)+"。从下一条新会话生效；已有话题和执行继续回复原位置。")
}
func (engine *Engine) finishText(ctx context.Context, job Job, session *Session, policy *Policy, text string) error {
	return engine.store.FinishJob(ctx, job, nil, policy, engine.reply(job, session, text), nil)
}
func (engine *Engine) reply(job Job, session *Session, text string) *Reply {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	// Poll 与首次输入共享外部事件身份，因此确认、增量及终态更新同一卡片。
	key := job.Event.Provider + "\x00" + job.Event.TenantID + "\x00" + job.Event.EventID
	return &Reply{ID: stableID("reply", key), Event: job.Event, Session: session, Text: text, ReplyTo: job.ReplyTo, Threaded: job.Threaded}
}
func (engine *Engine) loginHint(ctx context.Context) (string, error) {
	address := engine.loginURL
	if engine.resolveLoginURL != nil {
		var err error
		address, err = engine.resolveLoginURL(ctx)
		if err != nil {
			return "", err
		}
	}
	if address == "" {
		return "", nil
	}
	return "\n" + address, nil
}

// StepReply 只重试投递；权限被撤销时停止发送，绝不重新执行输入。
func (engine *Engine) StepReply(parent context.Context) (bool, error) {
	reply, err := engine.store.ClaimReply(parent, engine.provider, engine.tenant, engine.owner, time.Now().UTC(), 60*time.Second)
	if errors.Is(err, ErrNotFound) || err == nil && reply == nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	if reply.Session != nil {
		actor, resolveErr := engine.backend.Resolve(ctx, reply.Event)
		if resolveErr != nil && !errors.Is(resolveErr, ErrUnauthorized) {
			return true, engine.store.RetryReply(parent, *reply, time.Now().UTC().Add(backoff(reply.Attempts)), "identity_unavailable")
		}
		if resolveErr != nil || actor.UserID != reply.Session.UserID {
			return true, engine.store.FinishReply(ctx, *reply)
		}
		if authErr := engine.backend.CanDeliver(ctx, actor, *reply.Session); authErr != nil {
			if !errors.Is(authErr, ErrUnauthorized) {
				return true, engine.store.RetryReply(parent, *reply, time.Now().UTC().Add(backoff(reply.Attempts)), "authorization_unavailable")
			}
			return true, engine.store.FinishReply(ctx, *reply)
		}
	}
	if err = engine.sender.SendBotReply(ctx, *reply); err != nil {
		retryErr := engine.store.RetryReply(parent, *reply, time.Now().UTC().Add(backoff(reply.Attempts)), "delivery_failed")
		return true, errors.Join(err, retryErr)
	}
	return true, engine.store.FinishReply(ctx, *reply)
}

// taskDraftReplyID 是一份草稿在私聊会话中的唯一卡片；文本指令与卡片回调都原位更新它。
func taskDraftReplyID(session Session, draftID string) string {
	return stableID("task-draft", session.Provider+"\x00"+session.TenantID+"\x00"+session.ChatID+"\x00"+session.ScopeID+"\x00"+session.UserID+"\x00"+draftID)
}

func stableID(prefix, value string) string {
	sum := sha256.Sum256([]byte(prefix + ":" + value))
	return prefix + ":" + hex.EncodeToString(sum[:16])
}
func backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 6 {
		attempt = 6
	}
	return time.Duration(1<<attempt) * time.Second
}
func onOff(enabled bool) string {
	if enabled {
		return "on"
	}
	return "off"
}
