package platformconfighttp

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
)

const gitOAuthContinueScript = `const target = new URL(window.location.href); target.searchParams.set("complete", "1"); window.location.replace(target.pathname + target.search);`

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
	digest := sha256.Sum256([]byte(gitOAuthContinueScript))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; script-src 'sha256-"+base64.StdEncoding.EncodeToString(digest[:])+"'")
	_, _ = io.WriteString(w, `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><title>正在完成授权</title><p>正在完成授权…</p><noscript>请启用 JavaScript 后重试授权。</noscript><script>`+gitOAuthContinueScript+`</script></html>`)
}
