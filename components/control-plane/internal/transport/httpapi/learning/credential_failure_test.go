package learning

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
)

func TestPersonalCredentialFailureIsActionableAndDoesNotExposeDiagnostics(t *testing.T) {
	w := httptest.NewRecorder()
	failure(w, httptest.NewRequest(http.MethodPost, "/", nil), fmt.Errorf("private diagnostic: %w", employee.ErrPersonalCredentialRequired))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "learning.personal_credential_required") || strings.Contains(w.Body.String(), "private diagnostic") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
