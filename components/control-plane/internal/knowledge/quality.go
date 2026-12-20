package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	q "github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"
)

type QualitySink interface {
	Record(context.Context, q.Event) error
}
type QualityReader interface {
	Query(context.Context, q.Query) ([]q.Event, error)
}
type QualityTask struct {
	FlowID, FlowVersion, RunID, OwnerID string
	WorkNodes                           []string
}
type QualityRuntime struct {
	Sink   QualitySink
	Reader QualityReader
	Task   func(context.Context, string, string) (QualityTask, error)
}

// ConfigureQuality is called during composition, before serving requests.
func (s *Service) ConfigureQuality(runtime QualityRuntime) {
	s.qualityMu.Lock()
	defer s.qualityMu.Unlock()
	s.quality = runtime
}
func (s *Service) currentQuality() QualityRuntime {
	s.qualityMu.RLock()
	defer s.qualityMu.RUnlock()
	return s.quality
}

type qualityExecution struct {
	WorkNodeID string
	Attempt    int
}
type qualityContextKey struct{}
type qualityPolicyContextKey struct{}

func withQualityPolicy(ctx context.Context, p *QualityPolicy) context.Context {
	if p == nil {
		return ctx
	}
	return context.WithValue(ctx, qualityPolicyContextKey{}, *p)
}

// WithQualityContext 将工作节点标识与尝试次数绑定到当前知识质量记录上下文。
func WithQualityContext(ctx context.Context, node string, attempt int) context.Context {
	return qualityContext(ctx, node, attempt)
}

