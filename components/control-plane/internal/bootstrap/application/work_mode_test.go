package application

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorkModeConfiguration(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"all", "workflow", "cowork"} {
		if err := validateWorkMode(mode); err != nil {
			t.Fatal(err)
		}
		recorder := httptest.NewRecorder()
		workModeConfigHandler(mode)(recorder, httptest.NewRequest("GET", "/runtime-config.js", nil))
		if !strings.Contains(recorder.Body.String(), `"workMode":"`+mode+`"`) || recorder.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("startup mode was not published without caching")
		}
	}
	if validateWorkMode("unknown") == nil {
		t.Fatal("invalid mode accepted")
	}
}
