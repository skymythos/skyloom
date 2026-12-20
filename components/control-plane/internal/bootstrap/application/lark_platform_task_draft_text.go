package application

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

const larkDraftCandidateLimit = 20

// larkDraftActive 表示会话正在编辑尚未提交的 Task 草稿；普通消息此时覆盖需求描述。
func larkDraftActive(session botchannel.Session) bool {
	return session.Mode == larkModeFusionTask && session.TargetID == "" && session.TaskDraft != nil && session.TaskDraft.SubmittedTaskID == ""
}

func (backend *larkPlatformBackend) taskDrafts() (*larkTaskDrafts, bool) {
	if backend.TaskCatalog == nil || backend.TaskCreator == nil {
		return nil, false
	}
	now := backend.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &larkTaskDrafts{catalog: backend.TaskCatalog, creator: backend.TaskCreator, now: now, newID: uuid.NewString}, true
}

func (backend *larkPlatformBackend) openTaskDraft(ctx context.Context, session botchannel.Session, principal iam.Principal) (botchannel.Result, error) {
	drafts, ok := backend.taskDrafts()
	if !ok {
		return reply(session, "当前部署未启用飞书 Task 草稿，请在 Console 创建 Task。"), nil
	}
	next, opened, err := drafts.Open(ctx, principal, session)
	if err != nil {
		return backend.draftFailure(session, err)
	}
	text := fmt.Sprintf("已新建 Task 草稿，请在草稿卡中填写（修订 %d）。", next.TaskDraft.Revision)
	if opened.Resumed {
		text = fmt.Sprintf("已恢复未提交的 Task 草稿，详情见草稿卡（修订 %d）。", next.TaskDraft.Revision)
	}
	return withDraftCards(reply(next, text), drafts.cardView(ctx, principal, next, larkDraftCard{Notes: opened.Notes})), nil
}

// draftCommand 处理 /draft [字段] [值]。args 为未去空白的原始参数，使 input 可用 "" 清空取值。
func (backend *larkPlatformBackend) draftCommand(ctx context.Context, session botchannel.Session, principal iam.Principal, args []string) (botchannel.Result, error) {
	drafts, ok := backend.taskDrafts()
	if !ok {
		return reply(session, "当前部署未启用飞书 Task 草稿，请在 Console 创建 Task。"), nil
	}
	if !larkDraftActive(session) {
		if session.TaskDraft != nil && session.TaskDraft.SubmittedTaskID == "" {
			return reply(session, "你有一份未提交的 Task 草稿，使用 /task new 恢复编辑。"), nil
		}
		return reply(session, "当前没有正在编辑的 Task 草稿，使用 /task new 新建。"), nil
	}
	draft := *session.TaskDraft
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return reply(session, larkDraftCardBrief(draft)), nil
	}
	field := larkDraftField(strings.ToLower(strings.TrimSpace(args[0])))
	values := args[1:]
	change := larkDraftChange{DraftID: draft.ID, ExpectedRevision: draft.Revision, Field: field}
	switch field {
	case larkFieldTitle, larkFieldRequirement:
		if len(trimArgs(values)) == 0 {
			return reply(session, larkDraftTextUsage(field, draft)), nil
		}
		change.Values = []string{strings.Join(trimArgs(values), " ")}
	case larkFieldInput:
		if len(values) == 0 {
			return reply(session, larkDraftInputUsage(draft)), nil
		}
		if len(values) < 2 {
			return reply(session, "用法：/draft input <参数名> <值>；使用 /draft input <参数名> \"\" 清空。"), nil
		}
		change.Name, change.Values = values[0], values[1:2]
	case larkFieldKnowledge:
		if len(trimArgs(values)) == 0 {
			return backend.listDraftCandidates(ctx, drafts, session, principal, field, "")
		}
		for _, value := range trimArgs(values) {
			change.Values = append(change.Values, strings.Split(value, ",")...)
		}
	case larkFieldGit, larkFieldRepository, larkFieldBranch, larkFieldFlow, larkFieldVersion, larkFieldModel:
		values = trimArgs(values)
		if len(values) == 0 {
			return backend.listDraftCandidates(ctx, drafts, session, principal, field, "")
		}
		if len(values) > 1 {
			return reply(session, "该字段只接受一个值；含空格的值请用引号包裹。"), nil
		}
		change.Values = values
	default:
		return reply(session, "未知草稿字段。可用字段：title、kb、git、repo、branch、flow、version、input、model；需求描述请直接发送普通消息。"), nil
	}
	next, update, err := drafts.Apply(ctx, principal, session, change)
	var choice *larkDraftChoiceError
	if errors.As(err, &choice) {
		return backend.listDraftCandidates(ctx, drafts, session, principal, choice.Field, choice.Input)
	}
	if err != nil {
		return backend.draftFailure(session, err)
	}
	return drafts.updatedCard(ctx, principal, next, field.label(), update), nil
}

