package enterpriseconnector

import (
	"net/url"
	"path"
	"strings"
	"testing"
)

func FuzzExternalKnowledgePath(f *testing.F) {
	f.Add("lark", "doc-123_abc.v1")
	f.Add("feishu", ".hidden")
	f.Add("lark", "../secret")
	f.Add("", "doc")
	f.Add("LARK", strings.Repeat("a", 181))
	f.Fuzz(func(t *testing.T, provider, documentID string) {
		got, err := externalKnowledgePath(provider, documentID)
		if err != nil {
			return
		}
		if !strings.HasPrefix(got, "external/") || !strings.HasSuffix(got, ".md") {
			t.Fatalf("unexpected path envelope %q", got)
		}
		if strings.Contains(got, "//") || strings.Contains(got, `\`) {
			t.Fatalf("unsafe path %q", got)
		}
	})
}

func FuzzSafeReturnToAndConsoleOrigin(f *testing.F) {
	f.Add("/workspaces/default", "https://console.example.com")
	f.Add("//evil.example.com", "http://127.0.0.1:8080")
	f.Add("/ok\r\nInjected: 1", "https://user:pass@example.com")
	f.Add("", "https://example.com/path?a=1#frag")
	f.Fuzz(func(t *testing.T, returnTo, origin string) {
		if safeReturnTo(returnTo) && returnTo != "" {
			if !strings.HasPrefix(returnTo, "/") || strings.HasPrefix(returnTo, "//") || strings.ContainsAny(returnTo, "\r\n") {
				t.Fatalf("accepted unsafe returnTo %q", returnTo)
			}
		}
		if !validConsoleOrigin(origin) {
			return
		}
		parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(origin), "/"))
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			t.Fatalf("accepted invalid console origin %q", origin)
		}
		if parsed.Path != "" && (strings.Contains(parsed.Path, "..") || strings.Contains(parsed.Path, "\\") || strings.Contains(parsed.Path, "//") || path.Clean(parsed.Path) != parsed.Path) {
			t.Fatalf("accepted invalid console origin path %q", origin)
		}
	})
}
