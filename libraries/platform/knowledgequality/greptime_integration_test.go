package knowledgequality

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestGreptimeCollectorIntegration(t *testing.T) {
	collector := os.Getenv("FUSION_TEST_QUALITY_COLLECTOR_ENDPOINT")
	greptime := os.Getenv("FUSION_TEST_QUALITY_GREPTIME_ENDPOINT")
	if collector == "" || greptime == "" {
		t.Skip("set isolated quality Collector and GreptimeDB endpoints")
	}
	event := qualityEvent("quality-e2e-"+time.Now().UTC().Format("150405.000000000"), "human", "e2e-v1", boolPointer(true))
	exporter, err := New(t.Context(), Config{Enabled: true, Endpoint: collector, ServiceName: "quality-e2e"})
	if err != nil {
		t.Fatal(err)
	}
	if err := exporter.Record(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	backend, err := NewGreptimeDB(GreptimeConfig{Endpoint: greptime})
	if err != nil {
		t.Fatal(err)
	}
	func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		deadline := time.NewTimer(15 * time.Second)
		defer deadline.Stop()
		for {
			events, queryErr := backend.Query(t.Context(), Query{WorkspaceID: event.WorkspaceID, From: event.At.Add(-time.Second), To: event.At.Add(time.Minute), Limit: 10})
			if queryErr == nil {
				for _, stored := range events {
					if stored.ID == event.ID {
						return
					}
				}
			}
			select {
			case <-deadline.C:
				t.Fatalf("quality event not queryable: %v", queryErr)
			case <-ticker.C:
			}
		}
	}()
	metricName := "fusion_knowledge_answer_accuracy"
	endpoint := strings.TrimRight(greptime, "/") + "/v1/prometheus/api/v1/query?db=public"
	response, err := http.PostForm(endpoint, url.Values{"query": []string{metricName}})
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	var decoded struct {
		Status string `json:"status"`
		Data   struct {
			Result []json.RawMessage `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode/100 != 2 || decoded.Status != "success" || len(decoded.Data.Result) == 0 {
		t.Fatalf("quality metric %s missing: %s", metricName, body)
	}
}
