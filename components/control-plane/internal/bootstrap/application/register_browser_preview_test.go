package application

import (
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/browserpreview"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBrowserPreviewRouteRequiresBrowserSession(t *testing.T) {
	st := assembleSmokeStack(t)
	mux := http.NewServeMux()
	if err := registerBrowserPreview(st.life, mux, st.rt.foundation, st.rt.execution, st.c); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("GET", browserpreview.Prefix+"environment/status", nil)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code == http.StatusNotFound || response.Code == http.StatusOK {
		t.Fatalf("route not protected: %d", response.Code)
	}
}
