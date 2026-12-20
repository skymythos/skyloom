package taskruntime

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
)

func TestEnvironmentConfigurationFailureStatus(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{
		{environmentconfig.ErrForbidden, 403},
		{environmentconfig.ErrMissingKeys, 422},
		{environmentconfig.ErrInvalid, 400},
		{environmentconfig.ErrNotFound, 400},
		{environmentconfig.ErrRevisionConflict, 409},
	} {
		recorder := httptest.NewRecorder()
		taskCreateFailure(recorder, httptest.NewRequest("POST", "/", nil), errors.Join(errors.New("runtime configuration"), tc.err))
		if recorder.Code != tc.status {
			t.Errorf("%v: status %d, want %d", tc.err, recorder.Code, tc.status)
		}
	}
}

func TestTaskCreatePolicyFailureStatus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"forbidden", taskpolicy.ErrForbidden, 403, "task.forbidden"},
		{"organization inactive", taskpolicy.ErrOrganizationInactive, 403, "organization.inactive"},
		{"model disabled", taskpolicy.ErrDisabled, 403, "task.model_disabled"},
		{"token exhausted", taskpolicy.ErrTokenExhausted, 429, "task.model_token_quota_exhausted"},
		{"cost exhausted", taskpolicy.ErrCostExhausted, 429, "task.model_cost_quota_exhausted"},
		{"unavailable", taskpolicy.ErrUnavailable, 503, "task.model_policy_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			taskCreateFailure(recorder, httptest.NewRequest("POST", "/", nil), errors.Join(errors.New("creation"), tc.err))
			if recorder.Code != tc.status || !strings.Contains(recorder.Body.String(), `"`+tc.code+`"`) {
				t.Fatalf("status=%d body=%s, want %d %s", recorder.Code, recorder.Body.String(), tc.status, tc.code)
			}
		})
	}
}
