package flowplanner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	planningstate "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/state"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// PlanningStore 保持候选、代次和终态的原子性；实现与既有 Generated Snapshot 共用存储事务。
// 首次 Begin 的 expectedGeneration=0；已提交请求只读重放，活跃请求不能被另一调用接管。
type PlanningStore interface {
	BeginPlanning(context.Context, planningstate.BeginRequest) (planningstate.Request, error)
	GetPlanning(context.Context, string, string) (planningstate.Request, error)
	SavePlanningCheckpoint(context.Context, planningstate.CheckpointRequest) (planningstate.Request, error)
	CancelPlanning(context.Context, string, string) (planningstate.Request, error)
	CommitPlanning(context.Context, planningstate.CommitRequest, Snapshot) (planningstate.Receipt, error)
	LoadPlanningSnapshot(context.Context, planningstate.Receipt) (Snapshot, error)
}

// CandidateCheckpoint 同时保存原始 Proposal 和服务端证据；Proposal 的 json:"-" 字段显式保存。
// 这些字段不属于模型工具参数，恢复后仍需重新读取资产和校验执行能力。
type CandidateCheckpoint struct {
	NodeKeys         map[string]string             `json:"nodeKeys,omitempty"`
	Proposal         Proposal                      `json:"proposal"`
	AuthorizedAssets []PlanningAssetReference      `json:"authorizedAssets"`
	Planning         *PlanningRecord               `json:"planning,omitempty"`
	RepairState      json.RawMessage               `json:"repairState,omitempty"`
	Operations       map[string]candidateOperation `json:"operations,omitempty"`
}

// FinalizationService 绑定一份请求的写入代次。工具和旧整包路径均通过它提交；
// 成功返回时 Snapshot 与 receipt 已持久化，不需要模型再输出一份 JSON。
type FinalizationService struct {
	mu         sync.Mutex
	service    *Service
	request    Request
	state      planningstate.Request
	ownerID    string
	requestID  string
	generation uint64
	snapshot   *Snapshot
}

func (service *Service) planWithFinalization(ctx context.Context, request Request, generation uint64) (Snapshot, error) {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return Snapshot{}, ErrPolicyViolation
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return Snapshot{}, err
	}
	if generation > 0 {
		previous, readErr := service.planningStore.GetPlanning(ctx, request.WorkspaceID, planningTurnID(request))
		if readErr != nil {
			return Snapshot{}, readErr
		}
		if previous.OwnerID != principal.SubjectID {
			return Snapshot{}, ErrPolicyViolation
		}
		// 无进展阻塞需要新证据/策略或显式恢复 episode；本切片未实现该授权入口，不能仅递增 generation 清零。
		if previous.State == "blocked_no_progress" {
			return Snapshot{}, ErrNoPlanningProgress
		}
	}
	state, err := service.planningStore.BeginPlanning(ctx, planningstate.BeginRequest{
		WorkspaceID: request.WorkspaceID, RequestID: planningTurnID(request), TaskID: request.TaskID,
		OwnerID: principal.SubjectID, InputSHA256: planningstate.Digest(raw), ExpectedGeneration: generation,
	})
	if err != nil {
		return Snapshot{}, err
	}
	if state.Receipt != nil {
		return service.planningStore.LoadPlanningSnapshot(ctx, *state.Receipt)
	}
	finalizer := &FinalizationService{service: service, request: cloneRequest(request), state: state, ownerID: state.OwnerID, requestID: state.RequestID, generation: state.Generation}
	if err := validateRequest(request); err != nil {
		return Snapshot{}, errors.Join(err, finalizer.recordFailure(ctx, err))
	}
	proposal, err := service.agent.Propose(ctx, AgentRequest{Request: cloneRequest(request), Finalizer: finalizer})
	// 工具提交后 RPC 断连不能把已完成生成降为失败。先查本地已确认 receipt，再处理错误。
	if snapshot, ok := finalizer.committed(); ok {
		return snapshot, nil
	}
	if err != nil {
		return Snapshot{}, fmt.Errorf("planner agent: %w", errors.Join(err, finalizer.recordFailure(ctx, err)))
	}
	snapshot, _, err := finalizer.Finalize(ctx, proposal, "proposal-finalize", finalizer.Revision())
	if err != nil {
		err = errors.Join(err, finalizer.recordFailure(ctx, err))
	}
	return snapshot, err
}

