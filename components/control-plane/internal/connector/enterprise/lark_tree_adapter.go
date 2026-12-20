package enterpriseconnector

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

// ListTree 枚举目录覆盖的新版文档，同一真实文档只返回一次。
func (a *LarkAdapter) ListTree(ctx context.Context, credential grantedCredential, rawRoot string) ([]documentsync.ProviderDocument, string, error) {
	root, err := larkTreeRootRef(rawRoot)
	if err != nil {
		return nil, "", err
	}
	var values []documentsync.ProviderDocument
	var checkpoint string
	switch root.kind {
	case "drive":
		values, checkpoint, err = a.listDriveTree(ctx, credential.AccessToken, root)
	case "wiki":
		values, checkpoint, err = a.listWikiTree(ctx, credential.AccessToken, root)
	case "docx":
		values, checkpoint, err = a.listSingleTreeDocument(ctx, credential.AccessToken, root)
	default:
		err = ErrInvalid
	}
	if err != nil {
		return nil, "", err
	}
	return uniqueTreeDocuments(values), checkpoint, nil
}

func uniqueTreeDocuments(values []documentsync.ProviderDocument) []documentsync.ProviderDocument {
	sort.Slice(values, func(i, j int) bool {
		if values[i].Path == values[j].Path {
			return values[i].ExternalID < values[j].ExternalID
		}
		return values[i].Path < values[j].Path
	})
	seen := make(map[string]bool, len(values))
	result := make([]documentsync.ProviderDocument, 0, len(values))
	for _, value := range values {
		if !seen[value.ExternalID] {
			result = append(result, value)
			seen[value.ExternalID] = true
		}
	}
	return result
}

func (a *LarkAdapter) FetchTreeDocument(ctx context.Context, credential grantedCredential, document documentsync.ProviderDocument) (documentsync.ProviderContent, error) {
	if !validLarkToken(document.ExternalID) {
		return documentsync.ProviderContent{}, ErrInvalid
	}
	fetched, err := a.fetchDocxContent(ctx, credential, document.ExternalID, document.CanonicalURL)
	if err != nil {
		return documentsync.ProviderContent{}, err
	}
	return documentsync.ProviderContent{Body: []byte(fetched.Markdown), MediaType: "text/markdown"}, nil
}

func larkTreeRootRef(raw string) (larkTreeRoot, error) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "wiki:") || strings.HasPrefix(raw, "drive:") || strings.HasPrefix(raw, "docx:") {
		return larkTreeSourceID(raw)
	}
	parsed, err := trustedLarkURL(raw)
	if err != nil {
		return larkTreeRoot{}, err
	}
	return larkURLTreeRoot(parsed)
}

func larkURLTreeRoot(parsed *url.URL) (larkTreeRoot, error) {
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) == 3 {
		return larkDriveURLRoot(parsed.Hostname(), parts)
	}
	if len(parts) != 2 || !validLarkToken(parts[1]) {
		return larkTreeRoot{}, ErrInvalid
	}
	root := larkTreeRoot{kind: parts[0], token: parts[1], host: parsed.Hostname()}
	switch root.kind {
	case "folder":
		root.kind = "drive"
	case "wiki", "docx":
	default:
		return larkTreeRoot{}, ErrInvalid
	}
	return root, nil
}

func larkDriveURLRoot(host string, parts []string) (larkTreeRoot, error) {
	if parts[0] != "drive" || parts[1] != "folder" || !validLarkToken(parts[2]) {
		return larkTreeRoot{}, ErrInvalid
	}
	return larkTreeRoot{kind: "drive", token: parts[2], host: host}, nil
}

func larkTreeSourceID(raw string) (larkTreeRoot, error) {
	parts := strings.Split(raw, ":")
	switch parts[0] {
	case "wiki":
		return larkWikiSourceID(parts)
	case "drive", "docx":
		if len(parts) != 2 || !validLarkToken(parts[1]) {
			return larkTreeRoot{}, ErrInvalid
		}
		return larkTreeRoot{kind: parts[0], token: parts[1]}, nil
	default:
		return larkTreeRoot{}, ErrInvalid
	}
}

func larkWikiSourceID(parts []string) (larkTreeRoot, error) {
	if len(parts) < 2 || len(parts) > 3 {
		return larkTreeRoot{}, ErrInvalid
	}
	for _, token := range parts[1:] {
		if !validLarkToken(token) {
			return larkTreeRoot{}, ErrInvalid
		}
	}
	root := larkTreeRoot{kind: "wiki", spaceID: parts[1]}
	if len(parts) == 3 {
		root.token = parts[2]
	}
	return root, nil
}

func trustedLarkURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, ErrInvalid
	}
	if !validLarkURLOrigin(parsed) {
		return nil, ErrInvalid
	}
	host := strings.ToLower(parsed.Hostname())
	if !strings.HasSuffix(host, ".feishu.cn") && !strings.HasSuffix(host, ".larksuite.com") && host != "feishu.cn" && host != "larksuite.com" {
		return nil, ErrInvalid
	}
	return parsed, nil
}

func validLarkURLOrigin(parsed *url.URL) bool {
	return parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil && parsed.Port() == "" && parsed.RawPath == ""
}

func larkNodeName(name, fallback string) string {
	if strings.TrimSpace(name) == "" {
		return fallback
	}
	return name
}

func larkDocumentType(value string) bool { return strings.EqualFold(strings.TrimSpace(value), "docx") }

func validLarkToken(value string) bool {
	return len(value) >= 6 && len(value) <= 256 && !strings.ContainsAny(value, "/:?#\\\r\n\x00 ")
}

func safeLarkPathName(name, fallback string) string {
	name = strings.TrimSpace(strings.NewReplacer("/", "-", "\\", "-", "\x00", "").Replace(name))
	if name == "" || name == "." || name == ".." {
		return fallback
	}
	return name
}

func maxText(left, right string) string {
	if right > left {
		return right
	}
	return left
}

func canonicalLarkTreeURL(_ string, value string) string { return value }

func larkTreeDocumentURL(host, token string) string {
	if host == "" {
		return ""
	}
	return "https://" + host + "/docx/" + url.PathEscape(token)
}

func larkTreePath(parent, name, token string) string {
	return path.Join(parent, safeLarkPathName(name, token))
}

func larkTreePageToken(next string, more bool, seen map[string]bool) (string, error) {
	if !more {
		return "", nil
	}
	if next == "" || len(next) > 4096 || seen[next] {
		return "", fmt.Errorf("%w: lark pagination stalled", ErrProviderUnavailable)
	}
	seen[next] = true
	return next, nil
}
