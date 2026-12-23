// Package coworkservice owns Cowork definitions, immutable revisions and runs.
// It deliberately has no Workflow TaskCreator or AgentBot conversation port.
package agentsservice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	agentbot "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"maps"
	"net/http"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise/larkcli"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
)

var (
	ErrInvalid     = errors.New("invalid Cowork request")
	ErrForbidden   = errors.New("Cowork access forbidden")
	ErrNotFound    = errors.New("Cowork resource not found")
	ErrConflict    = errors.New("Cowork revision or idempotency conflict")
	ErrUnavailable = errors.New("Worker unavailable")
)

var ErrFlowMemoryUnavailable = fmt.Errorf("%w: flow memory service unavailable", ErrUnavailable)

// ErrRevisionUnpublished 表示要运行的修订还没有发布。它包含 ErrNotFound。
var ErrRevisionUnpublished = fmt.Errorf("%w: revision is not published", ErrNotFound)

// ErrIdempotencyRejected 表示同一个 Idempotency-Key 的准入已经拒绝，重放不会再次创建 Run。
var ErrIdempotencyRejected = errors.New("idempotency key admission was already rejected")

var (
	ErrInvalidInputs = errors.New("invalid flow run inputs")
	ErrFlowPaused    = errors.New("flow is paused")
)

type Store interface {
	Dashboard(context.Context, string, time.Time, time.Time) (automation.Dashboard, error)
	ListDefinitions(context.Context, string) ([]automation.Definition, error)
	GetDefinition(context.Context, string, string) (automation.Definition, error)
	SaveDefinition(context.Context, automation.Definition, uint64) (automation.Definition, error)
	Publish(context.Context, automation.Revision) (automation.Revision, error)
	GetRevision(context.Context, string, string, uint64) (automation.Revision, error)
	// LatestRevision returns the highest published revision of one definition
	// and ErrNotFound when the definition was never published.
	LatestRevision(context.Context, string, string) (automation.Revision, error)
	// SaveTrialRevision 和 GetTrialRevision 按摘要保存和读取试运行冻结的 revision。
	SaveTrialRevision(context.Context, automation.Revision) error
	GetTrialRevision(context.Context, string, string, string) (automation.Revision, error)
	CreateRun(context.Context, automation.Run, string, string) (automation.Run, error)
	// ListRuns 返回运行列表的一页。query 已经规范化。
	ListRuns(context.Context, RunQuery) (RunPage, error)
	GetRun(context.Context, string, string) (automation.Run, error)
	LatestSuccessfulRun(context.Context, string, string) (automation.Run, error)
	UpdateRun(context.Context, automation.Run, string, uint64) error
	ApplyRecovery(context.Context, automation.Run, uint64) error
	RequestCancellation(context.Context, string, string, time.Time) error
	PendingRuns(context.Context) ([]automation.Run, error)
}
type Worker interface {
	Start(context.Context, automation.ExecuteRequest) (automation.Run, error)
	Get(context.Context, string, string) (automation.Run, error)
	Cancel(context.Context, string, string) (automation.Run, error)
	Recover(context.Context, automation.ExecuteRequest) (automation.Run, error)
}
type Resolver func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error)
type Service struct {
	PublishedAgents      PublishedAgentResolver
	RequireManagedAgents bool
	Memory               *FlowMemory
	gitHubHTTP           *http.Client
	Facts                observability.FactStore
	Gate                 *AttemptGate
	Agents               HubAgents
	Capabilities         CapabilityCatalog
	Notifications        *notificationconnection.Service
	Recoveries           recovery.Store
	Events               *EventQueue
	Store                Store
	Workers              Worker
	Resolve              Resolver
	// Principals 在派发、恢复及节点调用前重新解析执行主体；环境值在派发时渲染，不持久化。
	Environments Environments
	Principals   func(context.Context, string) (iam.Principal, error)
	// Lifecycle 保存编排的暂停状态和删除墓碑。
	Lifecycle LifecycleStore
	// GroupChats 检查结果去向；没有配置 IM 时为 nil。
	GroupChats GroupChats
	// PlatformDelivery 复核平台 Bot 及接收成员，不使用个人 OAuth 凭据。
	PlatformDelivery func(context.Context, string, automation.DeliverTarget) error
	// Deliveries 读取 Run 的群消息投递状态；没有配置 IM 时为 nil。
	Deliveries RunDeliveries
	// Webhooks 是编排 Webhook 的根密钥和对外地址。
	Webhooks      FlowWebhooks
	EventSettings ConnectorWebhookSettingsLookup
	// Connectors 解析 event 触发器的部署级 Connector provider 与启用状态；
	// 没有配置时 event 触发器不能发布。它复用 Connector 事件入口的只读端口。
	Connectors ConnectorEventLookup
	// EventEvidence 读取 Connector 配置验证标记；为 nil 时回退到 Events。
	// 两者都为空时事件触发器不能发布或恢复，返回 ErrUnavailable。
	EventEvidence ConnectorEventVerificationLookup
	// Artifacts 为产物生成下载链接；没有配置时下载不可用。
	Artifacts Artifacts
	// MCPPolicy 是环境 MCP 地址的平台策略。零值只允许 HTTPS 公网地址。
	MCPPolicy mcpendpoint.Policy
	// Downloads 为 Run 的 Skill 和 CLI 包签发下载凭据；没有配置时，有包的 Run 失败。
	Downloads DownloadSigner
	// Journals 保存 Worker 导出的 Run journal；没有配置时不导出也不导入 journal。
	Journals JournalStore
	// WaitCanceler 在父 Run 取消或等待到期时级联取消外部长等待（如员工调用、子任务）。
	WaitCanceler ExternalWaitCanceler
	// Credentials 在准入时冻结模型绑定，在派发和恢复时按冻结版本解析模型凭据。
	// Worker 没有自己的模型配置：没有配置 Credentials 时，用到模型的 Run 在派发时失败。
	Credentials ModelCredentials
	// LarkCLI 按执行者的个人授权签发执行期代理租约，旧发布的明确选择仍受约束。
	LarkCLI         *larkcli.Resolver
	GitCredentials  func(context.Context, iam.Principal) ([]agentbot.GitCredential, error)
	LarkCLILifetime context.Context
	// ModelCatalog 为编辑页列出工作区可以使用的模型；没有配置时模型列表不可用。
	ModelCatalog ModelCatalog
	// models 是模型列表的缓存，首次使用时创建。
	// 用指针是因为 Service 会被浅拷贝。
	models *modelCache
}

