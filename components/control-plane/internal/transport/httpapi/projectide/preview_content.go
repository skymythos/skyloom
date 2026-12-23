package projectide

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

//go:embed preview_bootstrap.js
var previewBootstrap string

const maxPreviewDocument = 16 << 20

var errPreviewDocument = errors.New("preview document cannot be adapted")

type previewContent struct {
	base   string
	origin *url.URL
	page   *url.URL
	port   int
}

func newPreviewContent(r *http.Request, base string, origin *url.URL, port int) previewContent {
	page := *origin
	page.Path = "/" + strings.TrimPrefix(r.URL.Path, base)
	page.RawPath = ""
	page.RawQuery = r.URL.RawQuery
	return previewContent{base: base, origin: origin, page: &page, port: port}
}

// rewriteResponse 只缓冲有界 HTML/CSS；API、SSE、二进制及 WebSocket 保持流式透传。
// 例如 /assets/app.css 被映射到当前会话前缀，不借助跨会话的根路径兜底。
func (p previewContent) rewriteResponse(res *http.Response) error {
	kind, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if !previewRewritableResponse(res, kind) {
		return nil
	}
	body, err := readPreviewDocument(res)
	if err != nil {
		return err
	}
	if kind == "text/html" {
		body, err = p.html(body)
	} else {
		body = []byte(p.css(string(body)))
	}
	if err != nil {
		return err
	}
	res.Body = io.NopCloser(bytes.NewReader(body))
	res.ContentLength = int64(len(body))
	res.Header.Set("Content-Length", strconv.Itoa(len(body)))
	for _, key := range []string{"Content-Encoding", "ETag", "Content-MD5", "Digest", "Accept-Ranges", "Content-Security-Policy-Report-Only", "X-Frame-Options"} {
		res.Header.Del(key)
	}
	// 本人项目在 Console 同源执行；项目原 CSP 会阻止路径适配脚本，改用预览嵌入边界。
	res.Header.Set("Content-Security-Policy", "frame-ancestors 'self'")
	return nil
}

func previewRewritableResponse(res *http.Response, kind string) bool {
	if kind != "text/html" && kind != "text/css" {
		return false
	}
	return res.StatusCode >= 200 && res.StatusCode != http.StatusPartialContent &&
		res.StatusCode != http.StatusNotModified && res.StatusCode != http.StatusNoContent &&
		(res.Request == nil || res.Request.Method != http.MethodHead)
}

func readPreviewDocument(res *http.Response) ([]byte, error) {
	defer func() { _ = res.Body.Close() }()
	var reader io.Reader = res.Body
	switch strings.ToLower(strings.TrimSpace(res.Header.Get("Content-Encoding"))) {
	case "", "identity":
	case "gzip":
		decoded, err := gzip.NewReader(res.Body)
		if err != nil {
			return nil, errPreviewDocument
		}
		defer func() { _ = decoded.Close() }()
		reader = decoded
	default:
		return nil, errPreviewDocument
	}
	body, err := io.ReadAll(io.LimitReader(reader, maxPreviewDocument+1))
	if err != nil || len(body) > maxPreviewDocument {
		return nil, errPreviewDocument
	}
	return body, nil
}

func (p previewContent) local(u *url.URL) bool {
	if u.Host == "" {
		return true
	}
	if strings.EqualFold(u.Host, p.origin.Host) {
		return true
	}
	host := strings.ToLower(u.Hostname())
	return p.port != 0 && u.Port() == strconv.Itoa(p.port) && (host == "localhost" || host == "127.0.0.1" || host == "::1")
}

func (p previewContent) address(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if previewEmptyAddress(trimmed) {
		return raw
	}
	u, err := url.Parse(trimmed)
	if err != nil || !p.rewritableAddress(u) {
		return raw
	}
	if strings.HasPrefix(u.Path, p.base) {
		return u.RequestURI() + fragment(u)
	}
	resolved := p.page.ResolveReference(u)
	if !p.local(resolved) {
		return raw
	}
	resolved.Path = strings.TrimSuffix(p.base, "/") + "/" + strings.TrimPrefix(resolved.Path, "/")
	resolved.RawPath = ""
	return resolved.RequestURI() + fragment(resolved)
}

