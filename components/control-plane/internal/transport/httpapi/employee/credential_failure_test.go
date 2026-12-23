package employee

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
)

func TestPersonalCredentialFailureHasActionableCodeAndHidesDiagnostics(t *testing.T) {
	w := httptest.NewRecorder()
	(&Handler{}).failure(w, httptest.NewRequest(http.MethodPost, "/", nil), fmt.Errorf("private diagnostic: %w", domain.ErrPersonalCredentialRequired))
	if w.Code != 422 || !strings.Contains(w.Body.String(), "employee.personal_credential_required") || strings.Contains(w.Body.String(), "private diagnostic") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
