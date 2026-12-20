package employee

import (
	"context"
	"net/http"
	"sort"
	"time"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
)

type workSummaryItem struct {
	EmployeeID    string     `json:"employeeId"`
	Name          string     `json:"name"`
	Role          string     `json:"role"`
	Records       *int       `json:"records"`
	Succeeded     *int       `json:"succeeded"`
	Failed        *int       `json:"failed"`
	Cancelled     *int       `json:"cancelled"`
	Unknown       *int       `json:"unknown"`
	Partial       bool       `json:"partial"`
	Unavailable   bool       `json:"unavailable"`
	LatestAt      *time.Time `json:"latestAt,omitempty"`
	SourceTaskIDs []string   `json:"sourceTaskIds"`
}
type workSummaryResult struct {
	From          time.Time         `json:"from"`
	To            time.Time         `json:"to"`
	AsOf          time.Time         `json:"asOf"`
	Coverage      string            `json:"coverage"`
	Partial       bool              `json:"partial"`
	EmployeeTotal int               `json:"employeeTotal"`
	Items         []workSummaryItem `json:"items"`
}

type summaryInput struct {
	scope    domain.ExecutionScope
	from, to time.Time
}

func parseSummaryInput(r *http.Request) (summaryInput, error) {
	q, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "projectId"}, {Name: "from", Required: true}, {Name: "to", Required: true}}})
	if err != nil {
		return summaryInput{}, domain.ErrInvalid
	}
	from, e1 := time.Parse(time.RFC3339, q.String("from"))
	to, e2 := time.Parse(time.RFC3339, q.String("to"))
	if e1 != nil || e2 != nil || !from.Before(to) || to.Sub(from) > 90*24*time.Hour {
		return summaryInput{}, domain.ErrInvalid
	}
	return summaryInput{scope: domain.ExecutionScope{WorkspaceID: q.String("workspaceId"), ProjectID: q.String("projectId")}, from: from, to: to}, nil
}

// workSummary 聚合当前主体可读的贡献证据；时间按采集而非业务完成计算。
// 截断保留 partial，来源失败返回 null；零条已读证据不证明员工没有承担工作。
func (h *Handler) workSummary(w http.ResponseWriter, r *http.Request, p iam.Principal) {
	input, err := parseSummaryInput(r)
	if err != nil {
		h.failure(w, r, err)
		return
	}
	if h.config.Records == nil {
		h.failure(w, r, domain.ErrUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	result, err := h.collectWorkSummary(ctx, p, input)
	h.write(w, r, result, err)
}
func (h *Handler) collectWorkSummary(ctx context.Context, p iam.Principal, input summaryInput) (workSummaryResult, error) {
	directory, err := h.config.Service.List(ctx, p, domain.ListRequest{ExecutionScope: input.scope, Page: 1, Size: 50})
	if err != nil {
		return workSummaryResult{}, err
	}
	result := workSummaryResult{From: input.from.UTC(), To: input.to.UTC(), AsOf: time.Now().UTC(), Coverage: "authorized_employee_evidence", EmployeeTotal: directory.Total, Partial: directory.Total > len(directory.Items), Items: make([]workSummaryItem, 0, len(directory.Items))}
	// 当前证据按员工存储，最多 50 次有界读取；后续应替换为范围索引。
	for _, person := range directory.Items {
		if ctx.Err() != nil {
			return workSummaryResult{}, domain.ErrUnavailable
		}
		item := h.readEmployeeSummary(ctx, p, input, person)
		result.Partial = result.Partial || item.Partial
		result.Items = append(result.Items, item)
	}
	return result, nil
}
func (h *Handler) readEmployeeSummary(ctx context.Context, p iam.Principal, input summaryInput, person domain.View) workSummaryItem {
	item := workSummaryItem{EmployeeID: person.EmployeeID, Name: person.DisplayName, Role: string(person.Kind), SourceTaskIDs: []string{}}
	page, err := h.config.Records.WorkRecords(ctx, p, domain.WorkRecordsQuery{EmployeeID: person.EmployeeID, ExecutionScope: input.scope, Page: 1, Size: 100})
	if err != nil {
		item.Unavailable = true
		item.Partial = true
		return item
	}
	summarizeRecords(&item, page, input.from, input.to)
	return item
}
func latestWorkRecords(records []domain.WorkRecord, from, to time.Time) map[string]domain.WorkRecord {
	latest := map[string]domain.WorkRecord{}
	for _, record := range records {
		if record.WorkID == "" || record.UpdatedAt.Before(from) || !record.UpdatedAt.Before(to) {
			continue
		}
		if old, ok := latest[record.WorkID]; !ok || record.UpdatedAt.After(old.UpdatedAt) {
			latest[record.WorkID] = record
		}
	}
	return latest
}
func summarizeRecords(item *workSummaryItem, page domain.WorkRecordsPage, from, to time.Time) {
	item.Partial = page.Total > len(page.Items) || len(page.UnavailableSources) > 0
	latest := latestWorkRecords(page.Items, from, to)
	count, success, failed, cancelled, unknown := len(latest), 0, 0, 0, 0
	tasks := map[string]bool{}
	for _, record := range latest {
		switch record.Outcome {
		case "success":
			success++
		case "failure":
			failed++
		case "cancelled":
			cancelled++
		default:
			unknown++
		}
		collectRecordMetadata(item, tasks, record)
	}
	for id := range tasks {
		item.SourceTaskIDs = append(item.SourceTaskIDs, id)
	}
	sort.Strings(item.SourceTaskIDs)
	item.Records = &count
	item.Succeeded = &success
	item.Failed = &failed
	item.Cancelled = &cancelled
	item.Unknown = &unknown
}
func collectRecordMetadata(item *workSummaryItem, tasks map[string]bool, record domain.WorkRecord) {
	if item.LatestAt == nil || record.UpdatedAt.After(*item.LatestAt) {
		at := record.UpdatedAt
		item.LatestAt = &at
	}
	if record.TaskID != "" {
		tasks[record.TaskID] = true
	}
}
