package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// larkDraftCardOptionLimit 是卡片上每个字段展示的候选上限；仓库与分支沿用文本候选上限并提供搜索。
const larkDraftCardOptionLimit = 50

// larkDraftCard 是一次卡片投影的附加信息：搜索词只影响对应字段的候选，Cleared/Notes 来自本次修改，
// Notice 是需要用户注意的业务提示。
type larkDraftCard struct {
	SearchField larkDraftField
	Keyword     string
	Cleared     []string
	Notes       []string
	Notice      string
}

// cardView 投影未提交的草稿。候选读取失败只降级为字段提示，不阻断卡片；
// 待确认、创建中与创建被拒绝的状态只展示绑定修订号的摘要，不读取候选，也不需要有效的 principal。
func (drafts *larkTaskDrafts) cardView(ctx context.Context, principal iam.Principal, session botchannel.Session, card larkDraftCard) imgateway.TaskDraftView {
	draft := *session.TaskDraft
	checks := larkDraftChecklist(draft)
	view := imgateway.TaskDraftView{
		DraftID: draft.ID, Revision: draft.Revision, WorkspaceID: draft.WorkspaceID, State: imgateway.TaskDraftEditing,
		Total: len(checks), Missing: larkDraftMissing(draft), Summary: larkDraftFieldLines(draft),
		Title: draft.Title, Requirement: draft.Requirement,
		Cleared: card.Cleared, Notes: card.Notes, Notice: card.Notice,
	}
	view.Done = view.Total - len(view.Missing)
	switch {
	case larkDraftCreating(draft):
		view.State = imgateway.TaskDraftCreating
		return view
	case larkDraftCreationState(draft) == botchannel.TaskDraftTimedOut:
		view.State, view.Notice = imgateway.TaskDraftTimedOut, emptyAs(card.Notice, draft.Creation.Notice)
		return view
	case draft.Creation != nil:
		view.State, view.Notice = imgateway.TaskDraftFailed, emptyAs(card.Notice, draft.Creation.Notice)
		return view
	case draft.PendingConfirmRevision != 0 && draft.PendingConfirmRevision == draft.Revision:
		view.State = imgateway.TaskDraftConfirming
		return view
	}
	field := func(name larkDraftField, current string, values ...string) imgateway.TaskDraftFieldView {
		keyword := ""
		if name == card.SearchField {
			keyword = card.Keyword
		}
		return drafts.cardField(ctx, principal, session, name, current, keyword, values)
	}
	view.Knowledge = field(larkFieldKnowledge, "", draft.KnowledgeBaseIDs...)
	view.Git = field(larkFieldGit, "", draft.GitConnectorID)
	view.Repository = field(larkFieldRepository, draft.RepositoryName, draft.Repository)
	view.Branch = field(larkFieldBranch, draft.BaseBranch, draft.BaseBranch)
	view.Flow = field(larkFieldFlow, "", draft.FlowID)
	view.FlowVersion = field(larkFieldVersion, draft.FlowVersion, draft.FlowVersion)
	if draft.FlowID == larkDraftIntelligentFlow {
		view.FlowVersion.Current = "自动（智能编排）"
	}
	model := ""
	if draft.ModelRef != nil {
		model = draft.ModelRef.GatewayID + "/" + draft.ModelRef.Model
	}
	view.Model = field(larkFieldModel, "", model)
	if view.Model.Current == "" && draft.ModelRef != nil {
		view.Model.Current = draft.ModelRef.Model + " · " + draft.ModelRef.GatewayID
	}
	for _, spec := range draft.FlowInputSpecs {
		input := imgateway.TaskDraftInputView{Name: spec.Name, Type: spec.Type, Required: spec.Required, Value: draft.FlowInputs[spec.Name]}
		if spec.Name == larkDraftRepositoryInput {
			input.ReadOnly, input.Value = true, draft.RepositoryName
		}
		view.Inputs = append(view.Inputs, input)
	}
	return view
}

