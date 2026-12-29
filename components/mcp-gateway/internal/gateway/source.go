package gateway

import (
	"context"
	"io"
	"net/http"
	"net/textproto"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/openapi"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

var headerName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

func (s *Service) normalize(ctx context.Context, source api.Source) (api.Source, error) {
	if invalidSource(source) {
		return source, ErrInvalid
	}
	if source.Auth.Type == "oauth" && source.Auth.OAuth == nil {
		source.Auth.OAuth = &api.OAuthConfig{}
	}
	if err := validAuthentication(source); err != nil {
		return source, err
	}
	if source.Type == "remote_mcp" {
		if !isGroupCollabSource(source) && !isEnterpriseIMSource(source) && s.checkURL(source.URL) != nil {
			return source, ErrInvalid
		}
		if source.Document != "" || source.DocumentURL != "" {
			return source, ErrInvalid
		}
		return source, nil
	}
	return s.normalizeDocument(ctx, source)
}

func invalidSource(source api.Source) bool {
	if source.Command != "" || len(source.Args) != 0 || len(source.Env) != 0 {
		return true
	}
	return (source.Type != "remote_mcp" && source.Type != "openapi") || invalidHeaders(source.Headers) || invalidQuery(source.Query) || len(source.AllowedTools) > 1000 || invalidTransport(source)
}

func invalidTransport(source api.Source) bool {
	if source.Type == "openapi" {
		return source.Transport != ""
	}
	switch source.Transport {
	case "", "auto", "streamable-http", "sse":
		return false
	default:
		return true
	}
}

func (s *Service) normalizeDocument(ctx context.Context, source api.Source) (api.Source, error) {
	if source.Document != "" && source.DocumentURL != "" {
		return source, ErrInvalid
	}
	if source.DocumentURL != "" {
		document, err := s.fetchDocument(ctx, source.DocumentURL)
		if err != nil {
			return source, err
		}
		source.Document = document
	}
	if len(source.Document) > 2<<20 {
		return source, ErrInvalid
	}
	resolved, err := openapi.ResolveSource(source)
	if err != nil || s.checkURL(resolved.URL) != nil {
		return source, ErrInvalid
	}
	source = resolved
	source.DocumentURL = ""
	if _, err := openapi.Compile(source); err != nil {
		return source, ErrInvalid
	}
	return source, nil
}

func validAuthentication(source api.Source) error {
	switch source.Auth.Type {
	case "none":
		if source.Auth.OAuth != nil || hasCredentialHeader(source.Headers) || len(source.Query) != 0 {
			return ErrInvalid
		}
	case "header":
		if source.Auth.OAuth != nil || len(source.Headers) == 0 || len(source.Query) != 0 {
			return ErrInvalid
		}
	case "query":
		if source.Auth.OAuth != nil || len(source.Headers) != 0 || len(source.Query) == 0 {
			return ErrInvalid
		}
	case "oauth":
		if source.Auth.OAuth == nil || hasCredentialHeader(source.Headers) || len(source.Query) != 0 {
			return ErrInvalid
		}
	case api.AuthTypeEnterpriseConnector, api.AuthTypeBuiltinGroupCollab, api.AuthTypeBuiltinEnterpriseIM:
		if source.Auth.OAuth != nil || len(source.Headers) != 0 || len(source.Query) != 0 {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	return nil
}

func hasCredentialHeader(headers map[string]string) bool {
	for name := range headers {
		if strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Cookie") {
			return true
		}
	}
	return false
}

func invalidHeaders(headers map[string]string) bool {
	if len(headers) > 64 {
		return true
	}
	seen := map[string]bool{}
	for name, value := range headers {
		canonical := textproto.CanonicalMIMEHeaderKey(name)
		if !validHeaderValue(name, value) || seen[canonical] {
			return true
		}
		if slices.Contains([]string{"Host", "Content-Length", "Connection", "Transfer-Encoding", "Proxy-Authorization", "Proxy-Authenticate", "Upgrade"}, canonical) || api.IsReservedCallerIdentityHeader(name) {
			return true
		}
		seen[canonical] = true
	}
	return false
}

func validHeaderValue(name, value string) bool {
	return headerName.MatchString(name) && !strings.ContainsAny(value, "\r\n\x00") && len(value) <= 8192
}

// invalidQuery 检查认证查询参数的形式。名称区分大小写；值在 Gateway 中已是渲染后的凭据，
// 因此只限制长度和控制字符，不在这里校验个人参数引用模板。
func invalidQuery(query map[string]string) bool {
	if len(query) > 64 {
		return true
	}
	for name, value := range query {
		if !validQueryName(name) || value == "" || len(value) > 8192 || strings.ContainsAny(value, "\r\n\x00") {
			return true
		}
	}
	return false
}

func validQueryName(name string) bool {
	if name == "" || len(name) > 128 || strings.ContainsAny(name, "{}&#=?") {
		return false
	}
	return strings.IndexFunc(name, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) < 0
}

func (s *Service) fetchDocument(ctx context.Context, address string) (string, error) {
	if s.checkURL(address) != nil {
		return "", ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", ErrInvalid
	}
	req.Header.Set("Accept", "application/json, application/yaml, text/plain")
	res, err := s.config.Client.Do(req)
	if err != nil {
		return "", classifyUpstream(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return "", &upstreamDiagnostic{code: "upstream_http_error", status: res.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, (2<<20)+1))
	if err != nil || len(raw) > 2<<20 {
		return "", ErrInvalid
	}
	return string(raw), nil
}
