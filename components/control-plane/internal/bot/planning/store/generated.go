// Package planningstore 拥有任务生成快照、审批和规划原子定稿持久化。
package planningstore

import (
	"context"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningstate "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/state"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

var (
	ErrNotFound         = errors.New("flow not found")
	ErrRevisionConflict = errors.New("flow revision conflict")
	ErrInvalid          = errors.New("invalid flow")
	ErrApprovalRequired = errors.New("generated flow approval is required")
)

type Scope string

const ScopeWorkspace Scope = "workspace_private"

// GeneratedStore 是任务快照的读写和审批边界，不提供资产发布权限。
type GeneratedStore interface {
	SaveGenerated(context.Context, flowplanner.Snapshot) (GeneratedSnapshot, error)
	GetGenerated(context.Context, string, string, uint64) (GeneratedSnapshot, error)
	ListGenerated(context.Context, string, string) ([]GeneratedSnapshot, error)
	ApproveGenerated(context.Context, ApproveRequest) (GeneratedSnapshot, error)
}

type Registry struct {
	planning  map[string]map[string]planningstate.Request
	mu        sync.RWMutex
	generated map[string]map[string]map[uint64]*GeneratedSnapshot
	now       func() time.Time
}

func NewMemory() *Registry {
	return &Registry{generated: map[string]map[string]map[uint64]*GeneratedSnapshot{}, now: time.Now}
}
func (r *Registry) flushLocked() error { return nil }

type GeneratedSnapshot struct {
	Scope      Scope                `json:"scope"`
	Snapshot   flowplanner.Snapshot `json:"snapshot"`
	Approved   bool                 `json:"approved"`
	ApprovedBy string               `json:"approvedBy,omitempty"`
	ApprovedAt string               `json:"approvedAt,omitempty"`
	CreatedAt  string               `json:"createdAt"`
}

type ApproveRequest struct {
	WorkspaceID    string `json:"workspaceId"`
	TaskID         string `json:"taskId"`
	Revision       uint64 `json:"revision"`
	ExpectedSHA256 string `json:"expectedSha256"`
	ApprovedBy     string `json:"approvedBy"`
}

func (r *Registry) SaveGenerated(_ context.Context, snapshot flowplanner.Snapshot) (GeneratedSnapshot, error) {
	if r == nil || !validGenerated(snapshot) {
		return GeneratedSnapshot{}, ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureGenerated(snapshot.WorkspaceID, snapshot.TaskID)
	if existing := r.generated[snapshot.WorkspaceID][snapshot.TaskID][snapshot.Revision]; existing != nil {
		if existing.Snapshot.SHA256 != snapshot.SHA256 {
			return GeneratedSnapshot{}, ErrRevisionConflict
		}
		return cloneGenerated(existing), nil
	}
	entry := &GeneratedSnapshot{Scope: ScopeWorkspace, Snapshot: cloneSnapshot(snapshot), Approved: !snapshot.ApprovalRequired, CreatedAt: r.now().UTC().Format(time.RFC3339)}
	r.generated[snapshot.WorkspaceID][snapshot.TaskID][snapshot.Revision] = entry
	if err := r.flushLocked(); err != nil {
		return GeneratedSnapshot{}, err
	}
	return cloneGenerated(entry), nil
}

func (r *Registry) GetGenerated(_ context.Context, workspaceID, taskID string, revision uint64) (GeneratedSnapshot, error) {
	if r == nil || workspaceID == "" || taskID == "" || revision == 0 {
		return GeneratedSnapshot{}, ErrInvalid
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry := r.generated[workspaceID][taskID][revision]
	if entry == nil {
		return GeneratedSnapshot{}, ErrNotFound
	}
	return cloneGenerated(entry), nil
}

func (r *Registry) ListGenerated(_ context.Context, workspaceID, taskID string) ([]GeneratedSnapshot, error) {
	if r == nil || workspaceID == "" || taskID == "" {
		return nil, ErrInvalid
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	entries := r.generated[workspaceID][taskID]
	result := make([]GeneratedSnapshot, 0, len(entries))
	for _, entry := range entries {
		result = append(result, cloneGenerated(entry))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Snapshot.Revision < result[j].Snapshot.Revision })
	return result, nil
}

func (r *Registry) ApproveGenerated(_ context.Context, request ApproveRequest) (GeneratedSnapshot, error) {
	if r == nil || request.WorkspaceID == "" || request.TaskID == "" || request.Revision == 0 || strings.TrimSpace(request.ApprovedBy) == "" || !validSHA(request.ExpectedSHA256) {
		return GeneratedSnapshot{}, ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.generated[request.WorkspaceID][request.TaskID][request.Revision]
	if entry == nil {
		return GeneratedSnapshot{}, ErrNotFound
	}
	if entry.Snapshot.SHA256 != request.ExpectedSHA256 {
		return GeneratedSnapshot{}, ErrRevisionConflict
	}
	if !validGenerated(entry.Snapshot) {
		return GeneratedSnapshot{}, ErrInvalid
	}
	if !entry.Approved {
		entry.Approved, entry.ApprovedBy, entry.ApprovedAt = true, strings.TrimSpace(request.ApprovedBy), r.now().UTC().Format(time.RFC3339)
		if err := r.flushLocked(); err != nil {
			return GeneratedSnapshot{}, err
		}
	}
	return cloneGenerated(entry), nil
}

func (r *Registry) ensureGenerated(workspaceID, taskID string) {
	if r.generated[workspaceID] == nil {
		r.generated[workspaceID] = map[string]map[uint64]*GeneratedSnapshot{}
	}
	if r.generated[workspaceID][taskID] == nil {
		r.generated[workspaceID][taskID] = map[uint64]*GeneratedSnapshot{}
	}
}

func validGenerated(snapshot flowplanner.Snapshot) bool {
	return snapshot.WorkspaceID != "" && snapshot.TaskID != "" && snapshot.Revision > 0 && flowplanner.VerifySnapshotDigest(snapshot) == nil
}

func cloneSnapshot(snapshot flowplanner.Snapshot) flowplanner.Snapshot {
	snapshot.WorkNodes = cloneStages(snapshot.WorkNodes)
	snapshot.ExecutionCapabilities = snapshot.ExecutionCapabilities.Clone()
	snapshot.AuthorizedAssets = append([]flowplanner.PlanningAssetReference(nil), snapshot.AuthorizedAssets...)
	snapshot.Planning = flowplanner.ClonePlanningRecord(snapshot.Planning)
	return snapshot
}

func cloneGenerated(entry *GeneratedSnapshot) GeneratedSnapshot {
	clone := *entry
	clone.Snapshot = cloneSnapshot(entry.Snapshot)
	return clone
}

func validSHA(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func cloneStages(worknodes []flowspec.WorkNode) []flowspec.WorkNode {
	result := make([]flowspec.WorkNode, len(worknodes))
	for i, worknode := range worknodes {
		result[i] = worknode
		result[i].DependsOn = append([]string(nil), worknode.DependsOn...)
		result[i].Inputs = append([]string(nil), worknode.Inputs...)
		result[i].Outputs = append([]string(nil), worknode.Outputs...)
		result[i].OutputContracts = cloneOutputContracts(worknode.OutputContracts)
		result[i].Skills = append([]string(nil), worknode.Skills...)
		result[i].MCP = append([]string(nil), worknode.MCP...)
		result[i].MCPAllowedTools = flowspec.CloneMCPAllowedTools(worknode.MCPAllowedTools)
		result[i].EmployeeMCPToolPolicies = mcpassetpolicy.CloneBindings(worknode.EmployeeMCPToolPolicies)
		result[i].Hooks = append([]executionmanifest.RuntimeHook(nil), worknode.Hooks...)
		result[i].Environment = append([]executionmanifest.EnvironmentVariable(nil), worknode.Environment...)
		result[i].Caches = append([]executionmanifest.VersionReference(nil), worknode.Caches...)
		result[i].Subagents = make([]executionmanifest.Subagent, len(worknode.Subagents))
		for index, subagent := range worknode.Subagents {
			subagent.Skills = append([]executionmanifest.VersionReference(nil), subagent.Skills...)
			subagent.MCPServers = append([]string(nil), subagent.MCPServers...)
			result[i].Subagents[index] = subagent
		}
		if worknode.Template != nil {
			ref := *worknode.Template
			if strings.TrimSpace(ref.Version) == "" {
				ref.Version = "latest"
			}
			result[i].Template = &ref
		}
	}
	return result
}

func cloneOutputContracts(contracts map[string]flowspec.ArtifactContract) map[string]flowspec.ArtifactContract {
	if len(contracts) == 0 {
		return nil
	}
	result := make(map[string]flowspec.ArtifactContract, len(contracts))
	for name, contract := range contracts {
		result[name] = contract
	}
	return result
}