// cardField 读取一个字段的实时候选。前置字段缺失或缺凭据时字段不可选并展示原因；
// 已选取值即使超出展示上限也保留在候选中，使下拉框能显示当前选择。
func (drafts *larkTaskDrafts) cardField(ctx context.Context, principal iam.Principal, session botchannel.Session, field larkDraftField, current, keyword string, values []string) imgateway.TaskDraftFieldView {
	view := imgateway.TaskDraftFieldView{Current: current, Keyword: keyword}
	for _, value := range values {
		if value != "" {
			view.Values = append(view.Values, value)
		}
	}
	candidates, err := drafts.Candidates(ctx, principal, session, session.TaskDraft.ID, field, keyword)
	var rejection *larkDraftRejection
	if errors.As(err, &rejection) {
		view.Disabled, view.Notice = true, rejection.Message
		return view
	}
	if err != nil {
		view.Disabled, view.Notice = true, "暂时无法读取"+field.label()+"候选，请点击「刷新候选」重试。"
		return view
	}
	limit := larkDraftCardOptionLimit
	if field == larkFieldRepository || field == larkFieldBranch {
		limit = larkDraftCandidateLimit
	}
	view.Total = len(candidates.Options)
	allBlocked := true
	for index, option := range candidates.Options {
		selected := slices.Contains(view.Values, option.Value)
		if selected && view.Current == "" && len(view.Values) == 1 {
			view.Current = option.Label
		}
		allBlocked = allBlocked && option.Blocked != ""
		if index < limit || selected {
			view.Options = append(view.Options, imgateway.TaskDraftOption{Value: option.Value, Label: option.Label, Blocked: option.Blocked != ""})
		}
	}
	switch {
	case len(candidates.Options) == 0 && keyword != "":
		view.Notice = "没有匹配“" + keyword + "”的" + field.label() + "。"
	case len(candidates.Options) == 0:
		view.Notice = emptyAs(candidates.Notice, "当前没有可选的"+field.label()+"。")
	case allBlocked:
		view.Notice = candidates.Notice
	}
	if view.Current == "" && len(view.Values) == 1 {
		view.Current = view.Values[0]
	}
	return view
}

// larkDraftClosedView 是已提交或已丢弃草稿的收口卡片，不含候选与操作；notice 说明会话未随之切换等情况。
func larkDraftClosedView(draft botchannel.TaskDraft, state, notice string) imgateway.TaskDraftView {
	return imgateway.TaskDraftView{DraftID: draft.ID, Revision: draft.Revision, WorkspaceID: draft.WorkspaceID, State: state, TaskID: draft.SubmittedTaskID, Summary: larkDraftFieldLines(draft), Notice: notice}
}

// larkDraftSubmittedView 收口已创建 Task 的草稿卡；会话已切换到其他模式或 Task 时说明如何查看新 Task。
func larkDraftSubmittedView(session botchannel.Session) imgateway.TaskDraftView {
	draft := *session.TaskDraft
	notice := ""
	if session.TargetID != draft.SubmittedTaskID {
		notice = "会话当前不在该 Task，发送 /task " + draft.SubmittedTaskID + " 切换查看。"
	}
	return larkDraftClosedView(draft, imgateway.TaskDraftSubmitted, notice)
}

func larkDraftOperation(draft botchannel.TaskDraft) *botchannel.Execution {
	return &botchannel.Execution{Kind: larkDraftCreateOperation, ID: draft.ID, WorkspaceID: draft.WorkspaceID}
}

