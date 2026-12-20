package employeelearning

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sort"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/records"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
)

func experienceScope(owner, emp string, v employee.ExecutionScope) store.Scope {
	audienceKind := "personal"
	audienceID := ""
	if v.AudienceKind == "group" {
		audienceKind = "group"
		audienceID = "group:" + v.AudienceID
	}
	return store.Scope{
		Owner:        owner,
		Agent:        emp,
		Workspace:    v.WorkspaceID,
		Project:      v.ProjectID,
		AudienceKind: audienceKind,
		AudienceID:   audienceID,
		Kind:         "employee",
	}.Normalize()
}

func decodeExperience(doc store.Document) (StoredExperience, error) {
	var value StoredExperience
	if rawMap, ok := doc.Metadata["employee"]; ok {
		raw, err := json.Marshal(rawMap)
		if err != nil {
			return value, err
		}
		if err = json.Unmarshal(raw, &value); err != nil {
			return value, err
		}
	}
	if value.Experience.EmployeeID == "" {
		return value, employee.ErrNotReady
	}
	value.Experience.ID = doc.ID
	value.Experience.Content = doc.BodyMarkdown
	value.Experience.UpdatedAt = doc.UpdatedAt
	if value.Experience.UpdatedAt.IsZero() {
		value.Experience.UpdatedAt = doc.CreatedAt
	}
	value.Experience.Revision = doc.Revision
	return value, nil
}

