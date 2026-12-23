package application

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const (
	larkDraftIntelligentFlow    = "intelligent"
	larkDraftIntelligentVersion = "auto"
	larkDraftRequirementLimit   = 16000
	larkDraftKnowledgeLimit     = 100
	larkDraftRepositoryInput    = "repository"

	larkDraftGitGuidance   = "请先在 SkyMythos 控制台「连接与授权」中完成该 Git 服务的个人授权后重试；Bot 不会在聊天中收集 Token。"
	larkDraftModelGuidance = "请先在 SkyMythos 控制台个人设置中配置该模型服务的个人 API Key 后重试；Bot 不会在聊天中收集密钥。"
)

// larkDraftField 是草稿可修改的字段；文本指令与卡片回调使用同一组取值。
type larkDraftField string

const (
	larkFieldTitle       larkDraftField = "title"
	larkFieldRequirement larkDraftField = "requirement"
	larkFieldKnowledge   larkDraftField = "kb"
	larkFieldGit         larkDraftField = "git"
	larkFieldRepository  larkDraftField = "repo"
	larkFieldBranch      larkDraftField = "branch"
	larkFieldFlow        larkDraftField = "flow"
	larkFieldVersion     larkDraftField = "version"
	larkFieldInput       larkDraftField = "input"
	larkFieldModel       larkDraftField = "model"
)

func (field larkDraftField) label() string {
	switch field {
	case larkFieldTitle:
		return "任务名"
	case larkFieldRequirement:
		return "需求描述"
	case larkFieldKnowledge:
		return "知识库"
	case larkFieldGit:
		return "Git 服务"
	case larkFieldRepository:
		return "代码仓库"
	case larkFieldBranch:
		return "基础分支"
	case larkFieldFlow:
		return "Flow"
	case larkFieldVersion:
		return "Flow 版本"
	case larkFieldInput:
		return "Flow 参数"
	case larkFieldModel:
		return "模型"
	}
	return string(field)
}

// larkDraftOption 是服务端重新读取的一个候选。Value 写入草稿；Aliases 只供文本输入唯一匹配。
// Blocked 非空表示候选可见但当前不能选择（例如缺少个人凭据），内容是可展示的 Console 指引。
type larkDraftOption struct {
	Value   string
	Label   string
	Aliases []string
	Blocked string
}

type larkDraftGitConnector struct {
	ID         string
	Name       string
	Authorized bool
}

type larkDraftRepository struct {
	FullName      string
	CloneURL      string
	DefaultBranch string
	Private       bool
}

type larkDraftFlow struct {
	ID            string
	Title         string
	LatestVersion string
	Releases      []larkDraftFlowRelease
}

// larkDraftFlowRelease 是一个已发布 Release 的草稿视图。Constrained=false 不限制模型协议；
// Constrained=true 只允许 ModelProtocols 中的协议，空列表表示没有兼容模型。
type larkDraftFlowRelease struct {
	Version        string
	Inputs         []botchannel.TaskDraftInput
	Constrained    bool
	ModelProtocols []string
}

func (release larkDraftFlowRelease) accepts(protocol string) bool {
	if !release.Constrained {
		return true
	}
	for _, allowed := range release.ModelProtocols {
		if allowed == protocol {
			return true
		}
	}
	return false
}

type larkDraftModel struct {
	GatewayID            string
	GatewayName          string
	Model                string
	Protocol             string
	CredentialConfigured bool
}

// larkTaskDraftCatalog 以当前 Principal 实时读取草稿候选；实现不得缓存授权结果。
// Models 只返回已通过 Workspace 模型策略的模型，CredentialConfigured 表示本人是否已配置凭据。
type larkTaskDraftCatalog interface {
	KnowledgeBases(context.Context, iam.Principal) ([]larkDraftOption, error)
	GitConnectors(context.Context, iam.Principal) ([]larkDraftGitConnector, error)
	Repositories(context.Context, iam.Principal, string) ([]larkDraftRepository, error)
	Branches(context.Context, iam.Principal, string, string) ([]string, error)
	Flows(context.Context, iam.Principal, string) ([]larkDraftFlow, error)
	Models(context.Context, iam.Principal, string) ([]larkDraftModel, error)
}