// attachDraftCards 让文本指令与卡片共享同一份草稿状态：处理后草稿仍未提交则刷新同一张卡片；
// 原草稿被丢弃、替换或提交时，把原卡片收口为静态状态。处理函数已附带的卡片不重复生成。
func (backend *larkPlatformBackend) attachDraftCards(ctx context.Context, principal iam.Principal, before botchannel.Session, result botchannel.Result) botchannel.Result {
	drafts, ok := backend.taskDrafts()
	if !ok {
		return result
	}
	after := result.Session
	if previous := before.TaskDraft; previous != nil && previous.SubmittedTaskID == "" {
		switch {
		case after.TaskDraft == nil || after.TaskDraft.ID != previous.ID:
			result.TaskDrafts = append(result.TaskDrafts, larkDraftClosedView(*previous, imgateway.TaskDraftDiscarded, ""))
		case after.TaskDraft.SubmittedTaskID != "":
			result.TaskDrafts = append(result.TaskDrafts, larkDraftSubmittedView(after))
		}
	}
	attached := slices.ContainsFunc(result.TaskDrafts, func(view imgateway.TaskDraftView) bool {
		return after.TaskDraft != nil && view.DraftID == after.TaskDraft.ID
	})
	if larkDraftActive(after) && !attached {
		result.TaskDrafts = append(result.TaskDrafts, drafts.cardView(ctx, principal, after, larkDraftCard{}))
	}
	return result
}

// processDraftControl 把卡片回调翻译为草稿服务调用，并返回刷新后的卡片；卡片回调不追加文本消息。
// 修订号过期、确认失效、创建进行中、候选外取值和业务拒绝都只刷新卡片并提示，Session 不变；
// 依赖故障原样返回，交由渠道重试。“确认创建”只登记持久创建，Create 由后台操作完成。
func (backend *larkPlatformBackend) processDraftControl(ctx context.Context, principal iam.Principal, session botchannel.Session, input botchannel.ControlInput) (botchannel.Result, error) {
	drafts, ok := backend.taskDrafts()
	if !ok {
		return reply(session, "当前部署未启用飞书 Task 草稿，请在 Console 创建 Task。"), nil
	}
	draft := session.TaskDraft
	if draft == nil || draft.ID != input.DraftID {
		return reply(session, "这张草稿卡片已失效，请发送 /draft 查看当前草稿。"), nil
	}
	if draft.SubmittedTaskID != "" {
		if input.Action != "task_draft_confirm" {
			return reply(session, "该草稿已创建 Task "+draft.SubmittedTaskID+"。"), nil
		}
		next, _, err := drafts.Accept(principal, session, draft.ID, input.ExpectedRevision)
		if err != nil {
			return backend.draftFailure(session, err)
		}
		return withDraftCards(reply(next, ""), larkDraftSubmittedView(next)), nil
	}
	if !larkDraftActive(session) {
		return reply(session, "草稿已保留但当前不在编辑状态，使用 /task new 恢复编辑。"), nil
	}
	var card larkDraftCard
	if input.Action != "task_draft_refresh" && input.ExpectedRevision != draft.Revision {
		card.Notice = fmt.Sprintf("草稿已更新到修订 %d，卡片已刷新为最新内容，请核对后重新操作。", draft.Revision)
		return withDraftCards(reply(session, ""), drafts.cardView(ctx, principal, session, card)), nil
	}
	next := session
	var update larkDraftUpdate
	var err error
	switch input.Action {
	case "task_draft_refresh":
	case "task_draft_search":
		card.SearchField, card.Keyword = larkDraftField(input.Field), strings.TrimSpace(input.Inputs["keyword"])
	case "task_draft_select":
		next, update, err = drafts.Apply(ctx, principal, session, larkDraftChange{DraftID: draft.ID, ExpectedRevision: input.ExpectedRevision, Field: larkDraftField(input.Field), Values: []string{input.Value}})
	case "task_draft_knowledge":
		next, update, err = drafts.Apply(ctx, principal, session, larkDraftChange{DraftID: draft.ID, ExpectedRevision: input.ExpectedRevision, Field: larkFieldKnowledge, Values: input.Values})
	case "task_draft_text", "task_draft_inputs":
		next, update, err = drafts.applyForm(ctx, principal, session, input)
	case "task_draft_run":
		next, err = drafts.Confirm(ctx, principal, session, draft.ID, input.ExpectedRevision)
	case "task_draft_back":
		next, err = drafts.Withdraw(principal, session, draft.ID, input.ExpectedRevision)
	case "task_draft_confirm":
		var accepted bool
		next, accepted, err = drafts.Accept(principal, session, draft.ID, input.ExpectedRevision)
		if err == nil {
			result := withDraftCards(reply(next, ""), drafts.cardView(ctx, principal, next, card))
			if accepted {
				result.Operation = larkDraftOperation(*next.TaskDraft)
			}
			return result, nil
		}
	case "task_draft_discard":
		next, err = drafts.Discard(principal, session, draft.ID)
		if err == nil {
			return withDraftCards(reply(next, ""), larkDraftClosedView(*draft, imgateway.TaskDraftDiscarded, "")), nil
		}
	default:
		return botchannel.Result{}, conversation.ErrInvalid
	}
	var rejection *larkDraftRejection
	var choice *larkDraftChoiceError
	switch {
	case err == nil:
		card.Cleared, card.Notes = update.Cleared, update.Notes
	case errors.As(err, &rejection):
		next, card.Notice = session, rejection.Message
	case errors.As(err, &choice):
		next, card.Notice = session, "所选"+choice.Field.label()+"已不在可选范围内，候选已刷新，请重新选择。"
	case errors.Is(err, errLarkDraftStale):
		next, card.Notice = session, fmt.Sprintf("草稿已更新到修订 %d，卡片已刷新为最新内容，请核对后重新操作。", draft.Revision)
	case errors.Is(err, errLarkDraftUnconfirmed):
		next, card.Notice = session, "当前修订尚未确认或确认已失效，请点击「创建并执行」重新查看确认摘要。"
	case errors.Is(err, errLarkDraftCreating):
		next, card.Notice = session, larkDraftCreatingText
	case errors.Is(err, errLarkDraftRejected):
		next, card.Notice = session, larkDraftRejectedText
	default:
		return backend.draftFailure(session, err)
	}
	return withDraftCards(reply(next, ""), drafts.cardView(ctx, principal, next, card)), nil
}