func allowed(p iam.Principal, workspace string, write bool) bool {
	if p.SubjectID == "" || !p.CanAccessWorkspace(workspace) {
		return false
	}
	return !write || p.CanWriteWorkspace(workspace)
}
func (s *Service) Save(ctx context.Context, p iam.Principal, def automation.Definition, expected uint64) (automation.Definition, error) {
	return s.saveDefinition(ctx, p, def, expected, "", validateDraft)
}

// validateDraft 检查草稿的身份、大小和触发方式。草稿也检查触发方式，所以接口不能保存发布或 CronJob 会拒绝的 Cron。
func validateDraft(def automation.Definition) error {
	if err := automation.ValidateRepositories(def); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if def.ID == "" || len(def.ID) > 100 || def.Name == "" || len(def.Name) > 200 || len(def.Graph.WorkNodes) == 0 || len(def.Graph.WorkNodes) > 64 {
		return ErrInvalid
	}
	if err := validateNodeReferences(def.Graph.WorkNodes); err != nil {
		return err
	}
	if err := automation.ValidateTrigger(def.Trigger); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err := validateEventRepository(def); err != nil {
		return err
	}
	if err := automation.ValidateStateBinding(def); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if raw, err := json.Marshal(def); err != nil || len(raw) > 2<<20 {
		return ErrInvalid
	}
	return nil
}
func (s *Service) Publish(ctx context.Context, p iam.Principal, workspace, id string, expected uint64) (automation.Revision, error) {
	if !allowed(p, workspace, true) {
		return automation.Revision{}, ErrForbidden
	}
	def, err := s.Store.GetDefinition(ctx, workspace, id)
	if err != nil {
		return automation.Revision{}, err
	}
	if def.Revision != expected {
		return automation.Revision{}, ErrConflict
	}
	if err = s.validateAuthoringVersion(def); err != nil {
		return automation.Revision{}, err
	}
	if err = s.checkManagedConversion(ctx, p, def); err != nil {
		return automation.Revision{}, err
	}
	if err = s.checkFlowTrigger(ctx, def); err != nil {
		return automation.Revision{}, err
	}
	revision, err := s.Check(ctx, p, def)
	if err != nil {
		return automation.Revision{}, err
	}
	revision.PublishedAt = time.Now().UTC()
	published, err := s.Store.Publish(ctx, revision)
	if err != nil {
		return automation.Revision{}, err
	}
	// 重复发布同一 revision 时 Store.Publish 返回已保存的 revision，所以失败后可以重试发布。
	if err = s.syncFlowTrigger(ctx, p, published); err != nil {
		return automation.Revision{}, err
	}
	return published.AuthorView(), nil
}