// Resume 仅恢复持久化的阻塞/失败请求，使用精确代次和同一原始输入；不夺取活跃写入者。
// committed 请求返回原结果；跨进程崩溃留下的活跃请求需单独的租约恢复机制。
func (service *Service) Resume(ctx context.Context, request Request, expectedGeneration uint64) (Snapshot, error) {
	if service == nil || service.planningStore == nil || expectedGeneration == 0 {
		return Snapshot{}, ErrInvalidRequest
	}
	if err := validateRequestIdentity(request); err != nil {
		return Snapshot{}, err
	}
	return service.planWithFinalization(ctx, request, expectedGeneration)
}

func (f *FinalizationService) Revision() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.revision()
}
func (f *FinalizationService) revision() uint64 {
	if f.state.Checkpoint == nil {
		return 0
	}
	return f.state.Checkpoint.Revision
}
func (f *FinalizationService) Checkpoint() (CandidateCheckpoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.state.Checkpoint == nil {
		return CandidateCheckpoint{}, nil
	}
	var candidate CandidateCheckpoint
	if err := json.Unmarshal(f.state.Checkpoint.Payload, &candidate); err != nil {
		return candidate, err
	}
	candidate.Proposal.AuthorizedAssets = append([]PlanningAssetReference(nil), candidate.AuthorizedAssets...)
	candidate.Proposal.Planning = ClonePlanningRecord(candidate.Planning)
	return candidate, nil
}

// Save 保存一个原子候选变更。expected 不匹配时无写入；同 operationId 异载荷交给仓库拒绝。
func (f *FinalizationService) Save(ctx context.Context, candidate CandidateCheckpoint, operationID string, expected uint64, stage string) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.save(ctx, candidate, operationID, expected, stage)
}
func (f *FinalizationService) save(ctx context.Context, candidate CandidateCheckpoint, operationID string, expected uint64, stage string) (uint64, error) {
	if err := f.authorize(ctx); err != nil {
		return f.revision(), err
	}
	candidate.AuthorizedAssets = append([]PlanningAssetReference(nil), candidate.Proposal.AuthorizedAssets...)
	candidate.Planning = ClonePlanningRecord(candidate.Proposal.Planning)
	payload, err := json.Marshal(candidate)
	if err != nil {
		return f.revision(), err
	}
	state, err := f.service.planningStore.SavePlanningCheckpoint(ctx, planningstate.CheckpointRequest{
		WorkspaceID: f.request.WorkspaceID, RequestID: f.requestID, Generation: f.generation,
		OperationID: operationID, ExpectedRevision: expected, CandidateID: f.requestID, Stage: stage, Payload: payload,
	})
	if err != nil {
		return f.revision(), err
	}
	f.state = state
	return f.revision(), nil
}
func (f *FinalizationService) authorize(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p, ok := identity.PrincipalFromContext(ctx)
	if !ok || p.SubjectID != f.ownerID || !p.CanAccessWorkspace(f.request.WorkspaceID) {
		return ErrPolicyViolation
	}
	return nil
}

// Validate 与最终冻结共享同一合同，不写入候选或宣称已完成语义验收。
func (f *FinalizationService) Validate(ctx context.Context, proposal Proposal) (Snapshot, error) {
	if err := f.authorize(ctx); err != nil {
		return Snapshot{}, err
	}
	if err := validateRequest(f.request); err != nil {
		return Snapshot{}, err
	}
	return f.service.buildSnapshot(f.request, proposal)
}

