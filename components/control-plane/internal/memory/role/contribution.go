package rolememory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

type ContributionSource struct {
	SessionID      string `json:"sessionId"`
	InvocationID   string `json:"invocationId"`
	ConversationID string `json:"conversationId"`
	TurnID         string `json:"turnId"`
	Frame          Frame  `json:"frame"`
	SnapshotDigest string `json:"snapshotDigest"`
	Text           string `json:"text"`
}

type ContributionSources interface {
	ResolveContribution(context.Context, identity.Principal, string, string) (ContributionSource, error)
}
type ContributionPrincipals interface {
	ResolveActivePrincipal(context.Context, string) (identity.Principal, error)
}

// ContributionLearning 读取当前用户的全局工作流学习开关，依赖失败时不学习。
type ContributionLearning interface {
	WorkflowLearningPaused(context.Context, identity.Principal) (bool, error)
}

var ErrLearningPaused = errors.New("role memory learning paused")

type ContributionConfig struct {
	Enabled    func(context.Context) (bool, error)
	Learning   ContributionLearning
	Store      *Store
	Sources    ContributionSources
	Principals ContributionPrincipals
	Distiller  personalmemory.Distiller
}

// ContributionReceipt 与证据、候选同存于角色业务记录中；经验正文只有 Mem0 一份权威。
// 队列、固定候选、逐项幂等提交分开，Mem0 故障和人工墓碑均不会改写业务执行结果。
type ContributionReceipt struct {
	revision     uint64
	ID           string                          `json:"id"`
	Source       ContributionSource              `json:"source"`
	SourceDigest string                          `json:"sourceDigest"`
	Phase        string                          `json:"phase"`
	Drafts       []personalmemory.CandidateDraft `json:"drafts,omitempty"`
	EntryIDs     []string                        `json:"entryIds,omitempty"`
	Skipped      int                             `json:"skipped"`
	Attempts     uint64                          `json:"attempts"`
	AvailableAt  time.Time                       `json:"availableAt"`
	CreatedAt    time.Time                       `json:"createdAt"`
	UpdatedAt    time.Time                       `json:"updatedAt"`
}

type Contributions struct{ cfg ContributionConfig }

func (s *Contributions) QueueOwner(ctx context.Context, owner, session, invocation string) (ContributionReceipt, error) {
	p, err := s.cfg.Principals.ResolveActivePrincipal(ctx, owner)
	if err != nil {
		return ContributionReceipt{}, err
	}
	if p.SubjectID != owner {
		return ContributionReceipt{}, ErrForbidden
	}
	return s.Queue(ctx, p, session, invocation)
}

func contributionID(owner, invocation string) string {
	sum := sha256.Sum256([]byte(owner + "\x00" + invocation))
	return "role-contribution-" + hex.EncodeToString(sum[:])
}
func contributionScope(source ContributionSource) Scope {
	return Scope{AgentID: source.Frame.AgentID, Kind: KindBusiness, Audience: source.Frame.Audience, WorkspaceID: source.Frame.WorkspaceID, ProjectID: source.Frame.ProjectID}
}