func previewEmptyAddress(raw string) bool {
	return raw == "" || strings.HasPrefix(raw, "#")
}

func (p previewContent) rewritableAddress(u *url.URL) bool {
	if u.User != nil || !p.local(u) {
		return false
	}
	switch u.Scheme {
	case "", "http", "https", "ws", "wss":
		return true
	default:
		return false
	}
}

func fragment(u *url.URL) string {
	if u.Fragment == "" {
		return ""
	}
	return "#" + u.EscapedFragment()
}

type importMapDocument struct {
	Imports map[string]string            `json:"imports"`
	Scopes  map[string]map[string]string `json:"scopes,omitempty"`
}

type rawImportMap struct {
	Imports map[string]json.RawMessage            `json:"imports"`
	Scopes  map[string]map[string]json.RawMessage `json:"scopes"`
}

func (p previewContent) html(body []byte) ([]byte, error) {
	document, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, errPreviewDocument
	}
	p = p.documentBase(document)
	imports := &importMapDocument{Imports: map[string]string{"/": p.base, p.base: p.base}}
	var head *html.Node
	var visit func(*html.Node)
	visit = func(node *html.Node) {
		if node.Type == html.ElementNode {
			if node.Data == "head" {
				head = node
			}
			p.element(node, imports)
		}
		for child := node.FirstChild; child != nil; {
			next := child.NextSibling
			visit(child)
			child = next
		}
	}
	visit(document)
	if head == nil {
		return nil, errPreviewDocument
	}
	encoded, err := json.Marshal(imports)
	if err != nil {
		return nil, err
	}
	base, _ := json.Marshal(p.base)
	port := strconv.Itoa(p.port)
	bootstrap := strings.ReplaceAll(strings.ReplaceAll(previewBootstrap, "__FUSION_BASE__", string(base)), "__FUSION_PORT__", port)
	insertPreviewScript(head, "", bootstrap)
	insertPreviewScript(head, "importmap", string(encoded))
	var output bytes.Buffer
	if err := html.Render(&output, document); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func insertPreviewScript(head *html.Node, kind, content string) {
	node := &html.Node{Type: html.ElementNode, Data: "script"}
	if kind != "" {
		node.Attr = []html.Attribute{{Key: "type", Val: kind}}
	}
	node.AppendChild(&html.Node{Type: html.TextNode, Data: content})
	head.InsertBefore(node, head.FirstChild)
}

func (p previewContent) element(node *html.Node, imports *importMapDocument) {
	style := p.localStylesheet(node)
	if p.specialElement(node, imports) {
		return
	}
	p.rewriteAttributes(node)
	// CSS 正文会改写；原始完整性摘要不再对应预览字节。
	if style {
		removeAttribute(node, "integrity")
	}
	if node.Data == "style" {
		p.rewriteStyleChildren(node)
	}
}

func (p previewContent) specialElement(node *html.Node, imports *importMapDocument) bool {
	if node.Data == "meta" {
		switch {
		case strings.EqualFold(attribute(node, "http-equiv"), "Content-Security-Policy"):
			node.Parent.RemoveChild(node)
			return true
		case strings.EqualFold(attribute(node, "http-equiv"), "refresh"):
			p.refresh(node)
		}
	}
	if node.Data == "script" && attribute(node, "type") == "importmap" {
		p.mergeImports(node, imports)
		node.Parent.RemoveChild(node)
		return true
	}
	return false
}