func qualityContext(ctx context.Context, node string, attempt int) context.Context {
	return context.WithValue(ctx, qualityContextKey{}, qualityExecution{node, attempt})
}
func (s *Service) qualityEvent(ctx context.Context, c taskAccessClaims, name string) (q.Event, error) {
	runtime := s.currentQuality()
	e := q.Event{ID: uuid.NewString(), Version: 1, Name: name, At: s.now().UTC(), OrganizationID: c.OrganizationID, WorkspaceID: c.WorkspaceID, ConversationID: c.ConversationID, TurnID: c.TurnID, ExecutionKind: c.ExecutionKind, TaskID: c.TaskID, RunID: c.TaskID, SubjectID: c.SubjectID, Source: "runtime", KnowledgeBaseIDs: []string{}, Hits: []q.Hit{}}
	if store, storeErr := s.qualityStore(); storeErr == nil {
		if policy, policyErr := store.GetQualityPolicy(ctx, c.WorkspaceID); policyErr == nil {
			e.PolicyRevision = policy.Revision
		}
	}
	if v, ok := ctx.Value(qualityContextKey{}).(qualityExecution); ok {
		e.WorkNodeID = v.WorkNodeID
		e.Attempt = v.Attempt
		e.ContextSource = "client_context"
	}
	if policy, ok := ctx.Value(qualityPolicyContextKey{}).(QualityPolicy); ok {
		e.PolicyRevision = policy.Revision
	}
	if e.Attempt < 0 || len(e.WorkNodeID) > 200 {
		return e, ErrInvalid
	}
	if c.TaskID != "" && runtime.Task != nil {
		t, err := runtime.Task(ctx, c.WorkspaceID, c.TaskID)
		if err != nil {
			return e, ErrForbidden
		}
		if t.OwnerID != "" && t.OwnerID != c.SubjectID {
			return e, ErrForbidden
		}
		e.FlowID = t.FlowID
		e.FlowVersion = t.FlowVersion
		if t.RunID != "" {
			e.RunID = t.RunID
		}
		if e.WorkNodeID != "" && !hasString(t.WorkNodes, e.WorkNodeID) {
			return e, ErrInvalid
		}
	}
	sc := trace.SpanContextFromContext(ctx)
	if sc.IsValid() {
		e.TraceID = sc.TraceID().String()
		e.SpanID = sc.SpanID().String()
	}
	return e, nil
}
func (s *Service) qualityStore() (qualityRepository, error) {
	r, ok := s.repository.(qualityRepository)
	if !ok {
		return nil, ErrInvalid
	}
	return r, nil
}
func (s *Service) QualityPolicy(ctx context.Context, p Principal, workspace string) (QualityPolicy, error) {
	if !p.CanAccessWorkspace(workspace) {
		return QualityPolicy{}, ErrForbidden
	}
	r, err := s.qualityStore()
	if err != nil {
		return QualityPolicy{}, err
	}
	return r.GetQualityPolicy(ctx, workspace)
}
func (s *Service) SaveQualityPolicy(ctx context.Context, p Principal, v QualityPolicy, expected uint64) (QualityPolicy, error) {
	if !p.CanAdminWorkspace(v.WorkspaceID) {
		return v, ErrForbidden
	}
	allowed := map[string]bool{"retrieval.after": true, "retrieval.error": true, "skill.complete": true, "worknode.complete": true, "worknode.error": true}
	seen := map[string]bool{}
	if len(v.Hooks) > len(allowed) {
		return v, ErrInvalid
	}
	for _, h := range v.Hooks {
		if !allowed[h.Phase] || seen[h.Phase] {
			return v, ErrInvalid
		}
		seen[h.Phase] = true
	}
	r, err := s.qualityStore()
	if err != nil {
		return v, err
	}
	return r.SaveQualityPolicy(ctx, v, expected)
}
func (s *Service) qualityEnabled(ctx context.Context, workspace, phase string) (bool, error) {
	r, err := s.qualityStore()
	if err != nil {
		return false, err
	}
	p, err := r.GetQualityPolicy(ctx, workspace)
	if err != nil {
		return false, err
	}
	if !p.Enabled {
		return false, nil
	}
	if frozen, ok := ctx.Value(qualityPolicyContextKey{}).(QualityPolicy); ok {
		p = frozen
	}
	if !p.Enabled {
		return false, nil
	}
	for _, h := range p.Hooks {
		if h.Phase == phase {
			return h.Enabled, nil
		}
	}
	return false, nil
}
func (s *Service) recordQuality(ctx context.Context, e q.Event, phase string) (bool, error) {
	e.Phase = phase
	enabled, err := s.qualityEnabled(ctx, e.WorkspaceID, phase)
	if err != nil {
		return false, err
	}
	if !enabled {
		return false, nil
	}
	r, err := s.qualityStore()
	if err != nil {
		return false, err
	}
	return r.SaveQualityEvent(ctx, e)
}

