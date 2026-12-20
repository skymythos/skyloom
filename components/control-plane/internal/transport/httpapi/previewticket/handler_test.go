package previewticket

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/previewtoken"
)

func TestPreviewTicketIssuesValidTokenAndBlocksForbiddenTargets(t *testing.T) {
	t.Parallel()
	const signingKey = "preview-signing-key-32-bytes-minimum!!"
	h, err := New(Config{
		PreviewBaseURL: "http://preview.fusion.localhost:18083",
		ConsoleHost:    "console.fusion.localhost",
		SigningKey:     []byte(signingKey),
		TTL:            15 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 未登录被拒 401。
	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, OpenPath+"?sandboxId=sb1&port=3000", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauth.Code)
	}

	authedCtx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "u-1"})

	// 禁访 envd:49983。
	blocked := httptest.NewRecorder()
	h.ServeHTTP(blocked, httptest.NewRequest(http.MethodGet, OpenPath+"?sandboxId=sb1&port=49983", nil).WithContext(authedCtx))
	if blocked.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for 49983, got %d", blocked.Code)
	}

	// POST 签发 JSON + GET 302 跳转均生成可被 previewtoken.Verify 验过的票据。
	postRec := httptest.NewRecorder()
	postReq := httptest.NewRequest(http.MethodPost, SessionPath, strings.NewReader(`{"sandboxId":"sb-99","port":3000}`)).WithContext(authedCtx)
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Host = "console.fusion.localhost:18080"
	h.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST preview-sessions code=%d body=%s", postRec.Code, postRec.Body.String())
	}
	var env struct {
		Data struct {
			PreviewURL string `json:"previewUrl"`
		} `json:"data"`
	}
	if err := json.Unmarshal(postRec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(env.Data.PreviewURL)
	if err != nil || parsed.Host != "preview.fusion.localhost:18083" {
		t.Fatalf("unexpected previewUrl: %q", env.Data.PreviewURL)
	}
	ticket := parsed.Query().Get(previewtoken.TicketQueryParam)
	if err := previewtoken.Verify([]byte(signingKey), ticket, "sb-99", 3000, time.Now()); err != nil {
		t.Fatalf("issued ticket failed verification: %v", err)
	}

	openRec := httptest.NewRecorder()
	openReq := httptest.NewRequest(http.MethodGet, OpenPath+"?sandboxId=sb-99&port=3000", nil).WithContext(authedCtx)
	openReq.Host = "console.fusion.localhost:18080"
	h.ServeHTTP(openRec, openReq)
	if openRec.Code != http.StatusFound || !strings.HasPrefix(openRec.Header().Get("Location"), "http://preview.fusion.localhost:18083/preview/sb-99/3000/?") {
		t.Fatalf("open redirect code=%d loc=%q", openRec.Code, openRec.Header().Get("Location"))
	}
}
