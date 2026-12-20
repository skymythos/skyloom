package agentshttp

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func servePreview(p iam.Principal, query url.Values) *httptest.ResponseRecorder {
	h := Handler{Now: func() time.Time { return time.Date(2026, 10, 9, 2, 0, 0, 0, time.UTC) }}
	r := httptest.NewRequest("GET", "/api/v1/cowork/schedule-preview?"+query.Encode(), nil)
	r = r.WithContext(iam.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// schedule-preview 在时区中计算触发时间；不需要 Worker；Cron、时区和次数无效时返回 400。
func TestSchedulePreviewRoute(t *testing.T) {
	outsider := iam.Principal{SubjectID: "o", WorkspaceIDs: []string{"other"}, Memberships: []iam.Membership{{WorkspaceID: "other", Role: iam.WorkspaceAdmin}}}
	query := func(cron, timezone, count string) url.Values {
		values := url.Values{"workspaceId": {"w"}, "cron": {cron}}
		if timezone != "" {
			values.Set("timezone", timezone)
		}
		if count != "" {
			values.Set("count", count)
		}
		return values
	}
	for _, tc := range []struct {
		name     string
		p        iam.Principal
		query    url.Values
		status   int
		contains string
	}{
		{"weekdays in Shanghai", workspaceMember(), query("0 9 * * 1-5", "Asia/Shanghai", "2"), 200,
			`"nextRuns":["2026-10-12T09:00:00+08:00","2026-10-13T09:00:00+08:00"]`},
		{"default count and UTC", workspaceMember(), query("0 9 * * *", "", ""), 200,
			`"2026-10-09T09:00:00Z","2026-10-10T09:00:00Z","2026-10-11T09:00:00Z","2026-10-12T09:00:00Z","2026-10-13T09:00:00Z"]`},
		{"never fires", workspaceMember(), query("0 0 30 2 *", "UTC", ""), 200, `"nextRuns":[]`},
		{"named weekday", workspaceMember(), query("0 9 * * MON", "UTC", ""), 400, "cowork.invalid"},
		{"unknown timezone", workspaceMember(), query("0 9 * * *", "Mars/Olympus", ""), 400, "unknown timezone"},
		{"count too large", workspaceMember(), query("0 9 * * *", "UTC", "11"), 400, "cowork.invalid"},
		{"count not a number", workspaceMember(), query("0 9 * * *", "UTC", "five"), 400, "count must be an integer"},
		{"no access", outsider, query("0 9 * * *", "UTC", ""), 403, "cowork.forbidden"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := servePreview(tc.p, tc.query)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) {
				t.Fatalf("status=%d body=%s", w.Code, w.Body)
			}
		})
	}
}