type larkTaskCreator interface {
	Create(context.Context, taskcontract.CreateRequest) (string, error)
}

var (
	errLarkDraftMissing     = errors.New("lark task draft not found")
	errLarkDraftStale       = errors.New("lark task draft revision changed")
	errLarkDraftForbidden   = errors.New("lark task draft belongs to another user")
	errLarkDraftSubmitted   = errors.New("lark task draft already submitted")
	errLarkDraftUnconfirmed = errors.New("lark task draft confirmation is not current")
	errLarkDraftCreating    = errors.New("lark task draft is being created")
	errLarkDraftRejected    = errors.New("lark task draft creation was rejected")
)

// larkDraftCreateOperation 是确认后由渠道持久推进的创建操作；Execution.ID 为草稿 ID。
const larkDraftCreateOperation = "task-draft-create"

// larkDraftCreateTimeout 是从确认被受理起等待创建结果的上限；超过后依赖故障不再重试，
// 草稿转为“结果未确认”，由用户到 Console 核对后决定是否以同一幂等键重新确认。
const larkDraftCreateTimeout = 30 * time.Minute

// larkDraftRejection 是可直接展示给用户的业务拒绝：草稿未完成、取值无效、缺凭据或无权限。
// Message 只包含草稿字段与 Console 指引，不包含原始错误或凭据。
type larkDraftRejection struct{ Message string }

func (rejection *larkDraftRejection) Error() string { return rejection.Message }

func rejectDraft(format string, args ...any) error {
	return &larkDraftRejection{Message: fmt.Sprintf(format, args...)}
}

// larkDraftChoiceError 表示取值不在服务端重新读取的候选集合中，或名称匹配到多个候选。
type larkDraftChoiceError struct {
	Field larkDraftField
	Input string
}

func (choice *larkDraftChoiceError) Error() string {
	return fmt.Sprintf("%s %q is not an available choice", choice.Field, choice.Input)
}

// larkDraftChange 是一次字段修改。卡片回调与文本指令都携带草稿 ID 和期望修订号做 CAS；
// Name 只用于 Flow 参数，Values 对知识库是完整多选集合，其余字段取第一个值。
type larkDraftChange struct {
	DraftID          string
	ExpectedRevision uint64
	Field            larkDraftField
	Name             string
	Values           []string
}

// larkDraftUpdate 描述修改结果。Cleared 是被级联清空的字段；Notes 是自动默认值等附加说明。
type larkDraftUpdate struct {
	Changed bool
	Cleared []string
	Notes   []string
}

type larkDraftCandidates struct {
	Options []larkDraftOption
	Total   int
	Notice  string
}

// larkTaskDrafts 是与传输无关的飞书 Task 草稿服务。
//
// 草稿只存在于 Bot Session，所有方法都是“旧 Session → 新 Session”的转换，
// 由渠道 Engine 与回复一起按 Session revision 原子提交；同一聊天/发送者的输入
// 已由持久队列串行化。草稿自身的 Revision 让旧卡片和旧确认失效。
// 每个选择值都按服务端重新读取的候选集合校验，不信任调用方提供的选项。
type larkTaskDrafts struct {
	catalog larkTaskDraftCatalog
	creator larkTaskCreator
	now     func() time.Time
	newID   func() string
}

// larkDraftOpened 描述 Open 的结果：是否恢复原草稿，以及自动预选说明。
type larkDraftOpened struct {
	Resumed bool
	Notes   []string
}