// Finalize 把已验证候选与实际检查证据绑定后原子提交。qualityReport 明确语义未评测；
// CommitUnknown 时先读同 request receipt，查询失败则保留未知，不重跑模型或创建新请求。
func (f *FinalizationService) Finalize(ctx context.Context, proposal Proposal, operationID string, expected uint64) (Snapshot, planningstate.Receipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.authorize(ctx); err != nil {
		return Snapshot{}, planningstate.Receipt{}, err
	}
	if f.snapshot != nil && f.state.Receipt != nil {
		replayed, err := f.service.buildSnapshot(f.request, proposal)
		if err != nil {
			return Snapshot{}, planningstate.Receipt{}, err
		}
		if replayed.SHA256 != f.snapshot.SHA256 {
			return Snapshot{}, planningstate.Receipt{}, planningstate.ErrConflict
		}
		return copyFrozenSnapshot(*f.snapshot), *f.state.Receipt, nil
	}
	if expected != f.revision() {
		return Snapshot{}, planningstate.Receipt{}, planningstate.ErrConflict
	}
	snapshot, err := f.Validate(ctx, proposal)
	if err != nil {
		return Snapshot{}, planningstate.Receipt{}, err
	}
	// 保存规范化前的候选及全部资产/分析证据，事务内再核对其修订。
	candidate := CandidateCheckpoint{Proposal: proposal}
	if f.state.Checkpoint != nil {
		var previous CandidateCheckpoint
		if err := json.Unmarshal(f.state.Checkpoint.Payload, &previous); err != nil {
			return Snapshot{}, planningstate.Receipt{}, err
		}
		candidate = previous
		candidate.Proposal = proposal
	}
	revision, err := f.save(ctx, candidate, operationID+":ready", expected, "ready")
	if err != nil {
		return Snapshot{}, planningstate.Receipt{}, err
	}
	report, _ := json.Marshal(struct {
		ValidatorVersion  string `json:"validatorVersion"`
		CandidateDigest   string `json:"candidateDigest"`
		SnapshotDigest    string `json:"snapshotDigest"`
		RequirementDigest string `json:"requirementDigest"`
		StructuralStatus  string `json:"structuralStatus"`
		SemanticStatus    string `json:"semanticStatus"`
	}{"fusion-planner-contract/v1", f.state.Checkpoint.SHA256, snapshot.SHA256, f.state.InputSHA256, "passed", "not_evaluated"})
	receipt, err := f.service.planningStore.CommitPlanning(ctx, planningstate.CommitRequest{
		WorkspaceID: f.request.WorkspaceID, RequestID: f.requestID, Generation: f.generation,
		OperationID: operationID, CandidateRevision: revision, QualityReport: report,
	}, snapshot)
	if err != nil {
		if !errors.Is(err, planningstate.ErrCommitUnknown) {
			return Snapshot{}, planningstate.Receipt{}, err
		}
		lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		state, lookupErr := f.service.planningStore.GetPlanning(lookupCtx, f.request.WorkspaceID, f.requestID)
		if lookupErr != nil || state.Receipt == nil {
			return Snapshot{}, planningstate.Receipt{}, err
		}
		receipt = *state.Receipt
	}
	if receipt.SnapshotSHA256 != snapshot.SHA256 || receipt.RequestID != f.requestID {
		return Snapshot{}, planningstate.Receipt{}, planningstate.ErrCommitUnknown
	}
	f.state.Receipt = &receipt
	f.state.State = "committed"
	frozen := copyFrozenSnapshot(snapshot)
	f.snapshot = &frozen
	return snapshot, receipt, nil
}

func (f *FinalizationService) committed() (Snapshot, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.snapshot == nil {
		return Snapshot{}, false
	}
	return copyFrozenSnapshot(*f.snapshot), true
}
func (f *FinalizationService) recordFailure(ctx context.Context, cause error) error {
	if errors.Is(cause, planningstate.ErrCommitUnknown) || errors.Is(cause, ErrNoPlanningProgress) || f.blocked() {
		return nil
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		_, err := f.service.planningStore.CancelPlanning(cleanup, f.request.WorkspaceID, f.requestID)
		return err
	}
	candidate, err := f.Checkpoint()
	if err != nil {
		return err
	}
	revision := f.Revision()
	_, err = f.Save(cleanup, candidate, fmt.Sprintf("failed:g%d:r%d", f.generation, revision), revision, "failed")
	return err
}

// 已签名 Snapshot 返回独立副本，防止调用方修改 slice 后污染本地提交事实。
func copyFrozenSnapshot(value Snapshot) Snapshot {
	raw, _ := json.Marshal(value)
	var result Snapshot
	_ = json.Unmarshal(raw, &result)
	return result
}

func (f *FinalizationService) blocked() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state.State == "blocked_no_progress"
}