func (s *Service) listAllAgentDocs(ctx context.Context, owner, emp string) ([]store.Document, error) {
	var out []store.Document
	cursor := ""
	for {
		page, err := s.cfg.Memory.ListAgentPage(ctx, owner, emp, "employee", store.ListQuery{
			Cursor:         cursor,
			Size:           store.DefaultListPageSize,
			IncludeExpired: true,
			IncludeHidden:  true,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == "" {
			return out, nil
		}
		cursor = page.NextCursor
	}
}

func (s *Service) listExperience(ctx context.Context, p iam.Principal, emp string) ([]api.ProjectMemory, error) {
	docs, err := s.listAllAgentDocs(ctx, p.SubjectID, emp)
	if err != nil {
		return nil, err
	}
	out := []api.ProjectMemory{}
	for _, doc := range docs {
		row, err := experienceRow(doc)
		if errors.Is(err, employee.ErrNotReady) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, nil
}

func (s *Service) writeExperience(ctx context.Context, p iam.Principal, emp, id string, value StoredExperience, expected uint64) (api.ProjectMemory, error) {
	if value.Experience.EmployeeID != emp {
		return api.ProjectMemory{}, employee.ErrForbidden
	}
	v := value.Experience
	target := experienceScope(p.SubjectID, emp, employee.ExecutionScope{
		WorkspaceID:  v.WorkspaceID,
		ProjectID:    v.ProjectID,
		AudienceKind: v.AudienceKind,
		AudienceID:   v.AudienceID,
	})
	projection := value
	projection.Experience.Content = ""
	metadata := map[string]any{"employee": projection, "enabled": !value.Excluded}
	current, err := s.experienceForWrite(ctx, p, emp, id, target)
	if err != nil {
		return api.ProjectMemory{}, err
	}

	replay, err := experienceWriteReplay(current, value, expected)
	if err != nil || replay != nil {
		if replay != nil {
			return *replay, err
		}
		return api.ProjectMemory{}, err
	}
	metadata["origin_id"] = id
	if origin, ok := current.Metadata["origin_id"]; ok {
		metadata["origin_id"] = origin
	}
	saved, err := s.persistNativeExperience(ctx, target, current, value, metadata)
	if err != nil {
		return api.ProjectMemory{}, err
	}
	return experienceRow(saved)
}

// Recall 在原生分区中按当前任务检索；管理列表不作为执行输入。
func (s *Service) Recall(ctx context.Context, p iam.Principal, q employee.ExperienceQuery, query string) ([]employee.Experience, error) {
	if err := s.audience(ctx, p, q.ExecutionScope); err != nil {
		return nil, err
	}
	if err := s.access(ctx, p, q.EmployeeID, q.WorkspaceID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(query) == "" {
		return []employee.Experience{}, nil
	}
	rows, err := s.searchExperience(ctx, p, q, query)
	if err != nil {
		return nil, err
	}
	values, err := s.filterExperience(ctx, p, q, false, rows)
	if err != nil {
		return nil, err
	}
	return s.selectExperienceInputs(ctx, p, q.EmployeeID, values)
}

func experienceSearchScopes(q employee.ExperienceQuery) []employee.ExecutionScope {
	scopes := []employee.ExecutionScope{q.ExecutionScope}
	if q.AudienceKind != "group" {
		scopes = append(scopes, employee.ExecutionScope{})
		if q.WorkspaceID != "" && q.ProjectID != "" {
			scopes = append(scopes, employee.ExecutionScope{WorkspaceID: q.WorkspaceID})
		}
	}
	return scopes
}

type scoredExperienceCandidate struct {
	doc       store.Document
	score     float64
	scopeRank int
	itemRank  int
}

func (s *Service) searchExperience(ctx context.Context, p iam.Principal, q employee.ExperienceQuery, query string) ([]api.ProjectMemory, error) {
	scopes := experienceSearchScopes(q)
	if ms, ok := s.cfg.Memory.(store.MultiScopeSearcher); ok {
		return s.searchExperienceMultiScope(ctx, ms, p.SubjectID, q.EmployeeID, scopes, query)
	}
	batches := make([][]store.SearchHit, len(scopes))
	errs := make([]error, len(scopes))
	searchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	for idx, sc := range scopes {
		wg.Add(1)
		go func(i int, target employee.ExecutionScope) {
			defer wg.Done()
			hits, err := s.cfg.Memory.Search(searchCtx, store.SearchQuery{
				Scope:  experienceScope(p.SubjectID, q.EmployeeID, target),
				Query:  query,
				TopK:   24,
				Levels: []store.Level{store.LevelTopic},
			})
			if err != nil {
				errs[i] = err
				cancel()
				return
			}
			batches[i] = hits
		}(idx, sc)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return mergeScoredExperiences(batches)
}

func (s *Service) searchExperienceMultiScope(
	ctx context.Context,
	ms store.MultiScopeSearcher,
	subjectID, employeeID string,
	scopes []employee.ExecutionScope,
	query string,
) ([]api.ProjectMemory, error) {
	mounts := make([]store.MountPoint, 0, len(scopes))
	for idx, sc := range scopes {
		mounts = append(mounts, store.MountPoint{
			Scope:      experienceScope(subjectID, employeeID, sc),
			ScopeLevel: idx,
			ReadOnly:   idx > 0,
		})
	}
	hits, err := ms.SearchMultiScope(ctx, store.MultiScopeQuery{
		Mounts: mounts,
		Query:  query,
		TopK:   24,
		Levels: []store.Level{store.LevelTopic},
	})
	if err != nil {
		return nil, err
	}
	candidates := make([]scoredExperienceCandidate, 0, len(hits))
	for idx, h := range hits {
		candidates = append(candidates, scoredExperienceCandidate{
			doc: h.Document, score: h.Score, scopeRank: h.ScopeLevel, itemRank: idx,
		})
	}
	return projectScoredCandidates(candidates)
}

func mergeScoredExperiences(batches [][]store.SearchHit) ([]api.ProjectMemory, error) {
	merged := deduplicateScoredExperiences(batches)
	return projectScoredCandidates(merged)
}

func projectScoredCandidates(merged []scoredExperienceCandidate) ([]api.ProjectMemory, error) {
	sort.Slice(merged, func(i, j int) bool { return scoredExperienceBefore(merged[i], merged[j]) })
	rows := make([]api.ProjectMemory, 0, len(merged))
	for _, candidate := range merged {
		row, err := experienceRow(candidate.doc)
		if errors.Is(err, employee.ErrNotReady) {
			continue
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func deduplicateScoredExperiences(batches [][]store.SearchHit) []scoredExperienceCandidate {
	byID := map[string]scoredExperienceCandidate{}
	for scopeRank, hits := range batches {
		for itemRank, h := range hits {
			candidate := scoredExperienceCandidate{doc: h.Document, score: h.Score, scopeRank: scopeRank, itemRank: itemRank}
			if existing, ok := byID[h.Document.ID]; !ok || candidate.score > existing.score {
				byID[h.Document.ID] = candidate
			}
		}
	}
	merged := make([]scoredExperienceCandidate, 0, len(byID))
	for _, candidate := range byID {
		merged = append(merged, candidate)
	}
	return merged
}

func scoredExperienceBefore(left, right scoredExperienceCandidate) bool {
	if left.score != right.score {
		return left.score > right.score
	}
	if left.scopeRank != right.scopeRank {
		return left.scopeRank < right.scopeRank
	}
	return left.itemRank < right.itemRank
}

func (s *Service) selectExperienceInputs(ctx context.Context, p iam.Principal, emp string, values []StoredExperience) ([]employee.Experience, error) {
	out := []employee.Experience{}
	budget := 24 << 10
	for _, value := range values {
		if len(out) >= 24 {
			break
		}
		if value.Excluded || len(value.Experience.Content) > budget {
			continue
		}
		budget -= len(value.Experience.Content)
		if err := s.recordValidationInput(ctx, p, emp, value); err != nil {
			return nil, err
		}
		out = append(out, value.Experience)
	}
	return out, nil
}

func (s *Service) saveExperience(ctx context.Context, p iam.Principal, emp, id string, value StoredExperience, expected uint64) (api.ProjectMemory, error) {
	var result api.ProjectMemory
	operation := func(target *Service) error {
		var err error
		result, err = target.writeExperience(ctx, p, emp, id, value, expected)
		return err
	}
	if recStore, ok := s.cfg.Records.(*records.Store); ok {
		err := recStore.WithLock(ctx, "employee-memory:"+stable(p.SubjectID, emp, id), func(tx *records.Store) error {
			cp := *s
			cp.cfg = s.cfg
			cp.cfg.Records = tx
			return operation(&cp)
		})
		return result, err
	}
	err := operation(s)
	return result, err
}

func (s *Service) experienceID(ctx context.Context, p iam.Principal, emp, id string, scope employee.ExecutionScope) (string, error) {
	doc, err := s.findExperience(ctx, p, emp, id)
	if errors.Is(err, store.ErrNotFound) {
		return id, nil
	}
	return doc.ID, err
}

func experienceWriteReplay(current store.Document, value StoredExperience, expected uint64) (*api.ProjectMemory, error) {
	if current.ID != "" && current.Metadata["employee"] != nil {
		prior, err := decodeExperience(current)
		if err != nil {
			return nil, err
		}
		if sameExperienceCommand(prior, value, expected) {
			raw, _ := json.Marshal(prior)
			return &api.ProjectMemory{ID: current.ID, Content: string(raw), Revision: prior.Experience.Revision}, nil
		}
		if expected == 0 || prior.Experience.Revision != expected {
			return nil, employee.ErrRevisionConflict
		}
	}
	if current.ID == "" && expected != 0 {
		return nil, employee.ErrNotFound
	}
	return nil, nil
}

func experienceRow(doc store.Document) (api.ProjectMemory, error) {
	value, err := decodeExperience(doc)
	if err != nil {
		return api.ProjectMemory{}, err
	}
	raw, err := json.Marshal(value)
	return api.ProjectMemory{ID: doc.ID, Title: value.Experience.Title, Content: string(raw), Revision: value.Experience.Revision}, err
}

func (s *Service) persistNativeExperience(ctx context.Context, target store.Scope, current store.Document, value StoredExperience, metadata map[string]any) (store.Document, error) {
	id := current.ID
	vpath := current.VirtualPath
	var expectedRev uint64
	if id == "" {
		id = uuid.NewString()
		vpath = "experiences/" + id + ".md"
	} else {
		expectedRev = current.Revision
	}
	memType := store.TypeMethod
	if value.Experience.Kind == "instruction" {
		memType = store.TypeInstruction
	}
	mergedMeta := maps.Clone(current.Metadata)
	if mergedMeta == nil {
		mergedMeta = map[string]any{}
	}
	maps.Copy(mergedMeta, metadata)
	return s.cfg.Memory.Upsert(ctx, store.UpsertCommand{
		Scope:            target,
		ExpectedRevision: expectedRev,
		Actor:            store.Actor{ID: target.Owner, Role: "employee"},
		Document: store.Document{
			ID:           id,
			Level:        store.LevelTopic,
			VirtualPath:  vpath,
			Title:        strings.TrimSpace(value.Experience.Title),
			Type:         memType,
			Status:       store.StatusActive,
			TrustTier:    store.TrustTaskEvidence,
			Enabled:      !value.Excluded,
			BodyMarkdown: value.Experience.Content,
			Metadata:     mergedMeta,
		},
	})
}

func sameExperienceCommand(prior, value StoredExperience, expected uint64) bool {
	return expected == 0 && prior.LastCommandID == value.LastCommandID && prior.LastCommandFingerprint == value.LastCommandFingerprint
}

func (s *Service) experienceForWrite(ctx context.Context, p iam.Principal, emp, id string, target store.Scope) (store.Document, error) {
	current, err := s.findExperience(ctx, p, emp, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Document{}, nil
	}
	if err != nil {
		return store.Document{}, err
	}
	if current.Scope.Normalize() != target.Normalize() {
		return store.Document{}, employee.ErrForbidden
	}
	return current, nil
}