// Open 在当前 Workspace 进入草稿编辑并把会话切到草稿状态。
// 已有同 Workspace 且未提交的草稿时恢复，否则新建修订 1 的草稿，Flow 默认智能编排。
// 随后只为空字段预选 Git 服务与模型：新草稿的预选计入修订 1；恢复的草稿若因预选变化，
// 修订号加一并使待确认失效。切换只改会话指针，不触发任何执行。
func (drafts *larkTaskDrafts) Open(ctx context.Context, principal iam.Principal, session botchannel.Session) (botchannel.Session, larkDraftOpened, error) {
	if session.UserID == "" || session.UserID != principal.SubjectID {
		return session, larkDraftOpened{}, errLarkDraftForbidden
	}
	if session.WorkspaceID == "" {
		return session, larkDraftOpened{}, rejectDraft("请先使用 /workspace 选择 Workspace，再新建 Task 草稿。")
	}
	if !principal.CanAccessWorkspace(session.WorkspaceID) {
		return session, larkDraftOpened{}, errors.Join(botchannel.ErrUnauthorized, conversation.ErrForbidden)
	}
	current := session.TaskDraft
	opened := larkDraftOpened{Resumed: current != nil && current.SubmittedTaskID == "" && current.WorkspaceID == session.WorkspaceID}
	draft := current.Clone()
	if !opened.Resumed {
		draft = &botchannel.TaskDraft{ID: drafts.newID(), Revision: 1, WorkspaceID: session.WorkspaceID, FlowID: larkDraftIntelligentFlow, FlowVersion: larkDraftIntelligentVersion, UpdatedAt: drafts.now()}
	}
	before := draft.Clone()
	var update larkDraftUpdate
	if !larkDraftCreating(*draft) {
		drafts.preselectGit(ctx, principal, draft, &update)
		drafts.preselectModel(ctx, principal, draft, &update)
	}
	if opened.Resumed && !reflect.DeepEqual(before, draft) {
		draft.Revision++
		draft.PendingConfirmRevision, draft.Creation = 0, nil
		draft.UpdatedAt = drafts.now()
	}
	opened.Notes = update.Notes
	session.TaskDraft = draft
	session.Mode, session.TargetID, session.ConversationID = larkModeFusionTask, "", ""
	session.ProjectID, session.RuntimeID, session.MachineID, session.EnvironmentID = "", "", "", ""
	session.History, session.Skills, session.LastExecution, session.ModelRef = nil, nil, nil, nil
	return session, opened, nil
}

// Apply 按 CAS 修改一个字段，等价于只含一项的 ApplyAll。
func (drafts *larkTaskDrafts) Apply(ctx context.Context, principal iam.Principal, session botchannel.Session, change larkDraftChange) (botchannel.Session, larkDraftUpdate, error) {
	return drafts.ApplyAll(ctx, principal, session, change.DraftID, change.ExpectedRevision, []larkDraftChange{change})
}

// ApplyAll 按 CAS 原子修改多个字段：按给定顺序逐项应用到同一份工作副本，
// 每一项的级联清空与预选都基于前面各项修改后的草稿；全部成功才提交，修订号只加一。
// 修订号不符返回 errLarkDraftStale，已提交返回 errLarkDraftSubmitted，创建中返回 errLarkDraftCreating，
// 候选外取值返回 *larkDraftChoiceError；任何错误都不改变 Session。
// 结果与当前相同时不增加修订号。级联：换 Git 服务清空仓库与分支；换仓库清空分支
// （repository 参数随仓库派生）；换 Flow 或版本清空不再声明的参数与不兼容的模型，
// 模型因此为空时按预选规则重选，预选与本次修改计入同一个修订号。
// 修改会使待确认与上次被拒绝的创建一并失效。changes 中的 DraftID 与 ExpectedRevision 不参与判断。
func (drafts *larkTaskDrafts) ApplyAll(ctx context.Context, principal iam.Principal, session botchannel.Session, draftID string, expected uint64, changes []larkDraftChange) (botchannel.Session, larkDraftUpdate, error) {
	draft, err := drafts.editable(principal, session, draftID, expected)
	if err != nil {
		return session, larkDraftUpdate{}, err
	}
	before := draft.Clone()
	var update larkDraftUpdate
	for _, change := range changes {
		if err := drafts.applyField(ctx, principal, draft, change, &update); err != nil {
			return session, larkDraftUpdate{}, err
		}
	}
	if reflect.DeepEqual(before, draft) {
		return session, larkDraftUpdate{}, nil
	}
	draft.Revision++
	draft.PendingConfirmRevision, draft.Creation = 0, nil
	draft.UpdatedAt = drafts.now()
	session.TaskDraft = draft
	update.Changed = true
	return session, update, nil
}