func (backend *larkPlatformBackend) setDraftRequirement(ctx context.Context, session botchannel.Session, principal iam.Principal, text string) (botchannel.Result, error) {
	drafts, ok := backend.taskDrafts()
	if !ok {
		return reply(session, "当前部署未启用飞书 Task 草稿，请在 Console 创建 Task。"), nil
	}
	draft := session.TaskDraft
	next, update, err := drafts.Apply(ctx, principal, session, larkDraftChange{DraftID: draft.ID, ExpectedRevision: draft.Revision, Field: larkFieldRequirement, Values: []string{text}})
	if err != nil {
		return backend.draftFailure(session, err)
	}
	return drafts.updatedCard(ctx, principal, next, larkFieldRequirement.label(), update), nil
}

// updatedCard 返回字段修改后的简短文字与刷新后的草稿卡；级联清空与默认值说明同时写在卡片上。
func (drafts *larkTaskDrafts) updatedCard(ctx context.Context, principal iam.Principal, session botchannel.Session, label string, update larkDraftUpdate) botchannel.Result {
	draft := *session.TaskDraft
	text := fmt.Sprintf("%s未变化（修订 %d）。", label, draft.Revision)
	if update.Changed {
		text = fmt.Sprintf("已更新%s，草稿卡已刷新（修订 %d）。", label, draft.Revision)
	}
	if len(update.Cleared) > 0 {
		text += "已清空：" + strings.Join(update.Cleared, "、") + "。"
	}
	return withDraftCards(reply(session, text), drafts.cardView(ctx, principal, session, larkDraftCard{Cleared: update.Cleared, Notes: update.Notes}))
}

// runTaskDraft 处理草稿状态或刚提交草稿后的 /run；handled=false 时交回已有 Task 的 /run 语义。
func (backend *larkPlatformBackend) runTaskDraft(ctx context.Context, session botchannel.Session, principal iam.Principal, args []string) (botchannel.Result, bool, error) {
	confirming := len(args) > 0 && strings.EqualFold(args[0], "confirm")
	submitted := session.TaskDraft != nil && session.TaskDraft.SubmittedTaskID != "" && session.TaskDraft.SubmittedTaskID == session.TargetID
	if !larkDraftActive(session) && !(confirming && submitted) {
		return botchannel.Result{}, false, nil
	}
	drafts, ok := backend.taskDrafts()
	if !ok {
		return reply(session, "当前部署未启用飞书 Task 草稿，请在 Console 创建 Task。"), true, nil
	}
	draft := *session.TaskDraft
	if len(args) == 0 {
		next, err := drafts.Confirm(ctx, principal, session, draft.ID, draft.Revision)
		if err != nil {
			result, failure := backend.draftFailure(session, err)
			return result, true, failure
		}
		return reply(next, fmt.Sprintf("请在草稿卡中核对确认摘要并点击「确认创建」，也可发送 /run confirm %d。", draft.Revision)), true, nil
	}
	revision, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(strings.Join(args[1:], "")), "r"), 10, 64)
	if !confirming || len(args) != 2 || err != nil {
		return reply(session, "用法：/run 查看确认摘要；/run confirm <修订号> 确认创建。"), true, nil
	}
	next, accepted, err := drafts.Accept(principal, session, draft.ID, revision)
	if err != nil {
		result, failure := backend.draftFailure(session, err)
		return result, true, failure
	}
	if next.TaskDraft.SubmittedTaskID != "" {
		return reply(next, "该草稿已创建 Task "+next.TaskDraft.SubmittedTaskID+"。使用 /status 查看进度，/result 查看结果。"), true, nil
	}
	result := reply(next, fmt.Sprintf("已确认创建（修订 %d），Task 正在后台创建，结果会更新在草稿卡中。", revision))
	if accepted {
		result.Operation = larkDraftOperation(*next.TaskDraft)
	}
	return result, true, nil
}

