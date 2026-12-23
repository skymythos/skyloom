package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	q "github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
)

type qualityReportHandler struct {
	signer  *TaskAccessSigner
	service *Service
}

func NewTaskQualityReportHandler(signer *TaskAccessSigner, service *Service) (http.Handler, error) {
	if signer == nil || service == nil {
		return nil, ErrInvalid
	}
	return &qualityReportHandler{signer: signer, service: service}, nil
}
func (h *qualityReportHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		http.Error(w, "unauthorized", 401)
		return
	}
	claims, err := h.signer.verify(token)
	if err != nil {
		http.Error(w, "unauthorized", 401)
		return
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	d.DisallowUnknownFields()
	var v QualityUsageRequest
	if d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid report", 400)
		return
	}
	receipt, err := h.service.reportQuality(r.Context(), claims, v)
	if err != nil {
		status := 500
		switch {
		case errors.Is(err, ErrInvalid):
			status = 400
		case errors.Is(err, ErrForbidden):
			status = 403
		case errors.Is(err, ErrNotFound):
			status = 404
		case errors.Is(err, ErrConflict):
			status = 409
		}
		http.Error(w, "knowledge quality report rejected", status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(receipt)
}

type QualityHookRequest struct {
	EventID    string `json:"eventId"`
	WorkNodeID string `json:"workNodeId"`
	Attempt    int    `json:"attempt"`
	Phase      string `json:"phase"`
	Outcome    string `json:"outcome"`
}

// ReportQualityHookWithDelegation 使用受控委派上下文记录工作节点完成或失败时的质量 Hook。
func (s *Service) ReportQualityHookWithDelegation(ctx context.Context, delegation TaskDelegation, v QualityHookRequest) (QualityReceipt, error) {
	return s.reportQualityHook(ctx, delegation, v)
}

func (s *Service) reportQualityHook(ctx context.Context, c taskAccessClaims, v QualityHookRequest) (QualityReceipt, error) {
	ctx = withQualityPolicy(ctx, c.QualityPolicy)
	if v.EventID == "" || len(v.EventID) > 200 || v.WorkNodeID == "" || v.Attempt < 1 || !hasString([]string{"worknode.complete", "worknode.error"}, v.Phase) || !hasString([]string{"succeeded", "failed", "completed"}, v.Outcome) {
		return QualityReceipt{}, ErrInvalid
	}
	e, err := s.qualityEvent(qualityContext(ctx, v.WorkNodeID, v.Attempt), c, "hook.completed")
	if err != nil {
		return QualityReceipt{}, err
	}
	e.ID = qualityID("hook-", c.TaskID, v.EventID)
	e.Outcome = v.Outcome
	if e.Outcome == "completed" {
		e.Outcome = "succeeded"
	}
	e.Source = "runtime"
	e.Skill = "knowledge-quality@1.0.0"
	enabled, err := s.qualityEnabled(ctx, c.WorkspaceID, v.Phase)
	if err != nil {
		return QualityReceipt{}, err
	}
	if !enabled {
		return QualityReceipt{ID: v.EventID, EventID: v.EventID, Status: "disabled"}, nil
	}
	saved, err := s.recordQuality(ctx, e, v.Phase)
	if err == nil {
		err = s.recordMissingQualityReports(ctx, e)
	}
	return QualityReceipt{ID: v.EventID, EventID: v.EventID, Status: "accepted", Duplicate: !saved}, err
}

func (s *Service) recordMissingQualityReports(ctx context.Context, hook q.Event) error {
	r, err := s.qualityStore()
	if err != nil {
		return err
	}
	events, err := r.ListQualityEvents(ctx, q.Query{WorkspaceID: hook.WorkspaceID, TaskID: hook.TaskID, From: hook.At.Add(-30 * 24 * time.Hour), To: hook.At.Add(time.Second), Limit: 1001})
	if err != nil {
		return err
	}
	if len(events) > 1000 {
		return ErrConflict
	}
	reports := map[string]bool{}
	for _, e := range events {
		if e.Name == "skill.reported" {
			reports[e.EvidenceID] = true
		}
	}
	for _, e := range events {
		if e.Name != "retrieval.completed" || e.WorkNodeID != hook.WorkNodeID || e.Attempt != hook.Attempt || reports[e.EvidenceID] {
			continue
		}
		e.ID = "missing-" + e.EvidenceID
		e.Name = "report.missing"
		e.At = hook.At
		e.Phase = hook.Phase
		e.Outcome = "failed"
		e.Source = "rule"
		e.ErrorCode = "report_missing"
		e.Hits = []q.Hit{}
		e.IssueCodes = []string{"missing_report"}
		if _, err = r.SaveQualityEvent(ctx, e); err != nil {
			return err
		}
	}
	return nil
}
