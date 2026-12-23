package employee

import (
	"context"
	"encoding/json"
	"errors"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"net/http/httptest"
	"testing"
	"time"
)

type summaryRecords struct {
	page  domain.WorkRecordsPage
	err   error
	owner string
	query domain.WorkRecordsQuery
}

func (f *summaryRecords) WorkRecords(_ context.Context, p iam.Principal, q domain.WorkRecordsQuery) (domain.WorkRecordsPage, error) {
	f.owner = p.SubjectID
	f.query = q
	return f.page, f.err
}

type summaryDirectory struct {
	directoryFixture
	total  int
	reject bool
}

func (f *summaryDirectory) List(ctx context.Context, p iam.Principal, q domain.ListRequest) (domain.Page, error) {
	if f.reject {
		return domain.Page{}, domain.ErrForbidden
	}
	page, _ := f.directoryFixture.List(ctx, p, q)
	page.Total = f.total
	return page, nil
}
func TestWorkSummary(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(24 * time.Hour)
	records := &summaryRecords{page: domain.WorkRecordsPage{Total: 101, Items: []domain.WorkRecord{{WorkID: "one", TaskID: "task", Outcome: "failure", UpdatedAt: from}, {WorkID: "one", TaskID: "task", Outcome: "success", UpdatedAt: from.Add(time.Hour)}, {WorkID: "two", Outcome: "success", UpdatedAt: to}, {WorkID: "three", Outcome: "success", UpdatedAt: from.Add(-time.Second)}}}}
	directory := &summaryDirectory{total: 51}
	handler := New(Config{Service: directory, Records: records})
	request := func(query string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/v1/employees/work-summary?"+query, nil)
		r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "alice"}))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	query := "workspaceId=w&projectId=p&from=2026-01-01T00:00:00Z&to=2026-01-02T00:00:00Z"
	w := request(query)
	var envelope struct {
		Data workSummaryResult `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	result := envelope.Data
	if w.Code != 200 || !result.Partial || result.EmployeeTotal != 51 || len(result.Items) != 1 || !result.Items[0].Partial || *result.Items[0].Records != 1 || *result.Items[0].Succeeded != 1 || *result.Items[0].Failed != 0 || len(result.Items[0].SourceTaskIDs) != 1 || records.owner != "alice" || records.query.WorkspaceID != "w" || records.query.ProjectID != "p" || records.query.Size != 100 {
		t.Fatalf("result %s", w.Body.String())
	}
	records.err = errors.New("offline")
	w = request(query)
	_ = json.Unmarshal(w.Body.Bytes(), &envelope)
	if w.Code != 200 || !envelope.Data.Items[0].Unavailable || envelope.Data.Items[0].Records != nil {
		t.Fatalf("unavailable %s", w.Body.String())
	}
	directory.reject = true
	if w = request(query); w.Code != 403 {
		t.Fatalf("forbidden %s", w.Body.String())
	}
	for _, q := range []string{"from=bad&to=bad", "workspaceId=w&from=2026-01-01T00:00:00Z&to=2027-01-01T00:00:00Z", query + "&ownerUserId=bob"} {
		if w = request(q); w.Code != 400 {
			t.Fatalf("invalid %s", w.Body.String())
		}
	}
}
