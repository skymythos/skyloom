package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

// DevelopmentMetricsQuery selects the small, workload-specific resource
// history shown by the Development Machine observability page.
type DevelopmentMetricsQuery struct {
	WorkspaceID   string
	EnvironmentID string
	Start         time.Time
	End           time.Time
}

type DevelopmentMetrics struct {
	Availability Availability              `json:"availability"`
	StartedAt    time.Time                 `json:"startedAt"`
	EndedAt      time.Time                 `json:"endedAt"`
	Series       []DevelopmentMetricSeries `json:"series"`
	Warnings     []string                  `json:"warnings"`
}

type DevelopmentMetricSeries struct {
	Name   string                   `json:"name"`
	Unit   string                   `json:"unit"`
	Points []DevelopmentMetricPoint `json:"points"`
}

type DevelopmentMetricPoint struct {
	Timestamp time.Time `json:"timestamp"`
	Value     float64   `json:"value"`
}

// DevelopmentMetricsBackend is optional because traces and development
// resource history are independent product domains.
type DevelopmentMetricsBackend interface {
	QueryDevelopmentMetrics(context.Context, DevelopmentMetricsQuery) (DevelopmentMetrics, error)
}

func ValidateDevelopmentMetricsQuery(query DevelopmentMetricsQuery) error {
	if strings.TrimSpace(query.WorkspaceID) == "" || strings.ContainsAny(query.WorkspaceID+query.EnvironmentID, "\r\n\x00") {
		return errors.New("workspace and development environment IDs are required to be safe")
	}
	if query.Start.IsZero() || query.End.IsZero() || !query.End.After(query.Start) || query.End.Sub(query.Start) > 7*24*time.Hour {
		return errors.New("development metric time range must be between zero and seven days")
	}
	return nil
}

func (backend *httpBackend) QueryDevelopmentMetrics(ctx context.Context, query DevelopmentMetricsQuery) (DevelopmentMetrics, error) {
	if err := ValidateDevelopmentMetricsQuery(query); err != nil {
		return DevelopmentMetrics{}, err
	}
	if backend.name != "greptimedb" {
		return DevelopmentMetrics{}, errors.New("development resource history requires the GreptimeDB metrics backend")
	}
	result := DevelopmentMetrics{Availability: AvailabilityPartial, StartedAt: query.Start.UTC(), EndedAt: query.End.UTC()}
	specs := []struct {
		name, unit, aggregation, metric string
	}{
		{name: "cpu.utilization", unit: "ratio", aggregation: "avg", metric: "fusion_development_cpu_utilization_ratio"},
		{name: "memory.usage", unit: "By", aggregation: "sum", metric: "fusion_development_memory_usage_bytes"},
		{name: "storage.usage", unit: "By", aggregation: "sum", metric: "fusion_development_storage_usage_bytes"},
	}
	successfulQueries := 0
	var firstQueryError error
	for _, spec := range specs {
		selector := `{fusion_workspace_id="` + promLabelValue(query.WorkspaceID) + `"`
		if query.EnvironmentID != "" {
			selector += `,fusion_development_environment_id="` + promLabelValue(query.EnvironmentID) + `"`
		}
		selector += "}"
		points, err := backend.queryGreptimeRange(ctx, spec.aggregation+"("+spec.metric+selector+")", query.Start, query.End)
		if err != nil {
			if firstQueryError == nil {
				firstQueryError = err
			}
			result.Series = append(result.Series, DevelopmentMetricSeries{Name: spec.name, Unit: spec.unit})
			result.Warnings = append(result.Warnings, spec.name+" 查询暂不可用")
			continue
		}
		successfulQueries++
		result.Series = append(result.Series, DevelopmentMetricSeries{Name: spec.name, Unit: spec.unit, Points: points})
		if len(points) > 0 {
			result.Availability = AvailabilityAvailable
		}
	}
	if successfulQueries == 0 {
		return DevelopmentMetrics{}, firstQueryError
	}
	if result.Availability != AvailabilityAvailable {
		result.Warnings = append(result.Warnings, "开发机尚未上报资源历史；启动后通常会在一个采集周期内出现")
	}
	return result, nil
}

type prometheusRangeResponse struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Data   struct {
		Result []struct {
			Values [][]json.RawMessage `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

func (backend *httpBackend) queryGreptimeRange(ctx context.Context, expression string, start, end time.Time) ([]DevelopmentMetricPoint, error) {
	step := math.Ceil(end.Sub(start).Seconds() / 120)
	if step < 5 {
		step = 5
	}
	if step > 300 {
		step = 300
	}
	form := url.Values{
		"query": []string{expression},
		"start": []string{start.UTC().Format(time.RFC3339Nano)},
		"end":   []string{end.UTC().Format(time.RFC3339Nano)},
		"step":  []string{strconv.FormatInt(int64(step), 10)},
	}
	endpoint := backend.endpoint + "/v1/prometheus/api/v1/query_range?db=" + url.QueryEscape(backend.database)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("X-Greptime-Timeout", "8s")
	backend.authorize(request)
	response, err := backend.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("query GreptimeDB development metrics: %w", err)
	}
	defer response.Body.Close()
	body, err := safeio.ReadAllLimit(response.Body, safeio.DefaultMaxBodyBytes)
	if err != nil {
		return nil, err
	}
	var decoded prometheusRangeResponse
	if json.Unmarshal(body, &decoded) != nil {
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return nil, fmt.Errorf("query GreptimeDB development metrics returned %s", response.Status)
		}
		return nil, errors.New("decode GreptimeDB development metrics response")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 || decoded.Status != "success" {
		if missingPrometheusMetric(decoded.Error) {
			return []DevelopmentMetricPoint{}, nil
		}
		return nil, fmt.Errorf("query GreptimeDB development metrics: %s", strings.TrimSpace(decoded.Error))
	}
	points := make([]DevelopmentMetricPoint, 0)
	for _, series := range decoded.Data.Result {
		for _, pair := range series.Values {
			if len(pair) != 2 {
				continue
			}
			var timestamp json.Number
			if json.Unmarshal(pair[0], &timestamp) != nil {
				continue
			}
			seconds, parseErr := strconv.ParseFloat(timestamp.String(), 64)
			if parseErr != nil {
				continue
			}
			var encodedValue string
			if json.Unmarshal(pair[1], &encodedValue) != nil {
				continue
			}
			value, parseErr := strconv.ParseFloat(encodedValue, 64)
			if parseErr != nil || math.IsNaN(value) || math.IsInf(value, 0) {
				continue
			}
			points = append(points, DevelopmentMetricPoint{Timestamp: time.Unix(0, int64(seconds*float64(time.Second))).UTC(), Value: value})
		}
	}
	return points, nil
}

func promLabelValue(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `"`, `\"`)
	return strings.ReplaceAll(value, "\n", `\n`)
}

func missingPrometheusMetric(value string) bool {
	value = strings.ToLower(value)
	return strings.Contains(value, "not found") || strings.Contains(value, "does not exist") || strings.Contains(value, "unknown table")
}