func (backend *larkPlatformBackend) discardTaskDraft(session botchannel.Session, principal iam.Principal) (botchannel.Result, error) {
	drafts, ok := backend.taskDrafts()
	if !ok {
		session.TaskDraft = nil
		return reply(session, "已丢弃 Task 草稿。"), nil
	}
	next, err := drafts.Discard(principal, session, session.TaskDraft.ID)
	if err != nil {
		return backend.draftFailure(session, err)
	}
	return reply(next, "已丢弃 Task 草稿。使用 /task new 重新新建，或 /task 选择已有 Task。"), nil
}

func (backend *larkPlatformBackend) listDraftCandidates(ctx context.Context, drafts *larkTaskDrafts, session botchannel.Session, principal iam.Principal, field larkDraftField, keyword string) (botchannel.Result, error) {
	candidates, err := drafts.Candidates(ctx, principal, session, session.TaskDraft.ID, field, keyword)
	if err != nil {
		return backend.draftFailure(session, err)
	}
	var lines []string
	if strings.TrimSpace(keyword) != "" {
		lines = append(lines, fmt.Sprintf("没有唯一匹配“%s”的%s。", keyword, field.label()))
	}
	if len(candidates.Options) == 0 && strings.TrimSpace(keyword) != "" && candidates.Total > 0 {
		all, err := drafts.Candidates(ctx, principal, session, session.TaskDraft.ID, field, "")
		if err != nil {
			return backend.draftFailure(session, err)
		}
		candidates = all
	}
	if len(candidates.Options) == 0 {
		lines = append(lines, "当前没有可选的"+field.label()+"。")
		if candidates.Notice != "" {
			lines = append(lines, candidates.Notice)
		}
		return reply(session, strings.Join(lines, "\n")), nil
	}
	shown := candidates.Options
	heading := fmt.Sprintf("可选%s（共 %d 个）：", field.label(), len(shown))
	if len(shown) > larkDraftCandidateLimit {
		heading = fmt.Sprintf("可选%s（匹配 %d 个，显示前 %d 个；可附加关键词过滤）：", field.label(), len(shown), larkDraftCandidateLimit)
		shown = shown[:larkDraftCandidateLimit]
	}
	lines = append(lines, heading)
	allBlocked := true
	for _, option := range shown {
		line := "- " + option.Label
		if option.Value != option.Label {
			line += " — " + option.Value
		}
		if option.Blocked != "" {
			line += "（需先在 Console 配置）"
		}
		allBlocked = allBlocked && option.Blocked != ""
		lines = append(lines, line)
	}
	if allBlocked && candidates.Notice != "" {
		lines = append(lines, candidates.Notice)
	}
	usage := "使用 /draft " + string(field) + " <值> 选择；输入部分名称可过滤候选。"
	if field == larkFieldKnowledge {
		usage = "使用 /draft kb <ID1,ID2> 选择（覆盖原选择），/draft kb none 清空。"
	}
	return reply(session, strings.Join(append(lines, usage), "\n")), nil
}

// draftFailure 把草稿服务错误转为回复；依赖故障原样返回交由渠道重试，原始错误不进入回复。
func (backend *larkPlatformBackend) draftFailure(session botchannel.Session, err error) (botchannel.Result, error) {
	var rejection *larkDraftRejection
	switch {
	case errors.As(err, &rejection):
		return reply(session, rejection.Message), nil
	case errors.Is(err, errLarkDraftForbidden):
		return botchannel.Result{}, errors.Join(botchannel.ErrUnauthorized, conversation.ErrForbidden)
	case errors.Is(err, errLarkDraftMissing):
		return reply(session, "当前没有 Task 草稿，使用 /task new 新建。"), nil
	case errors.Is(err, errLarkDraftSubmitted):
		return reply(session, "该草稿已提交为 Task "+session.TaskDraft.SubmittedTaskID+"，不能再修改或以其他修订号提交；使用 /task new 新建草稿。"), nil
	case errors.Is(err, errLarkDraftStale):
		return reply(session, fmt.Sprintf("草稿已更新到修订 %d，旧的确认已失效。请发送 /run 查看最新确认摘要。", session.TaskDraft.Revision)), nil
	case errors.Is(err, errLarkDraftUnconfirmed):
		return reply(session, "当前修订尚未确认，或确认后草稿已被修改。请先发送 /run 查看确认摘要。"), nil
	case errors.Is(err, errLarkDraftCreating):
		return reply(session, larkDraftCreatingText), nil
	case errors.Is(err, errLarkDraftRejected):
		return reply(session, larkDraftRejectedText), nil
	}
	return botchannel.Result{}, err
}