// QualityWorker durably retries accepted events. It runs outside model/skill execution.
func (s *Service) QualityWorker(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.FlushQuality(ctx); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("knowledge quality delivery pending", "errorType", fmt.Sprintf("%T", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Service) FlushQuality(ctx context.Context) error {
	runtime := s.currentQuality()
	s.qualityFlushMu.Lock()
	defer s.qualityFlushMu.Unlock()

	r, err := s.qualityStore()
	if err != nil {
		return err
	}
	if snapshots, ok := runtime.Sink.(interface {
		ReplaceSnapshot(context.Context, []q.Event) error
	}); ok && (s.qualitySnapshotAt.IsZero() || s.now().Sub(s.qualitySnapshotAt) >= time.Minute) {
		values, snapshotErr := r.MetricQualityEvents(ctx, s.now().UTC().Add(-30*24*time.Hour).Truncate(time.Hour))
		if snapshotErr != nil {
			return snapshotErr
		}
		if snapshotErr = snapshots.ReplaceSnapshot(ctx, values); snapshotErr != nil {
			return snapshotErr
		}
		s.qualitySnapshotAt = s.now()
	}
	events, err := r.PendingQualityEvents(ctx, 100)
	if err != nil {
		return err
	}
	for _, e := range events {
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = s.analyzeQuality(ctx, e); err != nil {
			return err
		}
		if runtime.Sink == nil {
			continue
		}
		if err = runtime.Sink.Record(ctx, e); err != nil {
			return err
		}
		if err = r.MarkQualityExported(ctx, e.ID); err != nil {
			return err
		}
	}
	return nil
}
func (s *Service) analyzeQuality(ctx context.Context, e q.Event) error {
	if e.Name != "retrieval.completed" && e.Name != "skill.reported" {
		return nil
	}
	r, err := s.qualityStore()
	if err != nil {
		return err
	}
	p, err := r.GetQualityPolicy(ctx, e.WorkspaceID)
	if err != nil || !p.AnalysisEnabled {
		return err
	}
	issues := []string{}
	if e.Name == "retrieval.completed" && len(e.Hits) == 0 {
		issues = append(issues, "knowledge_gap")
	}
	if e.Name == "skill.reported" {
		issues = append(issues, e.IssueCodes...)
		if e.Helpfulness == "unhelpful" {
			issues = append(issues, "reported_unhelpful")
		}
	}
	if len(issues) == 0 {
		return nil
	}
	e.ID = "analysis-" + e.ID
	e.Name = "analysis.completed"
	e.Source = "rule"
	e.IssueCodes = issues
	e.Evaluation = nil
	e.ReportID = ""
	_, err = r.SaveQualityEvent(ctx, e)
	return err
}

type QualityUsageRequest struct {
	ReportID    string   `json:"reportId"`
	EvidenceID  string   `json:"evidenceId"`
	WorkNodeID  string   `json:"workNodeId,omitempty"`
	Attempt     int      `json:"attempt,omitempty"`
	Skill       string   `json:"skill,omitempty"`
	Helpfulness string   `json:"helpfulness"`
	Uses        []q.Hit  `json:"uses"`
	IssueCodes  []string `json:"issueCodes"`
}
type QualityReceipt struct {
	EventID   string `json:"eventId,omitempty"`
	ID        string `json:"id"`
	Status    string `json:"status"`
	Duplicate bool   `json:"duplicate"`
}

func qualityID(prefix, task, id string) string {
	digest := sha256.Sum256([]byte(task + "\x00" + id))
	return prefix + hex.EncodeToString(digest[:])
}

// ReportQualityWithDelegation 使用受控委派上下文记录知识检索的引用与有效性反馈。
func (s *Service) ReportQualityWithDelegation(ctx context.Context, delegation TaskDelegation, v QualityUsageRequest) (QualityReceipt, error) {
	return s.reportQuality(ctx, delegation, v)
}

func (s *Service) reportQuality(ctx context.Context, c taskAccessClaims, v QualityUsageRequest) (QualityReceipt, error) {
	ctx = withQualityPolicy(ctx, c.QualityPolicy)
	if strings.TrimSpace(v.ReportID) == "" || len(v.ReportID) > 200 || v.EvidenceID == "" || len(v.Skill) > 200 || len(v.Uses) > 20 || len(v.IssueCodes) > 10 || !hasString([]string{"helpful", "partial", "unhelpful", "unknown"}, v.Helpfulness) {
		return QualityReceipt{}, ErrInvalid
	}
	r, err := s.qualityStore()
	if err != nil {
		return QualityReceipt{}, err
	}
	evidence, err := r.GetRecallEvidence(ctx, v.EvidenceID)
	if err != nil {
		return QualityReceipt{}, err
	}
	if evidence.TaskID != c.TaskID || evidence.WorkspaceID != c.WorkspaceID || evidence.SubjectID != c.SubjectID || evidence.OrganizationID != c.OrganizationID || evidence.ConversationID != c.ConversationID || evidence.TurnID != c.TurnID || evidence.ExecutionKind != c.ExecutionKind {
		return QualityReceipt{}, ErrForbidden
	}
	p := claimsPrincipal(c)
	if c.TaskID == "" && (v.WorkNodeID != "" || v.Attempt != 0) {
		return QualityReceipt{}, ErrInvalid
	}
	if err = s.authorizeEvidenceBases(ctx, p, evidence); err != nil {
		return QualityReceipt{}, err
	}
	for _, issue := range v.IssueCodes {
		if !hasString([]string{"missing_detail", "outdated", "conflict", "irrelevant", "incorrect", "incomplete", "knowledge_gap"}, issue) {
			return QualityReceipt{}, ErrInvalid
		}
	}
	seen := map[string]bool{}
	for i, use := range v.Uses {
		if !hasString([]string{"used", "cited", "rejected"}, use.Usage) {
			return QualityReceipt{}, ErrInvalid
		}
		matched := false
		for _, h := range evidence.Hits {
			if use.KnowledgeBaseID == h.KnowledgeBaseID && use.DocumentID == h.DocumentID && use.RevisionID == h.IndexVersion && use.ChunkID == h.ChunkID {
				matched = true
				v.Uses[i].Rank = h.Rank
				v.Uses[i].Score = h.Score
				break
			}
		}
		key := use.KnowledgeBaseID + "/" + use.DocumentID + "/" + use.RevisionID + "/" + use.ChunkID
		if !matched || seen[key] {
			return QualityReceipt{}, ErrInvalid
		}
		seen[key] = true
	}
	event, err := s.qualityEvent(qualityContext(ctx, v.WorkNodeID, v.Attempt), c, "skill.reported")
	if err != nil {
		return QualityReceipt{}, err
	}
	if original, getErr := r.GetQualityEvent(ctx, "retrieval-"+v.EvidenceID); getErr == nil {
		if v.WorkNodeID != "" && v.WorkNodeID != original.WorkNodeID {
			return QualityReceipt{}, ErrInvalid
		}
		if v.Attempt != 0 && v.Attempt != original.Attempt {
			return QualityReceipt{}, ErrInvalid
		}
		event.WorkNodeID = original.WorkNodeID
		event.Attempt = original.Attempt
		event.TraceID = original.TraceID
		event.SpanID = original.SpanID
	}
	scope := c.TaskID
	if scope == "" {
		scope = evidence.ID
	}
	event.ID = qualityID("report-", scope, v.ReportID)
	event.ReportID = v.ReportID
	event.EvidenceID = v.EvidenceID
	event.Phase = "skill.complete"
	event.Source = "agent_self_report"
	event.Outcome = "succeeded"
	event.Skill = v.Skill
	event.Helpfulness = v.Helpfulness
	event.IssueCodes = v.IssueCodes
	event.Hits = v.Uses
	event.KnowledgeBaseIDs = evidence.AuthorizedKBs
	enabled, err := s.qualityEnabled(ctx, c.WorkspaceID, "skill.complete")
	if err != nil {
		return QualityReceipt{}, err
	}
	if !enabled {
		return QualityReceipt{ID: v.ReportID, Status: "disabled"}, nil
	}
	saved, err := r.SaveQualityEvent(ctx, event)
	return QualityReceipt{ID: v.ReportID, Status: "accepted", Duplicate: !saved}, err
}
func claimsPrincipal(c taskAccessClaims) Principal {
	return Principal{SubjectID: c.SubjectID, OrganizationIDs: []string{c.OrganizationID}, WorkspaceIDs: []string{c.WorkspaceID}, WorkspaceOrganizations: map[string]string{c.WorkspaceID: c.OrganizationID}}
}
func (s *Service) authorizeQualityBases(ctx context.Context, p Principal, ids []string) error {
	for _, id := range ids {
		base, err := s.repository.GetKnowledgeBase(ctx, id)
		if err != nil {
			return ErrForbidden
		}
		ok, err := s.canRead(ctx, p, base)
		if err != nil {
			return err
		}
		if !ok {
			return ErrForbidden
		}
	}
	return nil
}

func (s *Service) authorizeEvidenceBases(ctx context.Context, p Principal, evidence RecallEvidence) error {
	if evidence.TaskID != "" {
		return s.authorizeQualityBases(ctx, p, evidence.AuthorizedKBs)
	}
	for _, id := range evidence.AuthorizedKBs {
		if _, err := s.sessionAuthorizedBase(ctx, p, evidence.WorkspaceID, evidence.OrganizationID, id); err != nil {
			return err
		}
	}
	return nil
}
func hasString(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func (s *Service) Quality(ctx context.Context, p Principal, v q.Query) (q.View, error) {
	runtime := s.currentQuality()
	out := q.View{Availability: "partial", Source: "control_plane", UpdatedAt: s.now().UTC(), Events: []q.Event{}, Warnings: []string{}}
	if !p.CanAccessWorkspace(v.WorkspaceID) {
		return out, ErrForbidden
	}
	if v.From.IsZero() {
		v.From = s.now().Add(-7 * 24 * time.Hour)
	}
	if v.To.IsZero() {
		v.To = s.now().Add(time.Second)
	}
	if !v.From.Before(v.To) || v.To.Sub(v.From) > 90*24*time.Hour {
		return out, ErrInvalid
	}
	if v.Limit <= 0 || v.Limit > 1000 {
		v.Limit = 1000
	}
	if v.TaskID != "" && runtime.Task != nil {
		if _, err := runtime.Task(ctx, v.WorkspaceID, v.TaskID); err != nil {
			return out, ErrNotFound
		}
	}
	r, err := s.qualityStore()
	if err != nil {
		return out, err
	}
	events, err := r.ListQualityEvents(ctx, v)
	if err != nil {
		return out, err
	}
	out.Truncated = len(events) == v.Limit
	// Local index supplies ownership independently of client-authored OTLP fields.
	index := map[string]q.Event{}
	for _, e := range events {
		index[e.ID] = e
	}
	if runtime.Reader != nil {
		stored, readErr := runtime.Reader.Query(ctx, v)
		if readErr == nil {
			events = stored
			out.Source = "greptimedb"
			out.Availability = "available"
			if len(stored) < len(index) {
				out.Availability = "partial"
				out.Warnings = append(out.Warnings, "部分已接收证据仍在等待遥测投递或查询同步。")
			}
			if len(stored) >= v.Limit {
				out.Truncated = true
			}
		} else {
			out.Warnings = append(out.Warnings, "GreptimeDB 暂不可读，展示控制面已接收的证据；不代表已完成遥测投递。")
		}
	} else {
		out.Warnings = append(out.Warnings, "GreptimeDB 质量查询尚未配置，展示控制面已接收的证据。")
	}
	for _, e := range events {
		local, ok := index[e.ID]
		if !ok {
			continue
		}
		if local.SubjectID != p.SubjectID && !p.CanAdminWorkspace(v.WorkspaceID) {
			continue
		}
		if v.KnowledgeBaseID != "" && !hasString(local.KnowledgeBaseIDs, v.KnowledgeBaseID) {
			continue
		}
		if err = s.authorizeQualityBases(ctx, p, local.KnowledgeBaseIDs); err != nil {
			if errors.Is(err, ErrForbidden) {
				continue
			}
			return out, err
		}
		canonical, _ := json.Marshal(local)
		stored, _ := json.Marshal(e)
		if string(canonical) != string(stored) {
			out.Availability = "partial"
			out.Warnings = append(out.Warnings, "遥测事件与已接收证据不一致，该事件未纳入指标。")
			continue
		}
		out.Events = append(out.Events, local)
	}
	sort.Slice(out.Events, func(i, j int) bool { return out.Events[i].At.After(out.Events[j].At) })
	out.Metrics = q.Summarize(out.Events)
	if out.Truncated {
		out.Availability = "partial"
		out.Warnings = append(out.Warnings, "当前结果已达查询上限，请缩短时间范围；指标只覆盖本次返回证据。")
	}
	return out, nil
}

type QualityEvaluationRequest struct {
	WorkspaceID         string   `json:"workspaceId"`
	EvidenceID          string   `json:"evidenceId"`
	EvaluationID        string   `json:"evaluationId"`
	DatasetVersion      string   `json:"datasetVersion"`
	RelevantDocumentIDs []string `json:"relevantDocumentIds"`
	AnswerCorrect       *bool    `json:"answerCorrect,omitempty"`
}

func (s *Service) EvaluateQuality(ctx context.Context, p Principal, v QualityEvaluationRequest) (QualityReceipt, error) {
	if !p.CanAdminWorkspace(v.WorkspaceID) {
		return QualityReceipt{}, ErrForbidden
	}
	v.EvaluationID = strings.TrimSpace(v.EvaluationID)
	v.DatasetVersion = strings.TrimSpace(v.DatasetVersion)
	if v.EvaluationID == "" || len(v.EvaluationID) > 200 || v.DatasetVersion == "" || len(v.DatasetVersion) > 100 || v.RelevantDocumentIDs == nil || len(v.RelevantDocumentIDs) > 1000 {
		return QualityReceipt{}, ErrInvalid
	}
	r, err := s.qualityStore()
	if err != nil {
		return QualityReceipt{}, err
	}
	ev, err := r.GetRecallEvidence(ctx, v.EvidenceID)
	if err != nil {
		return QualityReceipt{}, err
	}
	if ev.WorkspaceID != v.WorkspaceID {
		return QualityReceipt{}, ErrForbidden
	}
	if err = s.authorizeEvidenceBases(ctx, p, ev); err != nil {
		return QualityReceipt{}, err
	}
	relevant := map[string]bool{}
	for _, id := range v.RelevantDocumentIDs {
		if relevant[id] {
			return QualityReceipt{}, ErrInvalid
		}
		doc, e := s.repository.GetDocument(ctx, id)
		if e != nil {
			return QualityReceipt{}, ErrInvalid
		}
		if !hasString(ev.AuthorizedKBs, doc.KnowledgeBaseID) {
			return QualityReceipt{}, ErrInvalid
		}
		relevant[id] = true
	}
	total := len(relevant)
	retrieved := map[string]bool{}
	correct := 0
	for _, hit := range ev.Hits {
		if !retrieved[hit.DocumentID] {
			retrieved[hit.DocumentID] = true
			if relevant[hit.DocumentID] {
				correct++
			}
		}
	}
	c := taskAccessClaims{TaskID: ev.TaskID, SubjectID: ev.SubjectID, OrganizationID: ev.OrganizationID, WorkspaceID: ev.WorkspaceID, ConversationID: ev.ConversationID, TurnID: ev.TurnID, ExecutionKind: ev.ExecutionKind}
	e, err := s.qualityEvent(ctx, c, "evaluation.completed")
	if err != nil {
		return QualityReceipt{}, err
	}
	scope := ev.TaskID
	if scope == "" {
		scope = ev.ID
	}
	e.ID = qualityID("evaluation-", scope, v.EvaluationID)
	e.EvidenceID = ev.ID
	e.Source = "human"
	e.Outcome = "succeeded"
	e.KnowledgeBaseIDs = ev.AuthorizedKBs
	if original, getErr := r.GetQualityEvent(ctx, "retrieval-"+ev.ID); getErr == nil {
		e.WorkNodeID = original.WorkNodeID
		e.Attempt = original.Attempt
		e.TraceID = original.TraceID
		e.SpanID = original.SpanID
	}
	e.Evaluation = &q.Evaluation{Source: "human", Version: "v1", DatasetVersion: v.DatasetVersion, K: ev.Limit, RelevantRetrieved: correct, RelevantTotal: &total, RetrievedJudged: len(retrieved), AnswerCorrect: v.AnswerCorrect}
	// The evaluator is authenticated separately; the evidence remains scoped to its original owner.
	saved, err := r.SaveQualityEvent(ctx, e)
	return QualityReceipt{ID: v.EvaluationID, Status: "accepted", Duplicate: !saved}, err
}