func (p previewContent) rewriteAttributes(node *html.Node) {
	for index := range node.Attr {
		attr := &node.Attr[index]
		switch attr.Key {
		case "href", "src", "action", "formaction", "poster", "data", "background", "xlink:href":
			if node.Data == "base" && attr.Key == "href" {
				attr.Val = p.address(p.page.String())
			} else {
				attr.Val = p.address(attr.Val)
			}
		case "srcset", "imagesrcset":
			attr.Val = p.srcset(attr.Val)
		case "style":
			attr.Val = p.css(attr.Val)
		}
	}
}

func (p previewContent) rewriteStyleChildren(node *html.Node) {
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.TextNode {
			child.Data = p.css(child.Data)
		}
	}
}

func (p previewContent) documentBase(node *html.Node) previewContent {
	if node.Type == html.ElementNode && node.Data == "base" {
		if u, err := url.Parse(attribute(node, "href")); err == nil && u.User == nil && (u.Scheme == "" || u.Scheme == "http" || u.Scheme == "https") {
			p.page = p.page.ResolveReference(u)
		}
		return p
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		candidate := p.documentBase(child)
		if candidate.page != p.page {
			return candidate
		}
	}
	return p
}

func (p previewContent) localStylesheet(node *html.Node) bool {
	if node.Data != "link" || attribute(node, "rel") != "stylesheet" && attribute(node, "as") != "style" {
		return false
	}
	u, err := url.Parse(attribute(node, "href"))
	return err == nil && p.local(u)
}

func (p previewContent) refresh(node *html.Node) {
	for index := range node.Attr {
		attr := &node.Attr[index]
		if attr.Key != "content" {
			continue
		}
		prefix, rest, found := strings.Cut(attr.Val, ";")
		key, address, hasURL := strings.Cut(strings.TrimSpace(rest), "=")
		if found && hasURL && strings.EqualFold(strings.TrimSpace(key), "url") {
			attr.Val = prefix + ";url=" + p.address(strings.Trim(strings.TrimSpace(address), "\"'"))
		}
	}
}

func attribute(node *html.Node, key string) string {
	for _, attr := range node.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func removeAttribute(node *html.Node, key string) {
	attrs := node.Attr[:0]
	for _, attr := range node.Attr {
		if attr.Key != key {
			attrs = append(attrs, attr)
		}
	}
	node.Attr = attrs
}

func (p previewContent) mergeImports(node *html.Node, merged *importMapDocument) {
	if node.FirstChild == nil {
		return
	}
	var value rawImportMap
	if json.Unmarshal([]byte(node.FirstChild.Data), &value) != nil {
		return
	}
	if len(value.Imports) > 0 {
		p.mergeImportEntries(value.Imports, merged.Imports)
	}
	if len(value.Scopes) > 0 {
		merged.Scopes = p.mergeImportScopes(value.Scopes)
	}
}

func (p previewContent) mergeImportEntries(entries map[string]json.RawMessage, imports map[string]string) {
	for key, raw := range entries {
		var address string
		if json.Unmarshal(raw, &address) == nil && key != "/" && key != p.base {
			imports[key] = p.address(address)
		}
	}
}

func (p previewContent) mergeImportScopes(scopes map[string]map[string]json.RawMessage) map[string]map[string]string {
	mapped := make(map[string]map[string]string, len(scopes))
	for scope, entries := range scopes {
		if entries == nil {
			continue
		}
		rewritten := make(map[string]string, len(entries))
		for key, raw := range entries {
			var address string
			if json.Unmarshal(raw, &address) == nil {
				rewritten[key] = p.address(address)
			}
		}
		mapped[p.address(scope)] = rewritten
	}
	return mapped
}

func (p previewContent) srcset(value string) string {
	if strings.Contains(strings.ToLower(value), "data:") {
		return value
	}
	parts := strings.Split(value, ",")
	for index, part := range parts {
		fields := strings.Fields(part)
		if len(fields) != 0 {
			fields[0] = p.address(fields[0])
			parts[index] = strings.Join(fields, " ")
		}
	}
	return strings.Join(parts, ", ")
}
