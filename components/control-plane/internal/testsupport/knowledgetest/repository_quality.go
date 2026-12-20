package knowledgetest

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	q "github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
)

func (r *MemoryRepository) GetRecallEvidence(_ context.Context, id string) (knowledge.RecallEvidence, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.recallEvidence[id]
	if !ok {
		return e, knowledge.ErrNotFound
	}
	return e, nil
}
func (r *MemoryRepository) SaveQualityEvent(_ context.Context, e q.Event) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.qualityEvents == nil {
		r.qualityEvents = map[string]q.Event{}
	}
	if old, ok := r.qualityEvents[e.ID]; ok {
		e.At = old.At
		e.PolicyRevision = old.PolicyRevision
		e.TraceID = old.TraceID
		e.SpanID = old.SpanID
		a, _ := json.Marshal(e)
		b, _ := json.Marshal(old)
		if string(a) != string(b) {
			return false, knowledge.ErrConflict
		}
		return false, nil
	}
	r.qualityEvents[e.ID] = e
	return true, nil
}
func matchesQualityEventQuery(e q.Event, v q.Query) bool {
	if e.WorkspaceID != v.WorkspaceID || e.At.Before(v.From) || !e.At.Before(v.To) {
		return false
	}
	if v.TaskID != "" && e.TaskID != v.TaskID {
		return false
	}
	return v.FlowID == "" || e.FlowID == v.FlowID
}

func (r *MemoryRepository) ListQualityEvents(_ context.Context, v q.Query) ([]q.Event, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []q.Event{}
	for _, e := range r.qualityEvents {
		if matchesQualityEventQuery(e, v) {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].At.Equal(out[j].At) {
			return out[i].ID < out[j].ID
		}
		return out[i].At.After(out[j].At)
	})
	if len(out) > v.Limit {
		out = out[:v.Limit]
	}
	return out, nil
}
func (r *MemoryRepository) PendingQualityEvents(_ context.Context, limit int) ([]q.Event, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []q.Event{}
	for id, e := range r.qualityEvents {
		if !r.qualityExported[id] {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
func (r *MemoryRepository) MarkQualityExported(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.qualityExported == nil {
		r.qualityExported = map[string]bool{}
	}
	r.qualityExported[id] = true
	return nil
}
func (r *MemoryRepository) GetQualityPolicy(_ context.Context, id string) (knowledge.QualityPolicy, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.qualityPolicies[id]; ok {
		return p, nil
	}
	return defaultQualityPolicy(id), nil
}
func (r *MemoryRepository) SaveQualityPolicy(_ context.Context, p knowledge.QualityPolicy, expected uint64) (knowledge.QualityPolicy, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.qualityPolicies == nil {
		r.qualityPolicies = map[string]knowledge.QualityPolicy{}
	}
	if r.qualityPolicies[p.WorkspaceID].Revision != expected {
		return p, knowledge.ErrRevisionConflict
	}
	p.Revision = expected + 1
	r.qualityPolicies[p.WorkspaceID] = p
	return p, nil
}

func (r *MemoryRepository) SaveRecallQuality(_ context.Context, e knowledge.RecallEvidence, event q.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.recallEvidence[e.ID]; ok {
		return knowledge.ErrConflict
	}
	if r.qualityEvents == nil {
		r.qualityEvents = map[string]q.Event{}
	}
	r.recallEvidence[e.ID] = e
	r.qualityEvents[event.ID] = event
	return nil
}

func (r *MemoryRepository) GetQualityEvent(_ context.Context, id string) (q.Event, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.qualityEvents[id]
	if !ok {
		return e, knowledge.ErrNotFound
	}
	return e, nil
}

func (r *MemoryRepository) MetricQualityEvents(_ context.Context, from time.Time) ([]q.Event, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []q.Event{}
	for _, e := range r.qualityEvents {
		if !e.At.Before(from) && r.qualityExported[e.ID] {
			out = append(out, e)
		}
	}
	return out, nil
}

func defaultQualityPolicy(id string) knowledge.QualityPolicy {
	return knowledge.QualityPolicy{
		WorkspaceID:     id,
		Enabled:         true,
		AnalysisEnabled: true,
		Hooks: []knowledge.QualityHook{
			{Phase: "retrieval.after", Enabled: true},
			{Phase: "retrieval.error", Enabled: true},
			{Phase: "skill.complete", Enabled: true},
			{Phase: "worknode.complete", Enabled: true},
			{Phase: "worknode.error", Enabled: true},
		},
	}
}