func (drafts *larkTaskDrafts) applyField(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, change larkDraftChange, update *larkDraftUpdate) error {
	value := ""
	if len(change.Values) > 0 {
		value = strings.TrimSpace(change.Values[0])
	}
	switch change.Field {
	case larkFieldTitle, larkFieldRequirement, larkFieldInput:
		return setDraftText(draft, change)
	case larkFieldKnowledge:
		return drafts.setKnowledge(ctx, principal, draft, change.Values)
	case larkFieldGit:
		return drafts.setGit(ctx, principal, draft, value, update)
	case larkFieldRepository:
		return drafts.setRepository(ctx, principal, draft, value, update)
	case larkFieldBranch:
		return drafts.setBranch(ctx, principal, draft, value)
	case larkFieldFlow:
		return drafts.setFlow(ctx, principal, draft, value, update)
	case larkFieldVersion:
		return drafts.setVersion(ctx, principal, draft, value, update)
	case larkFieldModel:
		return drafts.setModel(ctx, principal, draft, value)
	}
	return rejectDraft("不支持的草稿字段。")
}

// Candidates 返回字段的实时候选，keyword 按名称与取值做不区分大小写的包含匹配。
// Total 是过滤前的可见数量；Notice 在没有可选项时给出原因或 Console 指引。
func (drafts *larkTaskDrafts) Candidates(ctx context.Context, principal iam.Principal, session botchannel.Session, draftID string, field larkDraftField, keyword string) (larkDraftCandidates, error) {
	draft, err := drafts.owned(principal, session, draftID)
	if err != nil {
		return larkDraftCandidates{}, err
	}
	options, notice, err := drafts.options(ctx, principal, draft, field)
	if err != nil {
		return larkDraftCandidates{}, err
	}
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	result := larkDraftCandidates{Total: len(options), Notice: notice}
	for _, option := range options {
		if keyword == "" || option.matchesKeyword(keyword) {
			result.Options = append(result.Options, option)
		}
	}
	return result, nil
}

// Confirm 在草稿完整时按实时候选完整校验一次，并把当前修订号记为待确认。
// 输入：期望修订号必须等于当前修订号。输出：PendingConfirmRevision=Revision 的新 Session；
// 修订号不增加。缺项或候选失效返回 *larkDraftRejection，Session 不变。
// 创建被拒绝后需先返回修改（errLarkDraftRejected）；创建超时未确认时原样返回，保留“重新确认”入口。
func (drafts *larkTaskDrafts) Confirm(ctx context.Context, principal iam.Principal, session botchannel.Session, draftID string, expected uint64) (botchannel.Session, error) {
	draft, err := drafts.editable(principal, session, draftID, expected)
	if err != nil {
		return session, err
	}
	switch larkDraftCreationState(*draft) {
	case botchannel.TaskDraftRejected:
		return session, errLarkDraftRejected
	case botchannel.TaskDraftTimedOut:
		return session, nil
	}
	if missing := larkDraftMissing(*draft); len(missing) > 0 {
		return session, rejectDraft("草稿尚未完成，缺少：%s。", strings.Join(missing, "、"))
	}
	if err := drafts.validate(ctx, principal, draft); err != nil {
		return session, err
	}
	draft.PendingConfirmRevision, draft.Creation = draft.Revision, nil
	session.TaskDraft = draft
	return session, nil
}

// Accept 接受对修订 r 的确认，登记一次持久创建，真正的 Create 由后台 Submit 完成。
//
// 输入 → 输出：
//   - 修订 r 已确认 → Creation{r, lark-draft-<ID>-r<r>, creating} 的新 Session，accepted=true；
//     之后草稿只读，直到创建成功或被明确拒绝。
//   - 修订 r 正在创建或已提交 → 原 Session，accepted=false（重复确认）。
//   - 已以其他修订号提交 → errLarkDraftSubmitted；另一修订号正在创建 → errLarkDraftCreating；
//     修订号不符 → errLarkDraftStale；未确认或确认后被修改 → errLarkDraftUnconfirmed。
//   - 修订 r 创建超时未确认 → 重新登记创建，沿用同一幂等键并重新计时；若先前实际已创建，Create 返回同一 TaskID。
//   - 修订 r 创建被明确拒绝 → errLarkDraftRejected，须先返回修改。
//
// 这里不访问远端：/run 已完整校验，Create 会重新鉴权 Workspace、模型与 Flow 参数。
