package personalmemory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/records"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
)

var ErrMemoryDisabled = errors.New("memory processing is disabled")

// StoreEngine 提交授权证据并直接在统一分层记忆存储中完成提炼、保存与幂等交付回执。
type StoreEngine struct {
	store   store.Store
	records *records.Store
	enabled func(context.Context) (bool, error)
}

// NewStoreEngine 构造原生记忆提炼引擎。
func NewStoreEngine(s store.Store, operations *records.Store) (*StoreEngine, error) {
	if s == nil || operations == nil {
		return nil, ErrInvalid
	}
	return &StoreEngine{store: s, records: operations}, nil
}

func (e *StoreEngine) SetEnabled(check func(context.Context) (bool, error)) { e.enabled = check }

func (e *StoreEngine) Enabled(ctx context.Context) (bool, error) {
	if e.enabled == nil {
		return true, nil
	}
	return e.enabled(ctx)
}

const taskMethodProfile = "task_method_v2"

type nativeDelivery struct {
	Profile     string   `json:"profile,omitempty"`
	Fingerprint string   `json:"fingerprint"`
	IDs         []string `json:"ids"`
}

func deliveryTarget(request DistillationRequest) store.Scope {
	if request.Target != nil {
		return request.Target.Normalize()
	}
	return personalScope(request.Job.UserID)
}

