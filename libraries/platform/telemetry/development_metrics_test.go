package observability

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHTTPBackendQueriesDevelopmentMetricHistory(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests++
		if request.URL.Path != "/v1/prometheus/api/v1/query_range" || request.URL.Query().Get("db") != "public" {
			t.Fatalf("unexpected metric query endpoint %s", request.URL.String())
		}
		if err := request.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(request.Form.Get("query"), `fusion_workspace_id="workspace-a"`) {
			t.Fatalf("query did not scope workspace: %q", request.Form.Get("query"))
		}
		if requests == 1 && !strings.Contains(request.Form.Get("query"), "fusion_development_cpu_utilization_ratio") {
			t.Fatalf("CPU query did not use the exported ratio metric: %q", request.Form.Get("query"))
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"values":[[1787799000,"0.25"],[1787799005,"0.5"]]}]}}`))
	}))
	defer server.Close()
	backend, err := newHTTPBackend(BackendConfig{Endpoint: server.URL, Database: "public", HTTPClient: server.Client()}, "greptimedb")
	if err != nil {
		t.Fatal(err)
	}
	end := time.Unix(1787799010, 0).UTC()
	result, err := backend.QueryDevelopmentMetrics(context.Background(), DevelopmentMetricsQuery{WorkspaceID: "workspace-a", Start: end.Add(-time.Minute), End: end})
	if err != nil {
		t.Fatal(err)
	}
	if requests != 3 || result.Availability != AvailabilityAvailable || len(result.Series) != 3 {
		t.Fatalf("unexpected result requests=%d result=%#v", requests, result)
	}
	if len(result.Series[0].Points) != 2 || result.Series[0].Points[1].Value != .5 || !result.Series[0].Points[0].Timestamp.Equal(time.Unix(1787799000, 0).UTC()) {
		t.Fatalf("unexpected points %#v", result.Series[0].Points)
	}
}

func TestHTTPBackendKeepsAvailableDevelopmentSeriesWhenOneQueryFails(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		requests++
		writer.Header().Set("Content-Type", "application/json")
		if requests == 1 {
			writer.WriteHeader(http.StatusServiceUnavailable)
			_, _ = writer.Write([]byte(`{"status":"error","error":"temporary CPU query failure"}`))
			return
		}
		_, _ = writer.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"values":[[1787799000,"1024"]]}]}}`))
	}))
	defer server.Close()
	backend, err := newHTTPBackend(BackendConfig{Endpoint: server.URL, Database: "public", HTTPClient: server.Client()}, "greptimedb")
	if err != nil {
		t.Fatal(err)
	}
	end := time.Unix(1787799010, 0).UTC()
	result, err := backend.QueryDevelopmentMetrics(context.Background(), DevelopmentMetricsQuery{WorkspaceID: "workspace-a", Start: end.Add(-time.Minute), End: end})
	if err != nil {
		t.Fatal(err)
	}
	if requests != 3 || result.Availability != AvailabilityAvailable || len(result.Series) != 3 || len(result.Warnings) != 1 {
		t.Fatalf("unexpected partial metric result requests=%d result=%#v", requests, result)
	}
	if len(result.Series[0].Points) != 0 || len(result.Series[1].Points) != 1 || result.Series[1].Points[0].Value != 1024 {
		t.Fatalf("unexpected retained metric series %#v", result.Series)
	}
}

func TestHTTPBackendTreatsMissingDevelopmentMetricsAsEmpty(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusBadRequest)
		_, _ = writer.Write([]byte(`{"status":"error","error":"metric table not found"}`))
	}))
	defer server.Close()
	backend, err := newHTTPBackend(BackendConfig{Endpoint: server.URL, HTTPClient: server.Client()}, "greptimedb")
	if err != nil {
		t.Fatal(err)
	}
	end := time.Now().UTC()
	result, err := backend.QueryDevelopmentMetrics(context.Background(), DevelopmentMetricsQuery{WorkspaceID: "workspace-a", Start: end.Add(-time.Hour), End: end})
	if err != nil {
		t.Fatal(err)
	}
	if result.Availability != AvailabilityPartial || len(result.Warnings) != 1 {
		t.Fatalf("missing metrics result = %#v", result)
	}
}

func TestValidateDevelopmentMetricsQuery(t *testing.T) {
	end := time.Now().UTC()
	if err := ValidateDevelopmentMetricsQuery(DevelopmentMetricsQuery{WorkspaceID: "workspace-a", Start: end.Add(-8 * 24 * time.Hour), End: end}); err == nil {
		t.Fatal("expected over-wide range to fail")
	}
	if err := ValidateDevelopmentMetricsQuery(DevelopmentMetricsQuery{WorkspaceID: "workspace-a", EnvironmentID: "dev-a", Start: end.Add(-time.Hour), End: end}); err != nil {
		t.Fatal(err)
	}
}
