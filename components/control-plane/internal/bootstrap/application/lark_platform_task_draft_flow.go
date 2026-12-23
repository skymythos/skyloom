package application

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func (drafts *larkTaskDrafts) Accept(principal iam.Principal, session botchannel.Session, draftID string, revision uint64) (botchannel.Session, bool, error) {
	draft, err := drafts.owned(principal, session, draftID)
	if err != nil {
		return session, false, err
	}
	alreadyAccepted, err := validateDraftAccept(*draft, revision)
	if err != nil || alreadyAccepted {
		return session, false, err
	}
	next := draft.Clone()
	next.Creation = &botchannel.TaskDraftCreation{Revision: revision, IdempotencyKey: larkDraftIdempotencyKey(draft.ID, revision), State: botchannel.TaskDraftCreating, AcceptedAt: drafts.now()}
	session.TaskDraft = next
	return session, true, nil
}

func validateDraftAccept(draft botchannel.TaskDraft, revision uint64) (bool, error) {
	if draft.SubmittedTaskID != "" {
		if draft.SubmittedRevision == revision {
			return true, nil
		}
		return false, errLarkDraftSubmitted
	}
	if larkDraftCreating(draft) {
		if draft.Creation.Revision == revision {
			return true, nil
		}
		return false, errLarkDraftCreating
	}
	switch {
	case draft.Revision != revision:
		return false, errLarkDraftStale
	case larkDraftCreationState(draft) == botchannel.TaskDraftRejected:
		return false, errLarkDraftRejected
	case draft.PendingConfirmRevision != revision:
		return false, errLarkDraftUnconfirmed
	}
	if missing := larkDraftMissing(draft); len(missing) > 0 {
		return false, rejectDraft("草稿尚未完成，缺少：%s。", strings.Join(missing, "、"))
	}
	return false, nil
}

// Submit 按已接受的创建调用 Create，成功后记录 TaskID；会话仍停留在该草稿时切到新 Task，
// 用户已切换到其他模式或 Task 时不改写其路由。
//
// 输入 → 输出：
//   - 修订 r 正在创建 → Create(Creation.IdempotencyKey) → 已提交的新 Session。
//   - 修订 r 已提交 → 返回原 TaskID 与原 Session，不再调用 Create。
//   - 已以其他修订号提交 → errLarkDraftSubmitted；没有修订 r 的创建 → errLarkDraftUnconfirmed。
//   - Create 失败 → 已知业务拒绝转为 *larkDraftRejection，其余原样返回；两者都不改变 Session，
//     重试沿用同一幂等键，因此超时或重启恢复都得到同一 TaskID。
func (drafts *larkTaskDrafts) Submit(ctx context.Context, principal iam.Principal, session botchannel.Session, draftID string, revision uint64) (botchannel.Session, string, error) {
	draft, err := drafts.owned(principal, session, draftID)
	if err != nil {
		return session, "", err
	}
	if draft.SubmittedTaskID != "" {
		if draft.SubmittedRevision == revision {
			return session, draft.SubmittedTaskID, nil
		}
		return session, "", errLarkDraftSubmitted
	}
	if !larkDraftCreating(*draft) || draft.Creation.Revision != revision || draft.Revision != revision {
		return session, "", errLarkDraftUnconfirmed
	}
	request := larkDraftCreateRequest(principal, *draft)
	request.IdempotencyKey = draft.Creation.IdempotencyKey
	taskID, err := drafts.creator.Create(iam.WithPrincipal(ctx, principal), request)
	if err != nil {
		return session, "", larkTaskCreationError(err)
	}
	next := draft.Clone()
	next.PendingConfirmRevision, next.Creation, next.SubmittedRevision, next.SubmittedTaskID, next.UpdatedAt = 0, nil, revision, taskID, drafts.now()
	session.TaskDraft = next
	if session.Mode != larkModeFusionTask || session.TargetID != "" {
		return session, taskID, nil
	}
	session.TargetID, session.ConversationID = taskID, ""
	session.ProjectID, session.RuntimeID, session.MachineID, session.EnvironmentID = "", "", "", ""
	session.History, session.Skills, session.ModelRef = nil, nil, nil
	session.LastExecution = &botchannel.Execution{Kind: "task", ID: taskID, WorkspaceID: next.WorkspaceID, StartedAt: drafts.now()}
	return session, taskID, nil
}

// Reject 把修订 r 的创建收束为被明确拒绝：草稿解除只读，notice 是可展示的 Console 指引。
// 草稿已不在创建修订 r 时原样返回。
func (drafts *larkTaskDrafts) Reject(session botchannel.Session, draftID string, revision uint64, notice string) botchannel.Session {
	draft := session.TaskDraft
	if draft == nil || draft.ID != draftID || !larkDraftCreating(*draft) || draft.Creation.Revision != revision {
		return session
	}
	next := draft.Clone()
	next.PendingConfirmRevision = 0
	next.Creation.State, next.Creation.Notice = botchannel.TaskDraftRejected, notice
	next.UpdatedAt = drafts.now()
	session.TaskDraft = next
	return session
}

