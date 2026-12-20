package workflowmemory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

const (
	APIVersion           = "fusion.io/v1alpha1"
	Kind                 = "MemoryContribution"
	ArtifactName         = "memory-contribution.json"
	maxContributionBytes = 8 << 10
	maxContributionItems = 12
	maxSourceArtifacts   = 32
)

var ErrInvalidContribution = errors.New("invalid Workflow Memory Contribution")

type PersonalMemory interface {
	Overview(context.Context, identity.Principal) (personalmemory.Overview, error)
	CreateSnapshot(context.Context, identity.Principal, personalmemory.CreateSnapshotRequest) (personalmemory.Snapshot, error)
	CaptureEvidence(context.Context, identity.Principal, personalmemory.CaptureEvidenceRequest) (personalmemory.MemoryEvidence, error)
}

type Bridge interface {
	FreezeTaskContext(context.Context, FreezeTaskContextRequest) (personalmemory.Snapshot, error)
	FreezeProjectTaskContext(context.Context, FreezeProjectTaskContextRequest) (taskcontract.ProjectMemorySnapshot, error)
	CaptureTaskContribution(context.Context, CaptureTaskContributionRequest) (CaptureReceipt, error)
}

type bridge struct {
	memory    PersonalMemory
	projects  projectmemory.Backend
	distiller projectmemoryDistiller
}

func New(memory PersonalMemory) (Bridge, error) {
	if memory == nil {
		return nil, personalmemory.ErrInvalid
	}
	return &bridge{memory: memory}, nil
}

// NewWithProjectMemory 保留既有个人记忆 Bridge，同时为带 ProjectID 的 Task
// 增加独立项目范围。项目后端缺席时，项目 Task 的冻结会失败而不会退回个人记忆。
func NewWithProjectMemory(memory PersonalMemory, projects projectmemory.Backend) (Bridge, error) {
	value, err := New(memory)
	if err != nil || projects == nil {
		return nil, personalmemory.ErrInvalid
	}
	return &bridge{memory: value.(*bridge).memory, projects: projects}, nil
}

// NewWithProjectMemoryDistiller 让项目 evidence 在没有显式候选时交给 Mem0
// 等实现提炼；引擎为 nil 时 evidence 仍可审计，但不会虚构候选。
func NewWithProjectMemoryDistiller(memory PersonalMemory, projects projectmemory.Backend, distiller projectmemoryDistiller) (Bridge, error) {
	value, err := NewWithProjectMemory(memory, projects)
	if err != nil {
		return nil, err
	}
	bridge := value.(*bridge)
	bridge.distiller = distiller
	return bridge, nil
}

type FreezeTaskContextRequest struct {
	Principal identity.Principal
	TaskID    string
	Query     string
	ProfileID string
}

func (b *bridge) FreezeTaskContext(ctx context.Context, request FreezeTaskContextRequest) (personalmemory.Snapshot, error) {
	request.TaskID, request.Query, request.ProfileID = strings.TrimSpace(request.TaskID), strings.TrimSpace(request.Query), strings.TrimSpace(request.ProfileID)
	if request.TaskID == "" || request.Query == "" {
		return personalmemory.Snapshot{}, personalmemory.ErrInvalid
	}
	return b.memory.CreateSnapshot(ctx, request.Principal, personalmemory.CreateSnapshotRequest{ProfileID: request.ProfileID, Query: request.Query, Scope: personalmemory.ScopeTask, ScopeID: request.TaskID})
}

type ContributionArtifact struct {
	WorkNodeID string
	Attempt    int
	SHA256     string
	Content    []byte
}

type CaptureTaskContributionRequest struct {
	Principal           identity.Principal
	TaskID              string
	WorkspaceID         string
	ProjectID           string
	FlowID              string
	ExecutionGeneration int
	Contributions       []ContributionArtifact
}

type CaptureReceipt struct {
	IdempotencyKey string               `json:"idempotencyKey"`
	Disabled       bool                 `json:"disabled"`
	EvidenceCount  int                  `json:"evidenceCount"`
	CandidateCount int                  `json:"candidateCount"`
	Results        []ContributionResult `json:"results,omitempty"`
}

// ContributionResult 只包含已保存的可见经验元数据，不携带 Evidence 或聊天正文。
type ContributionResult struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Revision  uint64 `json:"revision"`
	State     string `json:"state"`
	Scope     string `json:"scope"`
	ProjectID string `json:"projectId,omitempty"`
}

type contribution struct {
	APIVersion      string           `json:"apiVersion"`
	Kind            string           `json:"kind"`
	Summary         string           `json:"summary"`
	Evidence        []evidence       `json:"evidence,omitempty"`
	Candidates      []candidate      `json:"candidates,omitempty"`
	SourceArtifacts []sourceArtifact `json:"sourceArtifacts,omitempty"`
}

type evidence struct {
	Title   string `json:"title"`
	Content string `json:"content"`
}

type candidate struct {
	Category   personalmemory.Category `json:"category"`
	Title      string                  `json:"title"`
	Content    string                  `json:"content"`
	Confidence float64                 `json:"confidence"`
}

type sourceArtifact struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

type decodedArtifact struct {
	artifact   ContributionArtifact
	document   contribution
	normalized []byte
}

