package projectide

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func contentFixture() previewContent {
	origin, _ := url.Parse("https://console.example.com")
	base := embeddedBase(scope{"w1", "c1"}, 5173)
	r := httptest.NewRequest("GET", origin.String()+base+"nested/index.html", nil)
	return newPreviewContent(r, base, origin, 5173)
}

func TestPreviewAddressesKeepCurrentScope(t *testing.T) {
	p := contentFixture()
	for _, tc := range []struct{ input, want string }{
		{"/assets/app.js?x=1#part", p.base + "assets/app.js?x=1#part"},
		{"./image.png", p.base + "nested/image.png"},
		{"../image.png", p.base + "image.png"},
		{p.base + "already.js", p.base + "already.js"},
		{"https://console.example.com/api", p.base + "api"},
		{"http://127.0.0.1:5173/api", p.base + "api"},
		{"http://127.0.0.1:8081/internal", "http://127.0.0.1:8081/internal"},
		{"https://cdn.example.net/app.js", "https://cdn.example.net/app.js"},
		{"data:image/png;base64,abc", "data:image/png;base64,abc"},
		{"#section", "#section"},
		{"mailto:user@example.com", "mailto:user@example.com"},
	} {
		if got := p.address(tc.input); got != tc.want {
			t.Errorf("%q: %q != %q", tc.input, got, tc.want)
		}
	}
}

func TestPreviewHTMLAdaptsBeforeProjectScripts(t *testing.T) {
	p := contentFixture()
	input := `<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="script-src 'none'">
<script type="importmap">{"imports":{"react":"/vendor/react.js"},"scopes":{"/src/":{"other":"./other.js"}}}</script>
<link rel="stylesheet" href="/style.css" integrity="sha256-old"><style>.x{background:url('../image.png')}</style>
<script type="module" src="/src/main.js"></script></head><body><img src="./image.png" srcset="/small.png 1x, /large.png 2x"><form action="/api/save"></form><script>fetch('/api')</script></body></html>`
	output, err := p.html([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	text := string(output)
	for _, wanted := range []string{
		`this.base = "` + p.base + `"`, `"/":"` + p.base + `"`, `"react":"` + p.base + `vendor/react.js"`,
		`href="` + p.base + `style.css"`, `src="` + p.base + `src/main.js"`,
		`src="` + p.base + `nested/image.png"`, `action="` + p.base + `api/save"`,
		`url('` + p.base + `image.png')`, p.base + `small.png 1x, ` + p.base + `large.png 2x`,
	} {
		if !strings.Contains(text, wanted) {
			t.Errorf("missing %s", wanted)
		}
	}
	if strings.Contains(text, "integrity=") || strings.Contains(text, `http-equiv="Content-Security-Policy"`) {
		t.Fatal("project policy prevents preview adaptation")
	}
	if strings.Index(text, "this.base =") > strings.Index(text, `src="`+p.base+`src/main.js"`) {
		t.Fatal("bootstrap executes after project script")
	}
}

func TestPreviewCSSKeepsCommentsAndStrings(t *testing.T) {
	p := contentFixture()
	input := `/* url('/do-not-change') */ .x { content: "url('/text')"; background: URL('/image.png'); mask: url(data:image/png,abc) } @import "../main.css" screen; @import url("/other.css");`
	output := p.css(input)
	for _, wanted := range []string{`/* url('/do-not-change') */`, `content: "url('/text')"`, `URL('` + p.base + `image.png')`, `url(data:image/png,abc)`, `@import "` + p.base + `main.css" screen`, `url("` + p.base + `other.css")`} {
		if !strings.Contains(output, wanted) {
			t.Errorf("missing %q in %s", wanted, output)
		}
	}
}

func TestPreviewResponseDecodesAndInvalidatesEntityHeaders(t *testing.T) {
	var compressed bytes.Buffer
	encoder := gzip.NewWriter(&compressed)
	_, _ = encoder.Write([]byte(`<h1>HTML</h1><img src="/image.png">`))
	_ = encoder.Close()
	res := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}, "Content-Encoding": {"gzip"}, "Etag": {"old"}}, Body: io.NopCloser(&compressed)}
	if err := contentFixture().rewriteResponse(res); err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	if res.Header.Get("Content-Encoding") != "" || res.Header.Get("ETag") != "" || res.ContentLength != int64(len(body)) || !strings.Contains(string(body), "this.base =") {
		t.Fatalf("headers=%v body=%s", res.Header, body)
	}
}

