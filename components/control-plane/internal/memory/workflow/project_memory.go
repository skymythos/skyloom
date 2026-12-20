package workflowmemory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

type projectmemoryDistiller interface {
	Distill(context.Context, personalmemory.DistillationRequest) ([]personalmemory.CandidateDraft, error)
}

type projectScopeLocker interface {
	WithScopeLock(context.Context, projectmemory.Scope, func() error) error
}

const (
	maxProjectSnapshotEntries = 24
	maxProjectSnapshotBytes   = 24 << 10
)

// FreezeProjectTaskContextRequest 的范围来自受信任的 Task owner，调用方不得
// 使用模型、工件或 Console 负载中的身份字段替代 Principal。
type FreezeProjectTaskContextRequest struct {
	Principal   identity.Principal
	WorkspaceID string
	ProjectID   string
	TaskID      string
	Query       string
}

// FreezeProjectTaskContext 保留 Mem0 原生相关性顺序，并在 24 条及 24 KiB 预算内择优容纳完整条目。
// 例如首条相关记忆 20 KiB、次条 8 KiB、第三条 2 KiB → 保留第 1 与第 3 条并跳过超预算的第 2 条，不中断 Task 创建。
func (b *bridge) FreezeProjectTaskContext(ctx context.Context, request FreezeProjectTaskContextRequest) (taskcontract.ProjectMemorySnapshot, error) {
	request.WorkspaceID, request.ProjectID, request.TaskID = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ProjectID), strings.TrimSpace(request.TaskID)
	if !validFreezeProjectRequest(b, request) {
		return taskcontract.ProjectMemorySnapshot{}, projectmemory.ErrInvalid
	}
	scope := projectmemory.Scope{UserID: request.Principal.SubjectID, WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID}
	recaller, ok := b.projects.(projectmemory.Recaller)
	if !ok || strings.TrimSpace(request.Query) == "" {
		return taskcontract.ProjectMemorySnapshot{}, projectmemory.ErrInvalid
	}
	items, err := recaller.Recall(ctx, scope, request.Query, maxProjectSnapshotEntries)
	if err != nil {
		return taskcontract.ProjectMemorySnapshot{}, err
	}
	entries, raw, err := selectProjectSnapshotEntries(request.ProjectID, items)
	if err != nil {
		return taskcontract.ProjectMemorySnapshot{}, err
	}
	sum := sha256.Sum256(append([]byte(scope.UserID+"\x00"+scope.WorkspaceID+"\x00"+scope.ProjectID+"\x00"), raw...))
	digest := hex.EncodeToString(sum[:])
	return taskcontract.ProjectMemorySnapshot{
		SnapshotID:  "project-memory:" + request.TaskID + ":" + digest[:16],
		SHA256:      digest,
		UserID:      scope.UserID,
		WorkspaceID: scope.WorkspaceID,
		ProjectID:   scope.ProjectID,
		Entries:     entries,
	}, nil
}

func validFreezeProjectRequest(b *bridge, request FreezeProjectTaskContextRequest) bool {
	if b.projects == nil || request.Principal.SubjectID == "" || request.Principal.Status != identity.UserActive || request.WorkspaceID == "" || request.ProjectID == "" || request.TaskID == "" {
		return false
	}
	if len(request.Principal.WorkspaceIDs) > 0 || len(request.Principal.Memberships) > 0 {
		return request.Principal.CanAccessWorkspace(request.WorkspaceID)
	}
	return true
}

func selectProjectSnapshotEntries(projectID string, items []api.ProjectMemory) ([]taskcontract.ProjectMemoryEntrySnapshot, []byte, error) {
	entries := make([]taskcontract.ProjectMemoryEntrySnapshot, 0, min(len(items), maxProjectSnapshotEntries))
	raw := []byte("[]")
	for _, item := range items {
		if len(entries) >= maxProjectSnapshotEntries {
			break
		}
		if item.ProjectID != projectID || item.DeletedAt != nil {
			return nil, nil, projectmemory.ErrInvalid
		}
		candidate := append(entries, taskcontract.ProjectMemoryEntrySnapshot{
			SourceURI: projectSourceURI(item),
			MemoryID:  item.ID,
			Revision:  item.Revision,
			Title:     item.Title,
			Content:   item.Content,
		})
		encoded, err := json.Marshal(candidate)
		if err != nil {
			return nil, nil, err
		}
		if len(encoded) > maxProjectSnapshotBytes {
			continue
		}
		entries, raw = candidate, encoded
	}
	return entries, raw, nil
}

