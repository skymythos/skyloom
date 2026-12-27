package enterpriseconnector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

func (a *LarkAdapter) ResolveTreeLink(ctx context.Context, credential grantedCredential, rawURL string) (DocumentSourceNode, error) {
	parsed, err := trustedLarkURL(rawURL)
	if err != nil {
		return DocumentSourceNode{}, err
	}
	root, err := larkTreeRootRef(rawURL)
	if err != nil {
		return DocumentSourceNode{}, err
	}
	switch root.kind {
	case "wiki":
		item, getErr := a.wikiNode(ctx, credential.AccessToken, root.token)
		if getErr != nil {
			return DocumentSourceNode{}, getErr
		}
		node := wikiSourceNode(item)
		node.URL = "https://" + parsed.Hostname() + "/wiki/" + item.NodeToken
		return node, nil
	case "drive":
		return a.resolveDriveLink(ctx, credential.AccessToken, root.token)
	case "docx":
		metadata, getErr := a.docxMetadata(ctx, credential.AccessToken, root.token)
		if getErr != nil {
			return DocumentSourceNode{}, getErr
		}
		return DocumentSourceNode{ID: "docx:" + root.token, Name: metadata.Title, Path: safeLarkPathName(metadata.Title, root.token), URL: larkTreeDocumentURL(root.host, root.token), Kind: "document", Selectable: true}, nil
	default:
		return DocumentSourceNode{}, ErrInvalid
	}
}