func withDraftCards(result botchannel.Result, views ...imgateway.TaskDraftView) botchannel.Result {
	result.TaskDrafts = append(result.TaskDrafts, views...)
	return result
}

// applyForm 把一次表单提交的全部字段交给 ApplyAll：以卡片修订号做 CAS，全部成功才生效，修订号只加一。
func (drafts *larkTaskDrafts) applyForm(ctx context.Context, principal iam.Principal, session botchannel.Session, input botchannel.ControlInput) (botchannel.Session, larkDraftUpdate, error) {
	changes, err := larkDraftFormChanges(*session.TaskDraft, input.Action, input.Field, input.Inputs)
	if err != nil {
		return session, larkDraftUpdate{}, err
	}
	return drafts.ApplyAll(ctx, principal, session, session.TaskDraft.ID, input.ExpectedRevision, changes)
}

// larkDraftFormChanges 把表单原值映射为字段修改。fields 列出卡片表单的全部可编辑键，
// 缺席的键表示清空；任务名在草稿尚无任务名时留空视为不修改。Flow 参数键是参数序号。
func larkDraftFormChanges(draft botchannel.TaskDraft, action, fields string, inputs map[string]string) ([]larkDraftChange, error) {
	var changes []larkDraftChange
	for _, key := range strings.Split(fields, ",") {
		value := inputs[key]
		switch {
		case action == "task_draft_text" && key == "title":
			if strings.TrimSpace(value) == "" && strings.TrimSpace(draft.Title) == "" {
				continue
			}
			changes = append(changes, larkDraftChange{Field: larkFieldTitle, Values: []string{value}})
		case action == "task_draft_text" && key == "requirement":
			changes = append(changes, larkDraftChange{Field: larkFieldRequirement, Values: []string{value}})
		case action == "task_draft_inputs" && strings.HasPrefix(key, "param_"):
			index, err := strconv.Atoi(strings.TrimPrefix(key, "param_"))
			if err != nil || index < 0 || index >= len(draft.FlowInputSpecs) || draft.FlowInputSpecs[index].Name == larkDraftRepositoryInput {
				return nil, rejectDraft("Flow 参数表单已过期，请刷新卡片后重新填写。")
			}
			changes = append(changes, larkDraftChange{Field: larkFieldInput, Name: draft.FlowInputSpecs[index].Name, Values: []string{value}})
		default:
			return nil, rejectDraft("表单字段无效，请刷新卡片后重新填写。")
		}
	}
	return changes, nil
}

