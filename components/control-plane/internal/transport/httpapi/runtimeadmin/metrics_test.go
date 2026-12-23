package runtimeadmin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	development "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

type fakeDevelopmentMetrics struct {
	*fakeDevelopment
	subject, id, window string
	result              development.EnvironmentMetrics
	err                 error
}

func (f *fakeDevelopmentMetrics) Metrics(_ context.Context, p identity.Principal, id, window string) (development.EnvironmentMetrics, error) {
	f.subject, f.id, f.window = p.SubjectID, id, window
	return f.result, f.err
}

func TestDevelopmentEnvironmentMetricsRouteAndGuards(t *testing.T) {
	svc := &fakeDevelopmentMetrics{
		fakeDevelopment: &fakeDevelopment{},
		result: development.EnvironmentMetrics{
			EnvironmentID:             "dev-1",
			State:                     "running",
			Window:                    "1h",
			CPULimitMillis:            1000,
			CPUUsedMillis:             250,
			CPUUtilizationPercent:     25,
			MemoryLimitBytes:          2048 << 20,
			MemoryUsedBytes:           512 << 20,
			MemoryUtilizationPercent:  25,
			StorageLimitBytes:         10 << 30,
			StorageUsedBytes:          3 << 30,
			StorageUtilizationPercent: 30,
			Points:                    []development.EnvironmentMetricPoint{},
		},
	}
	handler := New(Services{DevelopmentEnvironments: svc})

	unauth := httptest.NewRecorder()
	handler.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/api/v1/development-environment/metrics?id=dev-1", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", unauth.Code)
	}

	for _, badPath := range []string{
		"/api/v1/development-environment/metrics",
		"/api/v1/development-environment/metrics?id=dev-1&extra=1",
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authenticatedRequest(http.MethodGet, badPath, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d, want 400", badPath, rec.Code)
		}
	}

	okRec := httptest.NewRecorder()
	handler.ServeHTTP(okRec, authenticatedRequest(http.MethodGet, "/api/v1/development-environment/metrics?id=dev-1&window=1h", nil))
	if okRec.Code != http.StatusOK || svc.subject != "user-1" || svc.id != "dev-1" || svc.window != "1h" {
		t.Fatalf("metrics response=%d body=%s svc=%+v", okRec.Code, okRec.Body.String(), svc)
	}
	var envelope struct {
		Code string                         `json:"code"`
		Data development.EnvironmentMetrics `json:"data"`
	}
	if err := json.Unmarshal(okRec.Body.Bytes(), &envelope); err != nil || envelope.Code != "ok" || envelope.Data.CPUUtilizationPercent != 25 {
		t.Fatalf("decode envelope=%+v err=%v", envelope, err)
	}
}