func NewContributions(cfg ContributionConfig) (*Contributions, error) {
	if cfg.Store == nil || cfg.Sources == nil || cfg.Principals == nil || cfg.Distiller == nil || cfg.Learning == nil {
		return nil, ErrInvalid
	}
	return &Contributions{cfg: cfg}, nil
}
func contributionRecords() projectmemory.Scope {
	return projectmemory.Scope{UserID: "platform", WorkspaceID: "execution", ProjectID: "role-learning"}
}
func (s *Contributions) Queue(ctx context.Context, p identity.Principal, session, invocation string) (ContributionReceipt, error) {
	if _, err := admitPrincipal(p); err != nil {
		return ContributionReceipt{}, err
	}
	if !validContributionIdentity(session, invocation) {
		return ContributionReceipt{}, ErrInvalid
	}
	source, err := s.cfg.Sources.ResolveContribution(ctx, p, session, invocation)
	if err != nil {
		return ContributionReceipt{}, err
	}
	if err = validateContribution(source, p, session, invocation, s.cfg.Store.groups != nil); err != nil {
		return ContributionReceipt{}, err
	}
	if _, err = s.cfg.Store.prepare(ctx, p, ActionWrite, contributionScope(source)); err != nil {
		return ContributionReceipt{}, err
	}
	if err = s.learningAllowed(ctx, p, source.Frame.AgentID); err != nil {
		return ContributionReceipt{}, err
	}
	id := contributionID(p.SubjectID, invocation)
	if prior, err := s.read(ctx, id); err == nil {
		return prior, nil
	} else if !errors.Is(err, ErrNotFound) {
		return ContributionReceipt{}, err
	}
	raw, _ := json.Marshal(source)
	digest := sha256.Sum256(raw)
	source.Text = ""
	now := time.Now().UTC()
	receipt := ContributionReceipt{ID: id, Source: source, SourceDigest: hex.EncodeToString(digest[:]), Phase: "queued", CreatedAt: now, UpdatedAt: now, AvailableAt: now}
	if err = s.write(ctx, &receipt); errors.Is(err, ErrConflict) {
		return s.read(ctx, id)
	}
	return receipt, err
}
func (s *Contributions) read(ctx context.Context, id string) (ContributionReceipt, error) {
	rows, err := s.cfg.Store.records.ListProjectMemories(ctx, contributionRecords(), true)
	if err != nil {
		return ContributionReceipt{}, err
	}
	for _, row := range rows {
		if row.ID != id {
			continue
		}
		var value ContributionReceipt
		if json.Unmarshal([]byte(row.Content), &value) != nil {
			return value, ErrUnavailable
		}
		value.revision = row.Revision
		return value, nil
	}
	return ContributionReceipt{}, ErrNotFound
}
func (s *Contributions) write(ctx context.Context, value *ContributionReceipt) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	row, err := s.cfg.Store.records.ApplyProjectMemory(ctx, projectmemory.Command{Operation: "project.memory.upsert", Scope: contributionRecords(), Memory: api.ProjectMemory{ID: value.ID, Content: string(raw)}, ExpectedRevision: value.revision, IdempotencyKey: fmt.Sprintf("%s:%d", value.ID, value.revision)})
	if err != nil {
		return mapBackendError(err)
	}
	value.revision = row.Revision
	return nil
}
func (s *Contributions) Sync(ctx context.Context) error {
	if err := s.requireEngineEnabled(ctx); err != nil {
		if errors.Is(err, ErrLearningPaused) {
			return nil
		}
		return err
	}
	rows, err := s.cfg.Store.records.ListProjectMemories(ctx, contributionRecords(), true)
	if err != nil {
		return err
	}
	var joined error
	processed := 0
	for _, row := range rows {
		var receipt ContributionReceipt
		if json.Unmarshal([]byte(row.Content), &receipt) != nil {
			return ErrUnavailable
		}
		if receipt.Phase == "completed" || receipt.AvailableAt.After(time.Now()) {
			continue
		}
		if processed >= 16 {
			break
		}
		processed++
		if err = s.process(ctx, row.ID); reportContributionError(err) {
			joined = errors.Join(joined, err)
		}
	}
	return joined
}
func (s *Contributions) process(ctx context.Context, id string) error {
	r, err := s.read(ctx, id)
	if err != nil || r.Phase == "completed" || r.AvailableAt.After(time.Now()) {
		return err
	}
	r.AvailableAt = time.Now().Add(3 * time.Minute)
	if err = s.write(ctx, &r); err != nil {
		return err
	}
	p, scope, err := s.authorizeDelivery(ctx, r)
	if err != nil {
		return err
	}
	source, err := s.cfg.Sources.ResolveContribution(ctx, p, r.Source.SessionID, r.Source.InvocationID)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(source)
	digest := sha256.Sum256(raw)
	if hex.EncodeToString(digest[:]) != r.SourceDigest {
		return ErrConflict
	}
	target := projectmemory.StoreScope(scope.storage())
	drafts, err := s.cfg.Distiller.Distill(ctx, personalmemory.DistillationRequest{Target: &target, Job: personalmemory.DistillationJob{ID: r.ID, UserID: p.SubjectID, WorkspaceID: source.Frame.WorkspaceID, EvidenceIDs: []string{r.ID}}, Evidence: []personalmemory.MemoryEvidence{{ID: r.ID, UserID: p.SubjectID, Title: "角色执行结果", Content: source.Text, Source: personalmemory.Source{Kind: "role_invocation", URI: "conversation:" + source.ConversationID + "/turn:" + source.TurnID}}}})
	if err != nil {
		return err
	}
	for _, draft := range drafts {
		r.EntryIDs = append(r.EntryIDs, draft.NativeID)
	}
	r.Phase = "completed"
	r.UpdatedAt = time.Now().UTC()
	return s.write(ctx, &r)
}
func (s *Contributions) Run(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.Sync(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("role memory learning pending", "reason", "dependency_unavailable")
			}
		}
	}
}
func (s *Contributions) learningAllowed(ctx context.Context, p identity.Principal, agent string) error {
	settings, err := s.cfg.Store.Settings(ctx, p, agent)
	if err != nil {
		return err
	}
	if settings.AutoLearningPaused {
		return ErrLearningPaused
	}
	paused, err := s.cfg.Learning.WorkflowLearningPaused(ctx, p)
	if err != nil {
		return err
	}
	if paused {
		return ErrLearningPaused
	}
	return nil
}

// requireEngineEnabled 在读取/修改收据前检查部署和持久开关，暂停不扣尝试预算。
func (s *Contributions) requireEngineEnabled(ctx context.Context) error {
	if s.cfg.Enabled == nil {
		return nil
	}
	enabled, err := s.cfg.Enabled(ctx)
	if err != nil {
		return err
	}
	if !enabled {
		return ErrLearningPaused
	}
	return nil
}

func validateContribution(source ContributionSource, p identity.Principal, session, invocation string, groups bool) error {
	if source.SessionID != session || source.InvocationID != invocation || source.Frame.OwnerID != p.SubjectID || !validIdentifier(source.ConversationID) || !validIdentifier(source.TurnID) || source.SnapshotDigest == "" {
		return ErrForbidden
	}
	if _, _, err := source.Frame.scopes(groups); err != nil {
		return err
	}
	if personalmemory.ValidateMemoryContent("角色执行结果", source.Text) != nil {
		return ErrInvalid
	}
	return nil
}

func (s *Contributions) authorizeDelivery(ctx context.Context, r ContributionReceipt) (identity.Principal, Scope, error) {
	p, err := s.cfg.Principals.ResolveActivePrincipal(ctx, r.Source.Frame.OwnerID)
	if err != nil {
		return p, Scope{}, err
	}
	if p.SubjectID != r.Source.Frame.OwnerID {
		return p, Scope{}, ErrForbidden
	}
	scope := contributionScope(r.Source)
	if _, err = s.cfg.Store.prepare(ctx, p, ActionWrite, scope); err != nil {
		return p, Scope{}, err
	}
	if err = s.learningAllowed(ctx, p, scope.AgentID); err != nil {
		return p, Scope{}, err
	}
	return p, scope, nil
}

func validContributionIdentity(session, invocation string) bool {
	return validIdentifier(session) && validIdentifier(invocation)
}
func reportContributionError(err error) bool {
	return err != nil && !errors.Is(err, ErrConflict) && !errors.Is(err, ErrLearningPaused)
}