// TimeOut 把等待超过 larkDraftCreateTimeout 的修订 r 创建收束为“结果未确认”：解除只读，
// 保留待确认修订号与幂等键，使同一修订号可重新确认。草稿已不在创建修订 r 时原样返回。
func (drafts *larkTaskDrafts) TimeOut(session botchannel.Session, draftID string, revision uint64) botchannel.Session {
	draft := session.TaskDraft
	if draft == nil || draft.ID != draftID || !larkDraftCreating(*draft) || draft.Creation.Revision != revision {
		return session
	}
	next := draft.Clone()
	next.PendingConfirmRevision = revision
	next.Creation.State, next.Creation.Notice = botchannel.TaskDraftTimedOut, larkDraftTimedOutNotice
	next.UpdatedAt = drafts.now()
	session.TaskDraft = next
	return session
}

// createExpired 表示创建自受理起已等待超过上限。
func (drafts *larkTaskDrafts) createExpired(draft botchannel.TaskDraft) bool {
	return draft.Creation != nil && !drafts.now().Before(draft.Creation.AcceptedAt.Add(larkDraftCreateTimeout))
}

const larkDraftTimedOutNotice = "30 分钟内未能确认 Task 是否已创建。请先在 SkyMythos 控制台的 Task 列表核对：未创建时可点「重新确认创建」，沿用同一幂等键，若实际已创建会返回同一 Task；返回修改后再创建将视为新的 Task。"

// Withdraw 撤回待确认状态、被拒绝或超时未确认的创建以返回编辑，修订号不变；之后需重新 Confirm 才能提交。
func (drafts *larkTaskDrafts) Withdraw(principal iam.Principal, session botchannel.Session, draftID string, expected uint64) (botchannel.Session, error) {
	draft, err := drafts.editable(principal, session, draftID, expected)
	if err != nil {
		return session, err
	}
	draft.PendingConfirmRevision, draft.Creation = 0, nil
	session.TaskDraft = draft
	return session, nil
}

// Discard 丢弃草稿，不影响已创建的 Task 或会话模式；创建进行中不能丢弃。
func (drafts *larkTaskDrafts) Discard(principal iam.Principal, session botchannel.Session, draftID string) (botchannel.Session, error) {
	draft, err := drafts.owned(principal, session, draftID)
	if err != nil {
		return session, err
	}
	if larkDraftCreating(*draft) {
		return session, errLarkDraftCreating
	}
	session.TaskDraft = nil
	return session, nil
}

// larkDraftCreating 表示确认已被接受且创建尚未收束，此时草稿只读。
func larkDraftCreating(draft botchannel.TaskDraft) bool {
	return larkDraftCreationState(draft) == botchannel.TaskDraftCreating
}

// larkDraftCreationState 返回已受理创建的状态；没有创建时为空。
func larkDraftCreationState(draft botchannel.TaskDraft) string {
	if draft.Creation == nil {
		return ""
	}
	return draft.Creation.State
}

func larkDraftIdempotencyKey(draftID string, revision uint64) string {
	return fmt.Sprintf("lark-draft-%s-r%d", draftID, revision)
}

func (drafts *larkTaskDrafts) owned(principal iam.Principal, session botchannel.Session, draftID string) (*botchannel.TaskDraft, error) {
	if session.UserID == "" || session.UserID != principal.SubjectID {
		return nil, errLarkDraftForbidden
	}
	draft := session.TaskDraft
	if draft == nil || draftID == "" || draft.ID != draftID {
		return nil, errLarkDraftMissing
	}
	if !principal.CanAccessWorkspace(draft.WorkspaceID) {
		return nil, errors.Join(botchannel.ErrUnauthorized, conversation.ErrForbidden)
	}
	return draft, nil
}

func (drafts *larkTaskDrafts) editable(principal iam.Principal, session botchannel.Session, draftID string, expected uint64) (*botchannel.TaskDraft, error) {
	draft, err := drafts.owned(principal, session, draftID)
	if err != nil {
		return nil, err
	}
	if draft.SubmittedTaskID != "" {
		return nil, errLarkDraftSubmitted
	}
	if larkDraftCreating(*draft) {
		return nil, errLarkDraftCreating
	}
	if draft.Revision != expected {
		return nil, errLarkDraftStale
	}
	return draft.Clone(), nil
}

