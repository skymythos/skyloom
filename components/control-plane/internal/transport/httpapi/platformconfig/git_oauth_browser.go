package platformconfighttp

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"io"
	"net/http"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
)

const gitOAuthContinueScript = `const target = new URL(window.location.href); target.searchParams.set("complete", "1"); window.location.replace(target.pathname + target.search);`

//go:embed git_oauth_landing.html
var rawGitOAuthLandingHTML string

var gitOAuthLandingDocument, gitOAuthLandingCSP = buildGitOAuthLanding(rawGitOAuthLandingHTML)

// GitOAuthBrowserCallback 先建立同源文档，再携带 Strict 会话校验原用户。
// 供应商跨站导航不携带 SameSite=Strict cookie；HTTP 302 不能建立新的同源文档。
// 首次请求不消费授权事务，脚本只跳到当前站点的同一路径；完成请求仍必须通过登录校验。
func (h *Handler) GitOAuthBrowserCallback(authenticate func(http.Handler) http.Handler) http.Handler {
	secured := authenticate(http.HandlerFunc(h.GitOAuthCallback))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.RawQuery) > 16<<10 {
			h.invalid(w, r)
			return
		}
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "state", Required: true}, {Name: "code"}, {Name: "iss"}, {Name: "error"}, {Name: "error_description"}, {Name: "error_uri"}, {Name: "complete"}}})
		if err != nil || values.String("complete") != "" && values.String("complete") != "1" {
			h.invalid(w, r)
			return
		}
		if values.String("complete") == "1" {
			request := r.Clone(r.Context())
			query := request.URL.Query()
			query.Del("complete")
			request.URL.RawQuery = query.Encode()
			secured.ServeHTTP(w, request)
			return
		}
		gitOAuthLanding(w)
	})
}

func gitOAuthLanding(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", gitOAuthLandingCSP)
	_, _ = io.WriteString(w, gitOAuthLandingDocument)
}

func buildGitOAuthLanding(raw string) (string, string) {
	doc := strings.ReplaceAll(raw, "\r\n", "\n")
	style := extractInlineBlock(doc, "<style>", "</style>")
	script := extractInlineBlock(doc, "<script>", "</script>")
	if style == "" || !strings.Contains(script, gitOAuthContinueScript) {
		panic("invalid git OAuth landing template")
	}
	csp := "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; img-src 'self'; style-src 'sha256-" + cspSHA256(style) + "'; script-src 'sha256-" + cspSHA256(script) + "'"
	return doc, csp
}

func extractInlineBlock(doc, openTag, closeTag string) string {
	_, rest, ok := strings.Cut(doc, openTag)
	if !ok {
		return ""
	}
	content, _, ok := strings.Cut(rest, closeTag)
	if !ok {
		return ""
	}
	return content
}

func cspSHA256(content string) string {
	digest := sha256.Sum256([]byte(content))
	return base64.StdEncoding.EncodeToString(digest[:])
}
