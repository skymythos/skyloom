package application

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/edition"
)

func TestRuntimeConfigPublishesCurrentEdition(t *testing.T) {
	t.Parallel()
	ed := edition.Current()
	if ed != edition.CE && ed != edition.EE {
		t.Fatalf("unexpected edition %q", ed)
	}
	rec := httptest.NewRecorder()
	workModeConfigHandler("all")(rec, httptest.NewRequest("GET", "/runtime-config.js", nil))
	if !strings.Contains(rec.Body.String(), `"edition":"`+ed+`"`) {
		t.Fatalf("runtime-config.js missing edition %q: %s", ed, rec.Body.String())
	}
}