func (s *Service) Invoke(ctx context.Context, p iam.Principal, workspace, id string, version uint64, inputs map[string]any, key string) (automation.Run, error) {
	return s.InvokeFromMessage(ctx, p, workspace, id, version, inputs, key, nil)
}

// InvokeFromMessage 冻结可信入口来源；API 与定时调用使用 nil，不能伪造回复位置。
func (s *Service) InvokeFromMessage(ctx context.Context, p iam.Principal, workspace, id string, version uint64, inputs map[string]any, key string, origin *automation.MessageOrigin) (automation.Run, error) {
	if version == 0 {
		if !allowed(p, workspace, true) {
			return automation.Run{}, ErrForbidden
		}
		if s.Store == nil {
			return automation.Run{}, ErrUnavailable
		}
		current, err := s.Store.LatestRevision(ctx, workspace, id)
		if err != nil {
			return automation.Run{}, err
		}
		version = current.Definition.Revision
	}
	if s.Events != nil {
		return s.Events.Invoke(ctx, p, workspace, id, version, inputs, key, origin)
	}
	return s.invokeDirect(ctx, p, workspace, id, version, inputs, key, origin)
}

func (s *Service) invokeDirect(ctx context.Context, p iam.Principal, workspace, id string, version uint64, inputs map[string]any, key string, origin *automation.MessageOrigin) (automation.Run, error) {
	if !allowed(p, workspace, true) {
		return automation.Run{}, ErrForbidden
	}
	if key == "" || len(key) > 200 {
		return automation.Run{}, ErrInvalid
	}
	if s.Workers == nil || s.Resolve == nil {
		return automation.Run{}, ErrUnavailable
	}
	if err := s.validateMessageOrigin(ctx, workspace, id, origin); err != nil {
		return automation.Run{}, err
	}

	revision, err := s.verifiedRevision(ctx, p, workspace, id, version, origin)
	if err != nil {
		return automation.Run{}, err
	}
	run, err := s.newRun(ctx, p, revision, inputs, origin)
	if err != nil {
		return automation.Run{}, err
	}
	if s.Memory != nil {
		if run.Memory, err = s.Memory.freeze(ctx, revision.Definition); err != nil {
			return automation.Run{}, err
		}
	}
	freezeDeliverTo(&run, revision)
	if origin != nil {
		frozen := *origin
		run.Origin, run.DeliverTo = &frozen, nil
	}

	return s.Store.CreateRun(ctx, run, key, requestDigest(run, revision.Definition))
}