// ValidateTaskDraftAction 在表单回调入队前用草稿服务的同一组文本规则试算；拒绝时返回可展示提示，
// 卡片与已填内容保持不变。修订号已过期时放行，由执行阶段刷新卡片。
func (backend *larkPlatformBackend) ValidateTaskDraftAction(session botchannel.Session, action imgateway.CardAction) error {
	draft, control := session.TaskDraft, action.Control
	if control == nil || !larkDraftActive(session) || draft.ID != control.DraftID || draft.Revision != control.Revision {
		return nil
	}
	changes, err := larkDraftFormChanges(*draft, action.Action, control.Field, control.Inputs)
	probe := draft.Clone()
	for _, change := range changes {
		if err != nil {
			break
		}
		err = setDraftText(probe, change)
	}
	var rejection *larkDraftRejection
	if errors.As(err, &rejection) {
		return &imgateway.ActionRejection{Message: rejection.Message}
	}
	if err != nil {
		return imgateway.ErrInvalid
	}
	return nil
}

// AdvanceOperation 推进确认后登记的 Task 创建，由渠道的持久操作任务反复调用直到收束：
//   - 草稿仍在创建修订 r → Submit(同一幂等键)：成功收口为“已创建 Task”；业务拒绝转为可返回修改的
//     失败态并附 Console 指引；依赖故障原样返回，渠道退避重试，重启后同样按幂等键得到同一 TaskID。
//   - 草稿已提交、被替换或不再创建中 → 原样返回会话，不调用 Create。
func (backend *larkPlatformBackend) AdvanceOperation(ctx context.Context, actor botchannel.Actor, session botchannel.Session, operation botchannel.Execution) (botchannel.Result, error) {
	if operation.Kind == automationRunOperation {
		return backend.advanceAutomationRun(ctx, actor, session, operation)
	}
	if operation.Kind == botchannel.AssistantConfirmationOperation || operation.Kind == botchannel.AssistantReportOperation {
		return backend.advanceAssistantConfirmation(ctx, actor, session, operation)
	}
	if operation.Kind != larkDraftCreateOperation {
		return backend.advanceOtherOperation(ctx, actor, session, operation)
	}
	drafts := backend.operationDrafts()
	principal, err := backend.authorize(ctx, actor, session)
	if err != nil {
		return botchannel.Result{}, err
	}
	draft := session.TaskDraft
	if draft == nil || draft.ID != operation.ID || !larkDraftCreating(*draft) {
		return reply(session, ""), nil
	}
	if _, ok := backend.taskDrafts(); !ok {
		return backend.AbandonOperation(session, operation), nil
	}
	revision := draft.Creation.Revision
	next, _, err := drafts.Submit(ctx, principal, session, draft.ID, revision)
	var rejection *larkDraftRejection
	switch {
	case err == nil:
		return withDraftCards(reply(next, ""), larkDraftSubmittedView(next)), nil
	case errors.As(err, &rejection):
		next = drafts.Reject(session, draft.ID, revision, rejection.Message)
	case errors.Is(err, errLarkDraftForbidden), errors.Is(err, botchannel.ErrUnauthorized):
		return botchannel.Result{}, errors.Join(botchannel.ErrUnauthorized, err)
	case errors.Is(err, errLarkDraftUnconfirmed), errors.Is(err, errLarkDraftMissing), errors.Is(err, errLarkDraftSubmitted):
		next = drafts.Reject(session, draft.ID, revision, "草稿状态已变化，本次创建未执行，请返回修改后重新确认。")
	default:
		return botchannel.Result{}, err
	}
	return withDraftCards(reply(next, ""), drafts.cardView(ctx, principal, next, larkDraftCard{})), nil
}