func deliverySignature(request DistillationRequest) (string, error) {
	contents, err := evidenceContents(request)
	if err != nil {
		return "", err
	}
	metadata, err := extractionMetadata(request)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal([]any{contents, metadata})
	if err != nil {
		return "", ErrInvalid
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func evidenceContents(request DistillationRequest) ([]string, error) {
	if request.Job.ID == "" || request.Job.UserID == "" || len(request.Evidence) == 0 || len(request.Evidence) > 32 {
		return nil, ErrInvalid
	}
	out := make([]string, 0, len(request.Evidence))
	for _, evidence := range request.Evidence {
		content := evidence.Title + "\n" + evidence.Content
		if evidence.UserID != request.Job.UserID || strings.TrimSpace(evidence.Content) == "" || len(content) > 64<<10 || containsSensitive(content) {
			return nil, ErrInvalid
		}
		out = append(out, content)
	}
	return out, nil
}

// Distill 用业务交付回执避免重试复活已删除的记忆；回执不保存正文。
func (e *StoreEngine) Distill(ctx context.Context, request DistillationRequest) ([]CandidateDraft, error) {
	fingerprint, err := deliverySignature(request)
	if err != nil {
		return nil, err
	}
	target := deliveryTarget(request)
	raw, _ := json.Marshal([]any{target, request.Job.ID})
	sum := sha256.Sum256(raw)
	key := hex.EncodeToString(sum[:])
	scope := projectmemory.Scope{UserID: request.Job.UserID, WorkspaceID: "delivery", ProjectID: "memory"}
	var drafts []CandidateDraft
	err = e.records.WithLock(ctx, "memory-delivery:"+key, func(recStore *records.Store) error {
		methodEvidence := request.TaskExecution || request.AutomationExecution
		ids, revision, err := deliveryForReplay(ctx, recStore, scope, key, fingerprint, methodEvidence)
		if err != nil {
			return err
		}
		if ids != nil {
			drafts, err = e.replayDelivery(ctx, target, ids)
			return err
		}
		drafts, err = e.infer(ctx, request, fingerprint)
		if err != nil {
			return err
		}
		receipt := nativeDelivery{Fingerprint: fingerprint, IDs: make([]string, 0, len(drafts))}
		commandKey := key
		if methodEvidence {
			receipt.Profile = taskMethodProfile
			commandKey += ":" + taskMethodProfile
		}
		for _, draft := range drafts {
			receipt.IDs = append(receipt.IDs, draft.NativeID)
		}
		payload, _ := json.Marshal(receipt)
		_, err = recStore.ApplyProjectMemory(ctx, projectmemory.Command{
			Operation:        "project.memory.upsert",
			Scope:            scope,
			Memory:           api.ProjectMemory{ID: key, Content: string(payload)},
			ExpectedRevision: revision,
			IdempotencyKey:   commandKey,
		})
		return err
	})
	return drafts, err
}

func deliveryForReplay(ctx context.Context, recStore *records.Store, scope projectmemory.Scope, key, fingerprint string, taskExecution bool) ([]string, uint64, error) {
	row, err := recStore.Get(ctx, scope, key)
	if errors.Is(err, projectmemory.ErrNotFound) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	var receipt nativeDelivery
	if json.Unmarshal([]byte(row.Content), &receipt) != nil || receipt.IDs == nil {
		return nil, 0, ErrInvalid
	}
	if receipt.Fingerprint != fingerprint {
		return nil, 0, ErrRevisionConflict
	}
	if taskExecution && len(receipt.IDs) == 0 && (receipt.Profile == "" || receipt.Profile == "task_method_v1") {
		return nil, row.Revision, nil
	}
	return receipt.IDs, row.Revision, nil
}

func (e *StoreEngine) replayDelivery(ctx context.Context, target store.Scope, ids []string) ([]CandidateDraft, error) {
	drafts := []CandidateDraft{}
	for _, id := range ids {
		doc, err := e.store.GetByID(ctx, target, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		drafts = append(drafts, draftFromDocument(doc))
	}
	return drafts, nil
}

func (e *StoreEngine) infer(ctx context.Context, request DistillationRequest, fingerprint string) ([]CandidateDraft, error) {
	enabled, err := e.Enabled(ctx)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, ErrMemoryDisabled
	}
	target := deliveryTarget(request)
	docs, err := e.findOrWriteDocs(ctx, target, request, fingerprint)
	if err != nil {
		return nil, err
	}
	drafts := make([]CandidateDraft, 0, len(docs))
	for _, doc := range docs {
		draft := draftFromDocument(doc)
		if ValidateMemoryContent(draft.Title, draft.Content) != nil {
			return nil, errors.Join(ErrInvalid, e.store.Delete(ctx, target, doc.ID, doc.Revision, store.Actor{ID: request.Job.UserID, Role: "system"}))
		}
		drafts = append(drafts, draft)
	}
	return drafts, nil
}

func (e *StoreEngine) findOrWriteDocs(ctx context.Context, target store.Scope, request DistillationRequest, fingerprint string) ([]store.Document, error) {
	prior, err := e.listByDeliveryID(ctx, target, request.Job.ID, fingerprint)
	if err != nil || len(prior) > 0 {
		return prior, err
	}
	contents, metadata, err := prepareDistillBatch(request, fingerprint)
	if err != nil {
		return nil, err
	}
	docs := make([]store.Document, 0, len(contents))
	isMethod := request.TaskExecution || request.AutomationExecution
	for i, text := range contents {
		saved, err := e.writeDistilledDoc(ctx, target, request.Job.UserID, request.Evidence[i], text, metadata, isMethod)
		if err != nil {
			return nil, err
		}
		docs = append(docs, saved)
	}
	return docs, nil
}

func prepareDistillBatch(request DistillationRequest, fingerprint string) ([]string, map[string]any, error) {
	contents, err := evidenceContents(request)
	if err != nil {
		return nil, nil, err
	}
	metadata, err := extractionMetadata(request)
	if err != nil {
		return nil, nil, err
	}
	if request.TaskExecution || request.AutomationExecution {
		metadata["extraction_profile"] = taskMethodProfile
	}
	metadata["delivery_digest"] = fingerprint
	metadata["enabled"] = true
	metadata["stage"] = "ready"
	return contents, metadata, nil
}

func (e *StoreEngine) writeDistilledDoc(
	ctx context.Context,
	target store.Scope,
	userID string,
	ev MemoryEvidence,
	text string,
	metadata map[string]any,
	isMethod bool,
) (store.Document, error) {
	docID := uuid.NewString()
	memType := store.TypeFact
	vpath := "topics/distilled-" + docID + ".md"
	if isMethod {
		memType = store.TypeMethod
		vpath = "methods/distilled-" + docID + ".md"
	}
	reviewState := store.ReviewNone
	if rs, _ := metadata["review_state"].(string); rs != "" {
		reviewState = store.ReviewState(rs)
	}
	saved, err := e.store.Upsert(ctx, store.UpsertCommand{
		Scope: target,
		Actor: store.Actor{ID: userID, Role: "system"},
		Event: "DISTILL",
		Document: store.Document{
			ID:           docID,
			Level:        store.LevelTopic,
			VirtualPath:  vpath,
			Title:        strings.TrimSpace(ev.Title),
			Type:         memType,
			Status:       store.StatusActive,
			ReviewState:  reviewState,
			TrustTier:    store.TrustTaskEvidence,
			Enabled:      true,
			BodyMarkdown: strings.TrimSpace(text),
			Metadata:     maps.Clone(metadata),
			ExpiresAt:    ev.ExpiresAt,
		},
	})
	if err != nil {
		return store.Document{}, storeError(err)
	}
	return saved, nil
}

func (e *StoreEngine) listByDeliveryID(ctx context.Context, target store.Scope, jobID, fingerprint string) ([]store.Document, error) {
	var matched []store.Document
	cursor := ""
	for {
		page, err := e.store.ListPage(ctx, target, store.ListQuery{
			Cursor:         cursor,
			Size:           store.DefaultListPageSize,
			Filters:        map[string]any{"delivery_id": jobID},
			IncludePending: true,
			IncludeHidden:  true,
		})
		if err != nil {
			return nil, err
		}
		for _, doc := range page.Items {
			if doc.Metadata["delivery_id"] != jobID {
				continue
			}
			if doc.Metadata["delivery_digest"] != fingerprint {
				return nil, ErrRevisionConflict
			}
			matched = append(matched, doc)
		}
		if page.NextCursor == "" {
			return matched, nil
		}
		cursor = page.NextCursor
	}
}

func extractionMetadata(request DistillationRequest) (map[string]any, error) {
	if len(request.Evidence) == 0 {
		return nil, ErrInvalid
	}
	metadata := map[string]any{}
	maps.Copy(metadata, request.Metadata)
	metadata["enabled"] = false
	metadata["stage"] = "pending"
	metadata["delivery_id"] = request.Job.ID
	metadata["evidence_ids"] = request.Job.EvidenceIDs
	if len(request.Evidence) == 1 && metadata["source"] == nil && request.Evidence[0].Source.Kind != "" {
		source := request.Evidence[0].Source
		if source.WorkspaceID == "" {
			source.WorkspaceID = request.Job.WorkspaceID
		}
		metadata["source"] = source
	}
	expiration := expirationDate(request.Evidence[0].ExpiresAt)
	for _, evidence := range request.Evidence[1:] {
		if expirationDate(evidence.ExpiresAt) != expiration {
			return nil, ErrInvalid
		}
	}
	metadata["expiration_date"] = expiration
	return metadata, nil
}

func draftFromDocument(doc store.Document) CandidateDraft {
	title := strings.TrimSpace(doc.Title)
	if title == "" {
		firstLine := []rune(strings.SplitN(doc.BodyMarkdown, "\n", 2)[0])
		if len(firstLine) > 50 {
			firstLine = firstLine[:50]
		}
		title = string(firstLine)
	}
	return CandidateDraft{
		NativeID:       doc.ID,
		NativeRevision: projectmemory.RevisionTime(doc.UpdatedAt),
		Category:       CategoryExpertise,
		Title:          title,
		Content:        doc.BodyMarkdown,
	}
}

func recordsNewUUID() string { return uuid.NewString() }

// SourceLoader 在业务 Outbox 消费时重新授权并读取引用；不保存原始聊天副本。
type SourceLoader interface {
	LoadEvidence(context.Context, MemoryEvidence) (string, error)
}

func WithEngine(engine *StoreEngine) Option {
	return func(s *service) error {
		if engine == nil {
			return ErrInvalid
		}
		s.engine = engine
		return nil
	}
}

func SetSourceLoader(target Service, loader SourceLoader) error {
	s, ok := target.(*service)
	if !ok || loader == nil {
		return ErrInvalid
	}
	s.sourceLoader = loader
	return nil
}