type larkFileMetadata struct {
	Token string `json:"doc_token"`
	Type  string `json:"doc_type"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

func (a *LarkAdapter) fileMetadata(ctx context.Context, accessToken, token, kind string) (larkFileMetadata, error) {
	body, err := json.Marshal(map[string]any{"request_docs": []map[string]string{{"doc_token": token, "doc_type": kind}}, "with_url": true})
	if err != nil {
		return larkFileMetadata{}, err
	}
	var response struct {
		Code int `json:"code"`
		Data struct {
			Metas []larkFileMetadata `json:"metas"`
		} `json:"data"`
	}
	if err = a.requestJSON(ctx, http.MethodPost, "/open-apis/drive/v1/metas/batch_query", bytes.NewReader(body), "application/json; charset=utf-8", accessToken, &response); err != nil {
		return larkFileMetadata{}, err
	}
	if response.Code != 0 {
		return larkFileMetadata{}, larkTreeAPIError(response.Code, "file metadata")
	}
	for _, item := range response.Data.Metas {
		if item.Token == token && item.Type == kind && item.Title != "" {
			return item, nil
		}
	}
	return larkFileMetadata{}, fmt.Errorf("%w: lark source metadata is not readable", ErrProviderUnavailable)
}

func (a *LarkAdapter) resolveDriveLink(ctx context.Context, accessToken, token string) (DocumentSourceNode, error) {
	metadata, err := a.fileMetadata(ctx, accessToken, token, "folder")
	if err != nil {
		return DocumentSourceNode{}, err
	}
	return DocumentSourceNode{ID: "drive:" + token, Name: metadata.Title, Path: safeLarkPathName(metadata.Title, token), URL: metadata.URL, Kind: "folder", HasChildren: true, Selectable: true}, nil
}

func (a *WeComAdapter) exchangeWeComContentGrant(ctx context.Context, code string) (grantedCredential, error) {
	if code == "" {
		return grantedCredential{}, ErrAuthorization
	}
	token, err := a.fetchAccessToken(ctx)
	if err != nil {
		return grantedCredential{}, err
	}
	userID, _, err := a.fetchUserInfo(ctx, token, code)
	if err != nil {
		return grantedCredential{}, err
	}
	exp := time.Now().UTC().Add(7000 * time.Second)
	return grantedCredential{AccessToken: token, RefreshToken: "wecom-user:" + userID, ExpiresAt: &exp, TenantID: a.config.CorpID, Subject: userID, Scopes: []string{"wedoc:read", "wedrive:read"}}, nil
}

func (a *WeComAdapter) refreshWeComContentGrant(ctx context.Context, refreshToken string) (grantedCredential, error) {
	userID, ok := strings.CutPrefix(strings.TrimSpace(refreshToken), "wecom-user:")
	if !ok || strings.TrimSpace(userID) == "" {
		return grantedCredential{}, ErrAuthorization
	}
	token, err := a.fetchAccessToken(ctx)
	if err != nil {
		return grantedCredential{}, err
	}
	exp := time.Now().UTC().Add(7000 * time.Second)
	return grantedCredential{AccessToken: token, RefreshToken: "wecom-user:" + strings.TrimSpace(userID), ExpiresAt: &exp, TenantID: a.config.CorpID, Subject: strings.TrimSpace(userID), Scopes: []string{"wedoc:read", "wedrive:read"}}, nil
}

func (a *WeComAdapter) fetchWeComDocument(ctx context.Context, credential grantedCredential, rawURL string) (fetchedDocument, error) {
	docID, err := parseWeComDocID(rawURL)
	if err != nil {
		return fetchedDocument{}, err
	}
	title, version, err := a.fetchWeComDocInfo(ctx, credential.AccessToken, docID)
	if err != nil {
		return fetchedDocument{}, err
	}
	markdown, err := a.fetchWeComDocContent(ctx, credential.AccessToken, docID)
	if err != nil {
		return fetchedDocument{}, err
	}
	canonical := strings.TrimSpace(rawURL)
	if strings.HasPrefix(canonical, "wedoc:") {
		canonical = "https://doc.weixin.qq.com/doc/" + url.PathEscape(docID)
	}
	return fetchedDocument{Ref: ExternalDocumentRef{Provider: a.ID(), ExternalDocumentID: docID, CanonicalURL: canonical, ExternalRevision: fmt.Sprint(version)}, Title: firstNonEmptyString(title, docID), Markdown: markdown}, nil
}

func (a *WeComAdapter) fetchWeComDocInfo(ctx context.Context, token, docID string) (string, int64, error) {
	var resp struct {
		ErrCode     int `json:"errcode"`
		DocBaseInfo struct {
			DocName    string `json:"doc_name"`
			CreateTime int64  `json:"create_time"`
			ModifyTime int64  `json:"modify_time"`
		} `json:"doc_base_info"`
	}
	endpoint := a.config.APIBaseURL + "/cgi-bin/wedoc/get_doc_base_info?" + url.Values{"access_token": {token}}.Encode()
	if err := doChinaSSOJSON(ctx, a.client, "wecom", http.MethodPost, endpoint, "", map[string]string{"docid": docID}, &resp); err != nil {
		return "", 0, err
	}
	if resp.ErrCode != 0 {
		return "", 0, ErrAuthorization
	}
	ver := resp.DocBaseInfo.ModifyTime
	if ver == 0 {
		ver = resp.DocBaseInfo.CreateTime
	}
	return strings.TrimSpace(resp.DocBaseInfo.DocName), ver, nil
}

type weComDocNode struct {
	Text *struct {
		Elements []weComDocNode `json:"elements"`
	} `json:"text"`
	TextRun *struct {
		Content string `json:"content"`
	} `json:"text_run"`
	Paragraph *struct {
		Elements []weComDocNode `json:"elements"`
	} `json:"paragraph"`
	MainStory *struct {
		Body *struct {
			Contents []weComDocNode `json:"contents"`
		} `json:"body"`
	} `json:"main_story"`
}

func (a *WeComAdapter) fetchWeComDocContent(ctx context.Context, token, docID string) (string, error) {
	var resp struct {
		ErrCode  int          `json:"errcode"`
		Document weComDocNode `json:"document"`
	}
	endpoint := a.config.APIBaseURL + "/cgi-bin/wedoc/document/get?" + url.Values{"access_token": {token}}.Encode()
	if err := doChinaSSOJSON(ctx, a.client, "wecom", http.MethodPost, endpoint, "", map[string]string{"docid": docID}, &resp); err != nil {
		return "", err
	}
	if resp.ErrCode != 0 {
		return "", ErrAuthorization
	}
	var out strings.Builder
	extractWeComDocText(resp.Document, &out)
	text := strings.TrimSpace(out.String())
	if text == "" {
		return "", ErrInvalid
	}
	return text, nil
}

func extractWeComDocText(n weComDocNode, out *strings.Builder) {
	if n.TextRun != nil && n.TextRun.Content != "" {
		out.WriteString(n.TextRun.Content)
	}
	if n.Text != nil {
		for _, child := range n.Text.Elements {
			extractWeComDocText(child, out)
		}
	}
	if n.Paragraph != nil {
		for _, child := range n.Paragraph.Elements {
			extractWeComDocText(child, out)
		}
		out.WriteByte('\n')
	}
	if n.MainStory == nil || n.MainStory.Body == nil {
		return
	}
	for _, child := range n.MainStory.Body.Contents {
		extractWeComDocText(child, out)
	}
}

func (a *WeComAdapter) BrowseTree(ctx context.Context, credential grantedCredential, parentID, cursor string) (DocumentSourcePage, error) {
	if strings.TrimSpace(credential.Subject) == "" {
		return DocumentSourcePage{}, ErrAuthorization
	}
	if strings.TrimSpace(parentID) == "" {
		return a.browseWeComSpaces(ctx, credential.AccessToken, credential.Subject, cursor)
	}
	return a.browseWeComFiles(ctx, credential.AccessToken, credential.Subject, parentID, cursor)
}

func (a *WeComAdapter) browseWeComSpaces(ctx context.Context, token, userID, cursor string) (DocumentSourcePage, error) {
	var resp struct {
		ErrCode   int      `json:"errcode"`
		SpaceList []string `json:"spaceid_list"`
		NextStart int      `json:"next_start"`
		HasMore   bool     `json:"has_more"`
	}
	endpoint := a.config.APIBaseURL + "/cgi-bin/wedrive/space_list?" + url.Values{"access_token": {token}}.Encode()
	body := struct {
		UserID string `json:"userid"`
		Start  string `json:"start,omitempty"`
	}{UserID: userID, Start: cursor}
	if err := doChinaSSOJSON(ctx, a.client, "wecom", http.MethodPost, endpoint, "", body, &resp); err != nil {
		return DocumentSourcePage{}, err
	}
	if resp.ErrCode != 0 {
		return DocumentSourcePage{}, ErrAuthorization
	}
	nodes := make([]DocumentSourceNode, 0, len(resp.SpaceList))
	for _, id := range resp.SpaceList {
		if strings.TrimSpace(id) == "" {
			continue
		}
		nodes = append(nodes, DocumentSourceNode{ID: "space:" + id, Name: id, Path: safeLarkPathName(id, id), Kind: "space", HasChildren: true, Selectable: false})
	}
	next := ""
	if resp.HasMore {
		next = fmt.Sprint(resp.NextStart)
	}
	return DocumentSourcePage{Nodes: nodes, NextCursor: next}, nil
}

func (a *WeComAdapter) browseWeComFiles(ctx context.Context, token, userID, parentID, cursor string) (DocumentSourcePage, error) {
	spaceID, fatherID := parseWeComParent(parentID)
	if spaceID == "" {
		return DocumentSourcePage{}, ErrInvalid
	}
	var resp struct {
		ErrCode  int  `json:"errcode"`
		HasMore  bool `json:"has_more"`
		Next     int  `json:"next_start"`
		FileList struct {
			Item []struct {
				FileID   string `json:"fileid"`
				FileName string `json:"file_name"`
				FileType int    `json:"file_type"`
				URL      string `json:"url"`
			} `json:"item"`
		} `json:"file_list"`
	}
	endpoint := a.config.APIBaseURL + "/cgi-bin/wedrive/file_list?" + url.Values{"access_token": {token}}.Encode()
	body := struct {
		UserID   string `json:"userid"`
		SpaceID  string `json:"spaceid"`
		FatherID string `json:"fatherid,omitempty"`
		Cursor   string `json:"start,omitempty"`
	}{UserID: userID, SpaceID: spaceID, FatherID: fatherID, Cursor: cursor}
	if err := doChinaSSOJSON(ctx, a.client, "wecom", http.MethodPost, endpoint, "", body, &resp); err != nil {
		return DocumentSourcePage{}, err
	}
	if resp.ErrCode != 0 {
		return DocumentSourcePage{}, ErrAuthorization
	}
	nodes := make([]DocumentSourceNode, 0, len(resp.FileList.Item))
	for _, item := range resp.FileList.Item {
		if strings.TrimSpace(item.FileID) == "" {
			continue
		}
		name := firstNonEmptyString(item.FileName, item.FileID)
		isFolder := item.FileType == 1
		id, kind := "wedoc:"+item.FileID, "document"
		if isFolder {
			id, kind = "folder:"+spaceID+":"+item.FileID, "folder"
		}
		nodes = append(nodes, DocumentSourceNode{ID: id, ParentID: parentID, Name: name, Path: safeLarkPathName(name, item.FileID), URL: item.URL, Kind: kind, HasChildren: isFolder, Selectable: !isFolder})
	}
	next := ""
	if resp.HasMore {
		next = fmt.Sprint(resp.Next)
	}
	return DocumentSourcePage{Nodes: nodes, NextCursor: next}, nil
}

func (a *WeComAdapter) ResolveTreeLink(ctx context.Context, credential grantedCredential, rawURL string) (DocumentSourceNode, error) {
	doc, err := a.fetchWeComDocument(ctx, credential, rawURL)
	if err != nil {
		return DocumentSourceNode{}, err
	}
	id := doc.Ref.ExternalDocumentID
	return DocumentSourceNode{ID: "wedoc:" + id, Name: doc.Title, Path: safeLarkPathName(doc.Title, id), URL: doc.Ref.CanonicalURL, Kind: "document", Selectable: true}, nil
}

func (a *WeComAdapter) ListTree(ctx context.Context, credential grantedCredential, rawRoot string) ([]documentsync.ProviderDocument, string, error) {
	doc, err := a.fetchWeComDocument(ctx, credential, rawRoot)
	if err != nil {
		return nil, "", err
	}
	return []documentsync.ProviderDocument{{ExternalID: doc.Ref.ExternalDocumentID, Name: doc.Title, Path: safeLarkPathName(doc.Title, doc.Ref.ExternalDocumentID), CanonicalURL: doc.Ref.CanonicalURL, Revision: doc.Ref.ExternalRevision}}, "", nil
}

func (a *WeComAdapter) FetchTreeDocument(ctx context.Context, credential grantedCredential, document documentsync.ProviderDocument) (documentsync.ProviderContent, error) {
	fetched, err := a.fetchWeComDocument(ctx, credential, "wedoc:"+document.ExternalID)
	if err != nil {
		return documentsync.ProviderContent{}, err
	}
	return documentsync.ProviderContent{Body: []byte(fetched.Markdown), MediaType: "text/markdown"}, nil
}

func parseWeComParent(parentID string) (string, string) {
	if spaceID, ok := strings.CutPrefix(strings.TrimSpace(parentID), "space:"); ok {
		return strings.TrimSpace(spaceID), ""
	}
	if rest, ok := strings.CutPrefix(strings.TrimSpace(parentID), "folder:"); ok {
		spaceID, fatherID, found := strings.Cut(rest, ":")
		if found {
			return strings.TrimSpace(spaceID), strings.TrimSpace(fatherID)
		}
	}
	return "", ""
}

func parseWeComDocID(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if id, ok := strings.CutPrefix(trimmed, "wedoc:"); ok && strings.TrimSpace(id) != "" {
		return strings.TrimSpace(id), nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme != "https" || !isWeComDocHost(parsed.Hostname()) {
		return "", ErrInvalid
	}
	if docID := strings.TrimSpace(parsed.Query().Get("docid")); docID != "" {
		return docID, nil
	}
	return parseWeComDocPath(strings.Split(strings.Trim(parsed.Path, "/"), "/"))
}

func isWeComDocHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "doc.weixin.qq.com" || h == "work.weixin.qq.com"
}

func parseWeComDocPath(parts []string) (string, error) {
	if len(parts) < 2 || parts[1] == "" {
		return "", ErrInvalid
	}
	switch parts[0] {
	case "doc", "smartsheet", "sheet":
		return parts[1], nil
	default:
		return "", ErrInvalid
	}
}

var _ larkTreeBrowser = (*WeComAdapter)(nil)
var _ larkTreeProvider = (*WeComAdapter)(nil)