func TestPreviewResponsePreservesStreamsAndBinary(t *testing.T) {
	for _, kind := range []string{"application/json", "text/event-stream", "image/png", "application/javascript"} {
		reader := io.NopCloser(strings.NewReader("unchanged"))
		res := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {kind}}, Body: reader}
		if err := contentFixture().rewriteResponse(res); err != nil || res.Body != reader {
			t.Fatalf("%s was buffered: %v", kind, err)
		}
	}
	for _, encoding := range []string{"br", "gzip"} {
		res := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}, "Content-Encoding": {encoding}}, Body: io.NopCloser(strings.NewReader("invalid"))}
		if err := contentFixture().rewriteResponse(res); err == nil {
			t.Fatalf("invalid encoding %s accepted", encoding)
		}
	}
}

func TestPreviewFilesRouteRequiresScopeAndCannotEscape(t *testing.T) {
	base := EmbeddedPrefix + "workspaces/w1/conversations/c1/files/project/"
	for _, suffix := range []string{"index.html", "nested/%E4%B8%AD%E6%96%87.html"} {
		u, _ := url.Parse(base + suffix)
		route, ok := parsePreviewPath(u)
		if !ok || route.fileScope != "project" || route.port != 0 || route.base != base {
			t.Fatalf("%s %+v", suffix, route)
		}
	}
	for _, suffix := range []string{"../secret", "%2e%2e/secret", "x%2fy", "x%5cy", "%252e%252e/secret"} {
		u, _ := url.Parse(base + suffix)
		if _, ok := parsePreviewPath(u); ok {
			t.Errorf("accepted %s", suffix)
		}
	}
}

func TestPreviewBaseAndRefreshKeepNestedDirectory(t *testing.T) {
	p := contentFixture()
	body, err := p.html([]byte(`<head><base href="assets/"><meta http-equiv="refresh" content="2;URL='../next.html'"></head><body><img src="pixel.svg"><script>fetch('./data.json')</script></body>`))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`href="` + p.base + `nested/assets/"`, `src="` + p.base + `nested/assets/pixel.svg"`, `content="2;url=` + p.base + `nested/next.html"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("missing %s in %s", want, body)
		}
	}
	if strings.Contains(string(body), "/assets/assets/") {
		t.Fatal("base was applied twice")
	}
	external, err := p.html([]byte(`<base href="https://cdn.example.net/site/"><img src="logo.svg">`))
	if err != nil || !strings.Contains(string(external), `src="logo.svg"`) {
		t.Fatalf("external base: %s %v", external, err)
	}
}

func TestPreviewHeadAndCSSResponseSemantics(t *testing.T) {
	p := contentFixture()
	res := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/css"}}, Body: io.NopCloser(strings.NewReader(`.x{background:url('/asset.svg')}`))}
	if err := p.rewriteResponse(res); err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(body), p.base+"asset.svg") {
		t.Fatal(string(body))
	}
	for _, status := range []int{http.StatusSwitchingProtocols, http.StatusNoContent, http.StatusPartialContent, http.StatusNotModified} {
		reader := io.NopCloser(strings.NewReader("unchanged"))
		res := &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"text/html"}}, Body: reader}
		if err := p.rewriteResponse(res); err != nil || res.Body != reader {
			t.Fatal("empty or upgrade response was rewritten", err)
		}
	}
	reader := io.NopCloser(strings.NewReader(""))
	res = &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: reader, Request: &http.Request{Method: "HEAD"}}
	if err := p.rewriteResponse(res); err != nil || res.Body != reader {
		t.Fatal("HEAD response was rewritten", err)
	}
}