// newRun 校验输入、准入环境，并组装一个 queued Run。它不写存储。
func (s *Service) newRun(ctx context.Context, p iam.Principal, revision automation.Revision, inputs map[string]any, origin *automation.MessageOrigin) (automation.Run, error) {
	executor, executionErr := s.invocationPrincipal(ctx, p, revision.Definition, origin)
	if executionErr != nil {
		return automation.Run{}, executionErr
	}
	if stateInputSupplied(revision.Definition, inputs) {
		return automation.Run{}, ErrInvalid
	}
	if err := automation.ValidateDefinitionParameters(revision.Definition, inputs); err != nil {
		return automation.Run{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	workspace, id := revision.Definition.WorkspaceID, revision.Definition.ID
	def := revision.Definition
	environment, environments, err := s.admitEnvironments(ctx, executor, def)
	if err != nil {
		return automation.Run{}, err
	}
	random := make([]byte, 16)
	if _, err = rand.Read(random); err != nil {
		return automation.Run{}, err
	}
	models, err := s.admitModels(ctx, revision.Definition)
	if err != nil {
		return automation.Run{}, err
	}
	inputs, state, err := s.admitRunState(ctx, def, inputs)
	if err != nil {
		return automation.Run{}, err
	}
	notifications, err := s.notificationSnapshots(ctx, executor, revision.Definition)
	if err != nil {
		return automation.Run{}, err
	}
	if err = s.authorizeNotifications(ctx, executor, workspace, notifications); err != nil {
		return automation.Run{}, err
	}
	now := time.Now().UTC()
	nodes := managedRunNodes(def)
	return automation.Run{RunAs: executor.SubjectID, Notifications: notifications, ID: "automation-" + hex.EncodeToString(random), WorkspaceID: workspace, DefinitionID: id, DefinitionName: revision.Definition.Name, Revision: revision.Definition.Revision, Digest: revision.Digest, Status: "queued", ExecutionGeneration: 1, Inputs: inputs, Nodes: nodes, CreatedBy: p.SubjectID, CreatedAt: now, UpdatedAt: now, Environment: environment, Environments: environments, Models: models, State: state}, nil
}

// requestDigest 是幂等键对应的请求摘要。平台加载的状态参数不属于调用方请求。
// Trial 为 false 时，摘要与引入试运行前相同。
func requestDigest(run automation.Run, def automation.Definition) string {
	inputs := maps.Clone(run.Inputs)
	if def.State != nil {
		delete(inputs, def.State.Input)
	}
	raw, _ := json.Marshal(struct {
		Digest        string
		Inputs        map[string]any
		EnvironmentID string                    `json:",omitempty"`
		Trial         bool                      `json:",omitempty"`
		Origin        *automation.MessageOrigin `json:",omitempty"`
	}{run.Digest, inputs, environmentSnapshotID(run.Environment), run.Trial, run.Origin})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

// verifiedRevision 读取已发布的 revision，以本次执行主体复核 Hub 和外部引用。
// 摘要不同时返回 ErrConflict。
func (s *Service) verifiedRevision(ctx context.Context, p iam.Principal, workspace, id string, version uint64, origin *automation.MessageOrigin) (automation.Revision, error) {
	revision, err := s.Store.GetRevision(ctx, workspace, id, version)
	if err != nil {
		return automation.Revision{}, err
	}
	if err = automation.Verify(revision); err != nil {
		return automation.Revision{}, ErrConflict
	}
	executor, err := s.invocationPrincipal(ctx, p, revision.Definition, origin)
	if err != nil {
		return automation.Revision{}, err
	}
	if err = s.verifyHubPlan(ctx, executor, revision); err != nil {
		return automation.Revision{}, err
	}
	return revision, nil
}

func (s *Service) Cancel(ctx context.Context, p iam.Principal, workspace, id string) error {
	if !allowed(p, workspace, true) {
		return ErrForbidden
	}
	// 先检查持久恢复意图，再让存储读取当前代次；不能把尚未落地的恢复误报为已取消。
	if s.Recoveries != nil {
		active, err := s.Recoveries.Active(ctx, recovery.Key{WorkspaceID: workspace, Kind: agentsRecoveryKind, RunID: id})
		if err != nil {
			return err
		}
		if active {
			return ErrConflict
		}
	}
	if err := s.Store.RequestCancellation(ctx, workspace, id, time.Now().UTC()); err != nil {
		return err
	}
	if s.WaitCanceler != nil {
		if current, readErr := s.Store.GetRun(ctx, workspace, id); readErr == nil {
			s.cancelExternalWaitsBestEffort(ctx, current)
		}
	}
	return nil
}

// Worker only reconciles independent Cowork run IDs. Repeated Start is required
// to be idempotent at the Worker, including across control-plane restarts.
func (s *Service) Worker(ctx context.Context) {
	defer s.startBackground(ctx)()
	backoff := pollbackoff.NewIdle(time.Second)
	for {
		if _, stopped := backoff.Wait(ctx, nil); stopped {
			return
		}
		if s.reconcilePending(ctx) {
			backoff.Reset()
		}
	}
}

// startBackground 启动恢复命令与记忆后台轮询，返回停止并等待它们的函数。
// 恢复 RPC 可超时，独立轮询避免阻塞正常 Run 的派发与终态观察。
func (s *Service) startBackground(ctx context.Context) func() {
	backgroundCtx, cancel := context.WithCancel(ctx)
	var group sync.WaitGroup
	group.Go(func() { s.recoveryWorker(backgroundCtx) })
	group.Go(func() { s.expiryWorker(backgroundCtx) })
	if s.Memory != nil {
		group.Go(func() { s.memoryWorker(backgroundCtx) })
	}
	return func() { cancel(); group.Wait() }
}

// reconcilePending 核对一轮待处理的 Run。没有 Worker 或读取失败时等下一轮。
func (s *Service) reconcilePending(ctx context.Context) bool {
	if s.Workers == nil {
		return false
	}
	runs, err := s.Store.PendingRuns(ctx)
	if err != nil || len(runs) == 0 {
		return false
	}
	for _, run := range runs {
		if ctx.Err() != nil {
			return true
		}
		_ = s.reconcile(ctx, run)
	}
	return true
}

// reconcile 核对一个 Run。
func (s *Service) reconcile(ctx context.Context, run automation.Run) error {
	return s.reconcileWorker(ctx, run)
}

// reconcileWorker 按 Run 状态调用 Worker，并保存观察。
func (s *Service) reconcileWorker(ctx context.Context, run automation.Run) error {
	expectedStatus := run.Status
	expectedGeneration := runGeneration(run)
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// observe 可能为存量 Run 补齐模型绑定，下面的 UpdateRun 一起持久化。
	observed, failure, err := s.observe(ctx, callCtx, &run)
	if err != nil {
		return err
	}
	if failure != "" {
		run.Status = "failed"
		run.Failure = failure
		run.UpdatedAt = time.Now().UTC()
		return s.Store.UpdateRun(ctx, run, expectedStatus, expectedGeneration)
	}
	if err = verifyObservation(run, observed); err != nil {
		return err
	}
	if err = s.syncToolCalls(ctx, callCtx, observed); err != nil {
		return err
	}
	mergeObservation(&run, observed)
	applySuspensionState(&run, s.policyForRun(ctx, run), time.Now().UTC())
	return s.saveObservation(ctx, callCtx, run, expectedStatus, expectedGeneration)
}

// observe 按 Run 状态调用 Worker：canceling 请求取消，queued 渲染环境后启动，
// 其它状态读取观察。failure 不为空时，Run 必须以这个原因失败。
func (s *Service) observe(ctx, callCtx context.Context, run *automation.Run) (automation.Run, string, error) {
	switch run.Status {
	case "canceling":
		// A rejected or timed-out cancellation is not evidence of execution exit.
		observed, err := s.Workers.Cancel(callCtx, run.WorkspaceID, run.ID)
		return observed, "", err
	case "queued":
		return s.dispatch(ctx, callCtx, run)
	}
	return workerOutcome(s.Workers.Get(callCtx, run.WorkspaceID, run.ID))
}

// dispatch 复核 Hub 授权，渲染排队 Run 的环境，解析冻结的模型凭据并启动它。
func (s *Service) dispatch(ctx, callCtx context.Context, run *automation.Run) (automation.Run, string, error) {
	revision, err := s.revisionFor(ctx, *run)
	if err != nil {
		return automation.Run{}, "", err
	}
	if len(run.Targets) == 0 && len(revision.Definition.Repositories) > 0 {
		if err := s.prepareWorkTarget(ctx, run, revision.Definition); err != nil {
			if errors.Is(err, ErrInvalid) || errors.Is(err, ErrForbidden) {
				return automation.Run{}, "repository_target_rejected", nil
			}
			return automation.Run{}, "", err
		}
	} else {
		changed, err := s.workTargetsChanged(ctx, *run, revision.Definition)
		if err != nil {
			return automation.Run{}, "", err
		}
		if changed {
			return automation.Run{}, "repository_head_changed", nil
		}
	}
	if run.State != nil && run.State.Status == "pending" {
		run.Inputs, run.State, err = s.loadRunState(ctx, revision.Definition, run.Inputs)
		if err != nil {
			return automation.Run{}, "", err
		}
		if err = s.Store.UpdateRun(ctx, *run, "queued", runGeneration(*run)); err != nil {
			return automation.Run{}, "", err
		}
	}
	// Environment values and MCP credentials are rendered here, never
	// persisted. A structured refusal fails the Run with its code; a
	// dependency outage leaves it queued for the next tick.
	request, err := s.executionRequest(callCtx, run, revision)
	if refusal, ok := errors.AsType[*AdmissionError](err); ok {
		return automation.Run{}, refusal.Error(), nil
	}
	if err != nil {
		return workerOutcome(automation.Run{}, err)
	}
	if err := s.prepareExecutionGit(callCtx, *run, &request); err != nil {
		return workerOutcome(automation.Run{}, err)
	}
	if err := s.prepareExecutionCLI(callCtx, *run, &request); err != nil {
		return workerOutcome(automation.Run{}, err)
	}
	return workerOutcome(s.Workers.Start(callCtx, request))
}

// workerOutcome 把 Worker 的拒绝转为 Run 失败原因；其它错误留给下一次核对。
func workerOutcome(observed automation.Run, err error) (automation.Run, string, error) {
	if errors.Is(err, ErrInvalid) || errors.Is(err, ErrForbidden) || errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) {
		return observed, workerRejectionReason(err), nil
	}
	return observed, "", err
}

// workerRejectionReason 是 Worker 拒绝时 Run 的失败原因。Worker 返回了说明时附在后面。
func workerRejectionReason(err error) string {
	const reason = "Worker rejected the frozen run request."
	if rejected, ok := errors.AsType[*workerRejected](err); ok {
		return reason + " " + rejected.detail
	}
	return reason
}

// verifyObservation 确认 Worker 观察属于同一执行和不更旧的写入者，并且状态可以写入投影。
func verifyObservation(run, observed automation.Run) error {
	if !sameExecution(run, observed) {
		return ErrConflict
	}
	// 同一代次中，更早的写入者不能覆盖新写入者已写入的观察。
	if observed.WriterEpoch < run.WriterEpoch {
		return ErrConflict
	}
	if run.Status == "canceling" && (observed.Status == "running" || observed.Status == automation.StatusWaiting) {
		return ErrInvalid
	}
	if !observableStatus(observed.Status) {
		return ErrInvalid
	}
	return nil
}

// sameExecution 比较 Run 标识、冻结摘要和执行代次。
func sameExecution(run, observed automation.Run) bool {
	// A pre-dispatch cancellation tombstone has no frozen revision yet.
	preDispatchCanceled := run.Status == "canceling" && observed.Status == "canceled" && observed.Digest == ""
	sameDigest := observed.Digest == run.Digest || preDispatchCanceled
	return observed.ID == run.ID && observed.WorkspaceID == run.WorkspaceID && sameDigest && runGeneration(observed) == runGeneration(run)
}

func managedRunNodes(def automation.Definition) []automation.NodeResult {
	nodes := []automation.NodeResult{}
	if def.AuthoringVersion == automation.ManagedAgentAuthoring {
		for _, node := range def.Graph.WorkNodes {
			nodes = append(nodes, automation.NodeResult{
				ID: node.ID, Status: "queued", ManagedAgentRef: node.ManagedAgentRef, ExecutionDigest: node.ExecutionDigest,
			})
		}
	}
	return nodes
}
