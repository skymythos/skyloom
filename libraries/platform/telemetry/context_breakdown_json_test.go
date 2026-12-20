package observability

import (
	"encoding/json"
	"testing"
	"time"
)

func TestContextReportSerializesUnavailableBreakdownAsArray(t *testing.T) {
	for _, spanName := range []string{"llm.call", "agent.turn"} {
		for _, breakdown := range []string{"", "messages:invalid", "messages:400,tool_results:invalid", "messages:999", "messages:0"} {
			t.Run(spanName+"/"+breakdown, func(t *testing.T) {
				report := BuildContextReport(Report{Trace: Trace{Spans: []Span{{
					ID: "call-1", Name: spanName, StartedAt: time.Now(),
					Attributes: map[string]string{contextUsedAttribute: "1000", contextBreakdownAttribute: breakdown},
				}}}}, "", 0)
				encoded, err := json.Marshal(report)
				if err != nil {
					t.Fatal(err)
				}
				var response struct {
					Requests []struct {
						UsedTokens int64           `json:"usedTokens"`
						Breakdown  json.RawMessage `json:"breakdown"`
					} `json:"requests"`
				}
				if err := json.Unmarshal(encoded, &response); err != nil {
					t.Fatal(err)
				}
				if len(response.Requests) != 1 || response.Requests[0].UsedTokens != 1000 {
					t.Fatalf("total-only request lost: %s", encoded)
				}
				if string(response.Requests[0].Breakdown) != "[]" {
					t.Fatalf("unavailable breakdown must be [], got %s", encoded)
				}
				if report.Coverage.WithContext != 1 || report.Coverage.WithBreakdown != 0 {
					t.Fatalf("unexpected coverage: %+v", report.Coverage)
				}
			})
		}
	}
}