const (
	larkDraftCreatingText = "Task 正在创建中，草稿暂不能修改或丢弃；创建完成或失败后草稿卡会自动更新。"
	larkDraftRejectedText = "上次创建已被拒绝，同一修订不能直接重新确认。请按草稿卡中的原因处理，点击「返回修改」或修改字段后再创建。"
)

// larkDraftCardBrief 是草稿卡已随回复刷新时的一句话状态，详情以卡片为准。
func larkDraftCardBrief(draft botchannel.TaskDraft) string {
	switch larkDraftCreationState(draft) {
	case botchannel.TaskDraftCreating:
		return fmt.Sprintf("Task 正在创建中（修订 %d），结果会更新在草稿卡中。", draft.Creation.Revision)
	case botchannel.TaskDraftTimedOut:
		return fmt.Sprintf("Task 创建结果未确认（修订 %d），请先在 Console 核对，再在草稿卡中重新确认或返回修改。", draft.Creation.Revision)
	case botchannel.TaskDraftRejected:
		return fmt.Sprintf("Task 创建未成功（修订 %d），原因与操作见草稿卡。", draft.Creation.Revision)
	}
	checks := larkDraftChecklist(draft)
	return fmt.Sprintf("草稿详情见草稿卡（修订 %d，已完成 %d/%d）。", draft.Revision, len(checks)-len(larkDraftMissing(draft)), len(checks))
}

func larkDraftTextUsage(field larkDraftField, draft botchannel.TaskDraft) string {
	if field == larkFieldRequirement {
		return "当前需求描述：" + larkDraftPreview(draft.Requirement) + "\n直接发送普通消息即可覆盖需求描述。"
	}
	return "当前任务名：" + emptyAs(draft.Title, "未填写") + "\n用法：/draft title <任务名>；含空格时可用引号包裹。"
}

func larkDraftInputUsage(draft botchannel.TaskDraft) string {
	if len(draft.FlowInputSpecs) == 0 {
		return "所选 Flow 版本没有需要填写的参数。"
	}
	return "Flow 参数：\n" + strings.Join(larkDraftInputLines(draft), "\n") + "\n用法：/draft input <参数名> <值>；使用 \"\" 清空。"
}

func larkDraftFieldLines(draft botchannel.TaskDraft) []string {
	knowledgeBases := "无"
	if len(draft.KnowledgeBaseIDs) > 0 {
		knowledgeBases = fmt.Sprintf("%d 个（%s）", len(draft.KnowledgeBaseIDs), strings.Join(draft.KnowledgeBaseIDs, "、"))
	}
	flow := emptyAs(draft.FlowID, "未选择")
	if draft.FlowID == larkDraftIntelligentFlow {
		flow = "智能编排"
	} else if draft.FlowID != "" {
		flow += " · v" + draft.FlowVersion
	}
	model := "未选择"
	if draft.ModelRef != nil {
		model = draft.ModelRef.Model + " · " + draft.ModelRef.GatewayID
	}
	lines := []string{
		"任务名：" + emptyAs(draft.Title, "未填写"),
		"需求描述：" + larkDraftPreview(draft.Requirement),
		"知识库：" + knowledgeBases,
		"Git 服务：" + emptyAs(draft.GitConnectorID, "未选择"),
		"代码仓库：" + emptyAs(draft.RepositoryName, "未选择"),
		"基础分支：" + emptyAs(draft.BaseBranch, "未选择"),
		"Flow：" + flow,
	}
	if len(draft.FlowInputSpecs) > 0 {
		lines = append(lines, "Flow 参数：")
		lines = append(lines, larkDraftInputLines(draft)...)
	}
	return append(lines, "模型："+model, "执行目标：沙盒池")
}

func larkDraftInputLines(draft botchannel.TaskDraft) []string {
	lines := make([]string, 0, len(draft.FlowInputSpecs))
	for _, spec := range draft.FlowInputSpecs {
		requirement := "可选"
		if spec.Required {
			requirement = "必填"
		}
		value := emptyAs(draft.FlowInputs[spec.Name], "未填写")
		if spec.Name == larkDraftRepositoryInput {
			value = "随代码仓库自动填入"
		}
		lines = append(lines, fmt.Sprintf("- %s（%s，%s）：%s", spec.Name, spec.Type, requirement, value))
	}
	return lines
}

func larkDraftPreview(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "未填写"
	}
	count := utf8.RuneCountInString(value)
	if count <= 80 {
		return strings.ReplaceAll(value, "\n", " ")
	}
	return strings.ReplaceAll(string([]rune(value)[:80]), "\n", " ") + fmt.Sprintf("…（共 %d 字）", count)
}