// setDraftText 修改不依赖候选的文本字段；卡片表单入队前的校验复用同一规则。
func setDraftText(draft *botchannel.TaskDraft, change larkDraftChange) error {
	value := ""
	if len(change.Values) > 0 {
		value = strings.TrimSpace(change.Values[0])
	}
	switch change.Field {
	case larkFieldTitle:
		return setDraftTitle(draft, value)
	case larkFieldRequirement:
		return setDraftRequirement(draft, value)
	case larkFieldInput:
		return setDraftInput(draft, strings.TrimSpace(change.Name), value)
	default:
		return rejectDraft("不支持的草稿字段。")
	}
}

func setDraftTitle(draft *botchannel.TaskDraft, value string) error {
	if value == "" {
		return rejectDraft("任务名不能为空。")
	}
	draft.Title = value
	return nil
}

func setDraftRequirement(draft *botchannel.TaskDraft, value string) error {
	if utf8.RuneCountInString(value) > larkDraftRequirementLimit {
		return rejectDraft("需求描述最多 %d 个字符，本次内容未保存。", larkDraftRequirementLimit)
	}
	draft.Requirement = value
	return nil
}

func setDraftInput(draft *botchannel.TaskDraft, name, value string) error {
	if name == "" {
		return rejectDraft("用法：/draft input <参数名> <值>。")
	}
	if name == larkDraftRepositoryInput {
		return rejectDraft("repository 参数由所选代码仓库自动填入，不能手动修改。")
	}
	spec, ok := larkDraftInputSpec(*draft, name)
	if !ok {
		return rejectDraft("所选 Flow 版本没有参数 %s；未声明的参数会被拒绝。", name)
	}
	if utf8.RuneCountInString(value) > larkDraftRequirementLimit {
		return rejectDraft("参数 %s 最多 %d 个字符。", name, larkDraftRequirementLimit)
	}
	if value == "" {
		delete(draft.FlowInputs, name)
		if len(draft.FlowInputs) == 0 {
			draft.FlowInputs = nil
		}
		return nil
	}
	if err := flowregistry.ValidateInputs(map[string]flowregistry.InputDefinition{name: {Type: spec.Type}}, map[string]string{name: value}); err != nil {
		return rejectDraft("参数 %s 需要%s。", name, larkInputTypeHint(spec.Type))
	}
	if draft.FlowInputs == nil {
		draft.FlowInputs = map[string]string{}
	}
	draft.FlowInputs[name] = value
	return nil
}

func (drafts *larkTaskDrafts) setKnowledge(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, values []string) error {
	requested := normalizeKnowledgeRequests(values)
	if len(requested) > larkDraftKnowledgeLimit {
		return rejectDraft("最多选择 %d 个知识库。", larkDraftKnowledgeLimit)
	}
	selected, err := drafts.resolveKnowledgeSelection(ctx, principal, draft, requested)
	if err != nil {
		return err
	}
	draft.KnowledgeBaseIDs = selected
	return nil
}

func normalizeKnowledgeRequests(values []string) []string {
	requested := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			requested = append(requested, value)
		}
	}
	if len(requested) == 1 && requested[0] == "none" {
		return nil
	}
	return requested
}

func (drafts *larkTaskDrafts) resolveKnowledgeSelection(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, requested []string) ([]string, error) {
	if len(requested) == 0 {
		return nil, nil
	}
	options, _, err := drafts.options(ctx, principal, draft, larkFieldKnowledge)
	if err != nil {
		return nil, err
	}
	selected := make([]string, 0, len(requested))
	for _, value := range requested {
		option, err := resolveDraftOption(larkFieldKnowledge, options, value)
		if err != nil {
			return nil, err
		}
		selected = append(selected, option.Value)
	}
	selected = uniqueSorted(selected)
	if len(selected) == 0 {
		return nil, nil
	}
	return selected, nil
}

func (drafts *larkTaskDrafts) setGit(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, value string, update *larkDraftUpdate) error {
	option, err := drafts.choose(ctx, principal, draft, larkFieldGit, value)
	if err != nil || option.Value == draft.GitConnectorID {
		return err
	}
	update.Cleared = appendCleared(update.Cleared, draft.Repository, larkFieldRepository)
	update.Cleared = appendCleared(update.Cleared, draft.BaseBranch, larkFieldBranch)
	draft.GitConnectorID, draft.Repository, draft.RepositoryName, draft.BaseBranch = option.Value, "", "", ""
	return nil
}

