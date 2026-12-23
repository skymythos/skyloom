package decode_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
)

func TestGenericJSONHelpers(t *testing.T) {
	t.Parallel()

	type payload struct {
		Name string `json:"name"`
	}

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"ok"}`))
	req.Header.Set("Content-Type", "application/json")
	got, err := decode.JSON[payload](req, 1024)
	if err != nil || got.Name != "ok" {
		t.Fatalf("decode.JSON = (%+v, %v)", got, err)
	}

	rawReq := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"no-ct"}`))
	w := httptest.NewRecorder()
	gotRaw, err := decode.JSONMaxBytes[payload](w, rawReq, 1024)
	if err != nil || gotRaw.Name != "no-ct" {
		t.Fatalf("decode.JSONMaxBytes = (%+v, %v)", gotRaw, err)
	}

	trailingReq := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"a"}{"name":"b"}`))
	if _, err := decode.JSONMaxBytes[payload](httptest.NewRecorder(), trailingReq, 1024); err == nil {
		t.Fatal("expected trailing JSON object to be rejected")
	}
}