func projectSourceURI(item api.ProjectMemory) string {
	if item.SourceConversationID != "" && item.SourceTurnID != "" {
		return "conversation:" + item.SourceConversationID + "/turn:" + item.SourceTurnID
	}
	return item.SourceURI
}

func (b *bridge) captureProjectContribution(ctx context.Context, request CaptureTaskContributionRequest, decoded []decodedArtifact) (CaptureReceipt, error) {
	if b.projects == nil {
		// 旧的个人记忆部署识别到项目 Task 后明确禁用，不得降级污染个人记忆。
		return CaptureReceipt{IdempotencyKey: contributionSetKey(request), Disabled: true}, nil
	}
	if request.Principal.Status != identity.UserActive || ((len(request.Principal.WorkspaceIDs) > 0 || len(request.Principal.Memberships) > 0) && !request.Principal.CanAccessWorkspace(request.WorkspaceID)) {
		return CaptureReceipt{}, projectmemory.ErrInvalid
	}
	overview, err := b.memory.Overview(ctx, request.Principal)
	if err != nil {
		return CaptureReceipt{}, err
	}
	if overview.Settings.WorkflowLearningPaused {
		return CaptureReceipt{IdempotencyKey: contributionSetKey(request), Disabled: true}, nil
	}
	scope := projectmemory.Scope{UserID: request.Principal.SubjectID, WorkspaceID: request.WorkspaceID, ProjectID: strings.TrimSpace(request.ProjectID)}
	receipt := CaptureReceipt{IdempotencyKey: contributionSetKey(request)}
	if b.distiller == nil {
		return receipt, personalmemory.ErrInvalid
	}
	for _, value := range decoded {
		if err = b.distillProjectArtifact(ctx, scope, request, value, &receipt); err != nil {
			return receipt, err
		}
	}
	return receipt, nil
}

func (b *bridge) distillProjectArtifact(ctx context.Context, scope projectmemory.Scope, request CaptureTaskContributionRequest, value decodedArtifact, receipt *CaptureReceipt) error {
	jobID := contributionKey(request.TaskID, request.ExecutionGeneration, value.artifact.SHA256)
	target := projectmemory.StoreScope(scope)
	distillReq := personalmemory.DistillationRequest{
		Target: &target,
		Job:    personalmemory.DistillationJob{ID: jobID, UserID: scope.UserID, WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, EvidenceIDs: []string{jobID}},
		Evidence: []personalmemory.MemoryEvidence{{
			ID:      jobID,
			UserID:  scope.UserID,
			Title:   contributionTitle(value.document),
			Content: string(value.normalized),
			Source:  personalmemory.Source{Kind: "workflow", URI: "task:" + request.TaskID, WorkspaceID: scope.WorkspaceID},
		}},
	}
	var drafts []personalmemory.CandidateDraft
	var err error
	run := func() error {
		drafts, err = b.distiller.Distill(ctx, distillReq)
		return err
	}
	if locker, ok := b.projects.(projectScopeLocker); ok {
		err = locker.WithScopeLock(ctx, scope, run)
	} else {
		err = run()
	}
	if err != nil {
		return err
	}
	receipt.EvidenceCount++
	for _, draft := range drafts {
		receipt.CandidateCount++
		receipt.Results = append(receipt.Results, ContributionResult{
			ID:        draft.NativeID,
			Title:     draft.Title,
			State:     "active",
			Scope:     "project",
			ProjectID: scope.ProjectID,
			Revision:  draft.NativeRevision,
		})
	}
	return nil
}
