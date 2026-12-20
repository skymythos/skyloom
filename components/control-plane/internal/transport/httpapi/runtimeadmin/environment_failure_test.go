package runtimeadmin

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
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
		{developmentenvironment.ErrArtifactInstallationUnavailable, 503},
		{developmentenvironment.ErrArtifactInstallationUnsupported, 422},
		{developmentenvironment.ErrArtifactInstallationConflict, 409},
		{developmentenvironment.ErrBusy, 409},
		{developmentenvironment.ErrRuntimeUpgradePlanChanged, 409},
	} {
		recorder := httptest.NewRecorder()
		developmentFailure(recorder, httptest.NewRequest("POST", "/", nil), errors.Join(errors.New("runtime configuration"), tc.err))
		if recorder.Code != tc.status {
			t.Errorf("%v: status %d, want %d", tc.err, recorder.Code, tc.status)
		}
	}
}