// ExpireOperation 由渠道在每条重试路径上调用（含身份无法解析时），见 larkTaskDrafts.expireOperation。
func (backend *larkPlatformBackend) ExpireOperation(session botchannel.Session, operation botchannel.Execution) (botchannel.Result, bool) {
	if operation.Kind == automationRunOperation {
		if backend.Now().Sub(operation.StartedAt) < 24*time.Hour {
			return botchannel.Result{}, false
		}
		return reply(session, "流程请求受理超时，请在 Console 核对运行记录。"), true
	}
	if operation.Kind == botchannel.AssistantConfirmationOperation || operation.Kind == botchannel.AssistantReportOperation {
		return backend.expireAssistantConfirmation(session, operation)
	}
	if operation.Kind == botchannel.AgentRunRefreshOperation {
		return backend.expireAgentRunRefresh(session, operation)
	}
	return backend.operationDrafts().expireOperation(session, operation)
}

// operationDrafts 返回只用于收束状态的草稿服务；未启用草稿依赖时也能读取时钟。
func (backend *larkPlatformBackend) operationDrafts() *larkTaskDrafts {
	if drafts, ok := backend.taskDrafts(); ok {
		return drafts
	}
	drafts := &larkTaskDrafts{now: backend.Now}
	if drafts.now == nil {
		drafts.now = func() time.Time { return time.Now().UTC() }
	}
	return drafts
}

// expireOperation 在任一重试路径上且创建已等待超过 larkDraftCreateTimeout 时，把草稿收束为“结果未确认”，
// 使操作任务结束而不是无限重试；未超时返回 false，由渠道继续退避重试。不调用 Create、不读取候选，
// 卡片只含草稿自身的摘要与 Console 指引，因此身份无法解析时也不会透露新的 Task 信息。
func (drafts *larkTaskDrafts) expireOperation(session botchannel.Session, operation botchannel.Execution) (botchannel.Result, bool) {
	draft := session.TaskDraft
	if operation.Kind != larkDraftCreateOperation || draft == nil || draft.ID != operation.ID || !larkDraftCreating(*draft) || !drafts.createExpired(*draft) {
		return botchannel.Result{}, false
	}
	next := drafts.TimeOut(session, draft.ID, draft.Creation.Revision)
	return withDraftCards(reply(next, ""), drafts.cardView(context.Background(), iam.Principal{}, next, larkDraftCard{})), true
}

// AbandonOperation 在操作者身份已撤销时释放创建中的草稿：不调用 Create，只把草稿转为失败态并提示核对。
// 运行卡刷新被放弃时卡片保持上一次内容，不改写会话。
func (backend *larkPlatformBackend) AbandonOperation(session botchannel.Session, operation botchannel.Execution) botchannel.Result {
	if operation.Kind == botchannel.AssistantConfirmationOperation || operation.Kind == botchannel.AssistantReportOperation {
		return backend.abandonAssistantConfirmation(session, operation)
	}
	if operation.Kind == botchannel.AgentRunRefreshOperation {
		return botchannel.Result{Session: session, KeepSession: true}
	}
	draft := session.TaskDraft
	if operation.Kind != larkDraftCreateOperation || draft == nil || draft.ID != operation.ID || !larkDraftCreating(*draft) {
		return reply(session, "")
	}
	drafts := backend.operationDrafts()
	next := drafts.Reject(session, draft.ID, draft.Creation.Revision, "无法确认你的账号或 Workspace 权限，Task 可能未创建。请在 SkyMythos 控制台检查权限与 Task 列表后再返回修改。")
	return withDraftCards(reply(next, ""), drafts.cardView(context.Background(), iam.Principal{}, next, larkDraftCard{}))
}