func (b *bridge) CaptureTaskContribution(ctx context.Context, request CaptureTaskContributionRequest) (CaptureReceipt, error) {
	request.TaskID, request.WorkspaceID, request.ProjectID, request.FlowID = strings.TrimSpace(request.TaskID), strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ProjectID), strings.TrimSpace(request.FlowID)
	if request.TaskID == "" || request.WorkspaceID == "" || request.ExecutionGeneration < 1 || request.Principal.SubjectID == "" || len(request.Contributions) == 0 || len(request.Contributions) > maxContributionItems {
		return CaptureReceipt{}, ErrInvalidContribution
	}
	decoded := make([]decodedArtifact, 0, len(request.Contributions))
	for _, artifact := range request.Contributions {
		document, normalized, decodeErr := decodeContribution(artifact.Content)
		if decodeErr != nil {
			return CaptureReceipt{}, decodeErr
		}
		artifact.WorkNodeID, artifact.SHA256 = strings.TrimSpace(artifact.WorkNodeID), strings.TrimSpace(artifact.SHA256)
		if artifact.WorkNodeID == "" || artifact.Attempt < 1 || artifact.SHA256 == "" {
			return CaptureReceipt{}, ErrInvalidContribution
		}
		decoded = append(decoded, decodedArtifact{artifact: artifact, document: document, normalized: normalized})
	}
	if strings.TrimSpace(request.ProjectID) != "" {
		return b.captureProjectContribution(ctx, request, decoded)
	}
	overview, err := b.memory.Overview(ctx, request.Principal)
	if err != nil {
		return CaptureReceipt{}, err
	}
	receipt := CaptureReceipt{IdempotencyKey: contributionSetKey(request)}
	if overview.Settings.WorkflowLearningPaused {
		receipt.Disabled = true
		return receipt, nil
	}
	for _, value := range decoded {
		artifact, document, normalized := value.artifact, value.document, value.normalized
		idempotencyKey := contributionKey(request.TaskID, request.ExecutionGeneration, artifact.SHA256)
		source := personalmemory.Source{Kind: "workflow", Label: "Workflow Task", URI: fmt.Sprintf("task:%s/worknode:%s/attempt:%d", request.TaskID, artifact.WorkNodeID, artifact.Attempt)}
		captured, captureErr := b.memory.CaptureEvidence(ctx, request.Principal, personalmemory.CaptureEvidenceRequest{WorkspaceID: request.WorkspaceID, IdempotencyKey: idempotencyKey, Scope: personalmemory.ScopeTask, ScopeID: request.TaskID, Title: contributionTitle(document), Content: string(normalized), Source: source})
		if captureErr != nil {
			return receipt, captureErr
		}
		receipt.EvidenceCount++
		for _, ref := range captured.Results {
			receipt.Results = append(receipt.Results, ContributionResult{ID: ref.ID, Title: ref.Title, Revision: ref.Revision, State: "active", Scope: "personal"})
		}
		receipt.CandidateCount += len(captured.Results)

	}
	return receipt, nil
}

func decodeContribution(content []byte) (contribution, []byte, error) {
	if len(content) == 0 || len(content) > maxContributionBytes {
		return contribution{}, nil, ErrInvalidContribution
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	var value contribution
	if err := decoder.Decode(&value); err != nil {
		return contribution{}, nil, ErrInvalidContribution
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return contribution{}, nil, ErrInvalidContribution
	}
	value.Summary = strings.TrimSpace(value.Summary)
	if value.APIVersion != APIVersion || value.Kind != Kind || value.Summary == "" || len(value.Evidence) > maxContributionItems || len(value.Candidates) > maxContributionItems || len(value.SourceArtifacts) > maxSourceArtifacts {
		return contribution{}, nil, ErrInvalidContribution
	}
	for index := range value.Evidence {
		value.Evidence[index].Title, value.Evidence[index].Content = strings.TrimSpace(value.Evidence[index].Title), strings.TrimSpace(value.Evidence[index].Content)
		if value.Evidence[index].Title == "" || value.Evidence[index].Content == "" {
			return contribution{}, nil, ErrInvalidContribution
		}
	}
	for index := range value.Candidates {
		item := &value.Candidates[index]
		item.Title, item.Content = strings.TrimSpace(item.Title), strings.TrimSpace(item.Content)
		if item.Title == "" || item.Content == "" || item.Confidence <= 0 || item.Confidence > 1 || (item.Category != personalmemory.CategoryPreference && item.Category != personalmemory.CategoryExpertise && item.Category != personalmemory.CategoryIdentityGoal) {
			return contribution{}, nil, ErrInvalidContribution
		}
	}
	for index := range value.SourceArtifacts {
		item := &value.SourceArtifacts[index]
		item.Name, item.SHA256 = strings.TrimSpace(item.Name), strings.TrimSpace(item.SHA256)
		if item.Name == "" || item.SHA256 == "" || item.Name == ArtifactName {
			return contribution{}, nil, ErrInvalidContribution
		}
	}
	normalized, err := json.Marshal(value)
	if err != nil || len(normalized) > maxContributionBytes {
		return contribution{}, nil, ErrInvalidContribution
	}
	return value, normalized, nil
}

func contributionTitle(value contribution) string {
	if len(value.Evidence) > 0 {
		return value.Evidence[0].Title
	}
	return "Workflow Task contribution"
}

func contributionKey(taskID string, generation int, digest string) string {
	value := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s", taskID, generation, digest)))
	return "workflow-task:" + hex.EncodeToString(value[:16])
}

func contributionSetKey(request CaptureTaskContributionRequest) string {
	digests := make([]string, 0, len(request.Contributions))
	for _, artifact := range request.Contributions {
		digests = append(digests, strings.TrimSpace(artifact.SHA256))
	}
	sort.Strings(digests)
	value := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s", request.TaskID, request.ExecutionGeneration, strings.Join(digests, "\x00"))))
	return "workflow-task-set:" + hex.EncodeToString(value[:16])
}
