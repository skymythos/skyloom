package taskruntime

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
)

func TestTaskGitSelectionFailureDiagnostics(t *testing.T) {
	for _, handler := range []func(http.ResponseWriter, *http.Request, error){taskCreateFailure, taskOperationFailure} {
		for _, test := range []struct {
			err    error
			status int
			code   string
		}{
			{gitconnector.ErrConnectionAmbiguous, 409, "task.git_connection_ambiguous"},
			{gitconnector.ErrNotFound, 422, "task.git_credential_unavailable"},
			{gitconnector.ErrSecretUnavailable, 422, "task.git_credential_unavailable"},
			{gitconnector.ErrRevisionConflict, 409, "task.git_revision_conflict"},
		} {
			recorder := httptest.NewRecorder()
			handler(recorder, httptest.NewRequest("POST", "/", nil), errors.Join(errors.New("task operation"), test.err))
			if recorder.Code != test.status || !strings.Contains(recorder.Body.String(), test.code) {
				t.Fatalf("%v: status=%d body=%s", test.err, recorder.Code, recorder.Body.String())
			}
		}
	}
}