func (drafts *larkTaskDrafts) setRepository(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, value string, update *larkDraftUpdate) error {
	if draft.GitConnectorID == "" {
		return rejectDraft("请先选择 Git 服务：/draft git。")
	}
	repositories, err := drafts.catalog.Repositories(ctx, principal, draft.GitConnectorID)
	if err != nil {
		return larkDraftSourceError(err, larkFieldRepository)
	}
	option, err := resolveDraftOption(larkFieldRepository, repositoryOptions(repositories), value)
	if err != nil || option.Value == draft.Repository {
		return err
	}
	selected, _ := findDraftRepository(repositories, option.Value)
	update.Cleared = appendCleared(update.Cleared, draft.BaseBranch, larkFieldBranch)
	draft.Repository, draft.RepositoryName, draft.BaseBranch = selected.CloneURL, selected.FullName, ""
	if _, declared := larkDraftInputSpec(*draft, larkDraftRepositoryInput); declared {
		update.Notes = append(update.Notes, "Flow 参数 repository 已随仓库更新。")
	}
	drafts.preselectDefaultBranch(ctx, principal, draft, selected.DefaultBranch, update)
	return nil
}

func findDraftRepository(repositories []larkDraftRepository, cloneURL string) (larkDraftRepository, bool) {
	for _, repository := range repositories {
		if repository.CloneURL == cloneURL {
			return repository, true
		}
	}
	return larkDraftRepository{}, false
}

func (drafts *larkTaskDrafts) preselectDefaultBranch(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, defaultBranch string, update *larkDraftUpdate) {
	if defaultBranch == "" {
		return
	}
	branches, branchErr := drafts.catalog.Branches(ctx, principal, draft.GitConnectorID, draft.RepositoryName)
	if branchErr != nil {
		update.Notes = append(update.Notes, "暂时无法读取分支列表，请使用 /draft branch 选择基础分支。")
		return
	}
	for _, branch := range branches {
		if branch != defaultBranch {
			continue
		}
		draft.BaseBranch = branch
		update.Notes = append(update.Notes, "已默认选中基础分支 "+branch+"。")
		return
	}
}

func (drafts *larkTaskDrafts) setBranch(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, value string) error {
	option, err := drafts.choose(ctx, principal, draft, larkFieldBranch, value)
	if err != nil {
		return err
	}
	draft.BaseBranch = option.Value
	return nil
}

func (drafts *larkTaskDrafts) setFlow(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, value string, update *larkDraftUpdate) error {
	flows, err := drafts.flows(ctx, principal, draft.WorkspaceID)
	if err != nil {
		return err
	}
	option, err := resolveDraftOption(larkFieldFlow, flowOptions(flows), value)
	if err != nil || option.Value == draft.FlowID {
		return err
	}
	flow, _ := findDraftFlow(flows, option.Value)
	release, _ := flow.release(flow.LatestVersion)
	if len(draft.FlowInputs) > 0 {
		update.Cleared = append(update.Cleared, larkFieldInput.label())
	}
	draft.FlowID, draft.FlowVersion, draft.FlowInputSpecs, draft.FlowInputs = flow.ID, release.Version, append([]botchannel.TaskDraftInput(nil), release.Inputs...), nil
	if flow.ID != larkDraftIntelligentFlow {
		update.Notes = append(update.Notes, "已默认选择最新版本 "+release.Version+"。")
	}
	return drafts.reselectModel(ctx, principal, draft, release, update)
}

func (drafts *larkTaskDrafts) setVersion(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, value string, update *larkDraftUpdate) error {
	if draft.FlowID == larkDraftIntelligentFlow {
		return rejectDraft("智能编排没有可选版本。")
	}
	option, err := drafts.choose(ctx, principal, draft, larkFieldVersion, strings.TrimPrefix(value, "v"))
	if err != nil || option.Value == draft.FlowVersion {
		return err
	}
	release, err := drafts.release(ctx, principal, draft.WorkspaceID, draft.FlowID, option.Value)
	if err != nil {
		return err
	}
	kept := map[string]string{}
	for name, input := range draft.FlowInputs {
		if _, declared := findDraftInput(release.Inputs, name); declared {
			kept[name] = input
			continue
		}
		update.Cleared = append(update.Cleared, "Flow 参数 "+name)
	}
	sort.Strings(update.Cleared)
	if len(kept) == 0 {
		kept = nil
	}
	draft.FlowVersion, draft.FlowInputSpecs, draft.FlowInputs = release.Version, append([]botchannel.TaskDraftInput(nil), release.Inputs...), kept
	return drafts.reselectModel(ctx, principal, draft, release, update)
}

func (drafts *larkTaskDrafts) setModel(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, value string) error {
	option, err := drafts.choose(ctx, principal, draft, larkFieldModel, value)
	if err != nil {
		return err
	}
	gatewayID, model, _ := strings.Cut(option.Value, "/")
	draft.ModelRef = &imgateway.ModelRef{GatewayID: gatewayID, Model: model}
	return nil
}

// choose 解析单选取值；候选可见但被阻止时返回其 Console 指引。
