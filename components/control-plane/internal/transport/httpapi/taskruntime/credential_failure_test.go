package taskruntime

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func TestPersonalCredentialFailureIncludesConfigurationGuidance(t *testing.T) {
	cases := []struct {
		name    string
		failure func(http.ResponseWriter, *http.Request, error)
		err     error
	}{
		{"chat", chatFailure, workspaceagent.ErrPersonalCredentialUnavailable},
		{"role", roleAgentFailure, collaboration.ErrPersonalCredentialRequired},
		{"task", taskCreateFailure, llmgateway.ErrSecretUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			tc.failure(w, httptest.NewRequest(http.MethodPost, "/", nil), fmt.Errorf("%w: %w", tc.err, errors.New("private diagnostic")))
			body := w.Body.String()
			if w.Code != http.StatusUnprocessableEntity || !strings.Contains(body, "personal_credential_required") || !strings.Contains(body, "API Key") || strings.Contains(body, "private diagnostic") {
				t.Fatalf("status=%d body=%s", w.Code, body)
			}
		})
	}
}
