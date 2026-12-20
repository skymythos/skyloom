package taskruntime

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
)

func TestTaskOperationFailureMapsStageNotRunningAndSandboxUnavailable(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "stage not running maps to 409",
			err:        taskcontract.ErrStageNotRunning,
			wantStatus: http.StatusConflict,
			wantCode:   "worknode.not_running",
		},
		{
			name:       "sandbox route unavailable maps to 503",
			err:        taskcontract.ErrSandboxRouteUnavailable,
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "task.sandbox_unavailable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/cancel", nil)
			rec := httptest.NewRecorder()
			taskOperationFailure(rec, req, tc.err)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.wantCode) {
				t.Fatalf("body = %q, want error code %q", rec.Body.String(), tc.wantCode)
			}
		})
	}
}
