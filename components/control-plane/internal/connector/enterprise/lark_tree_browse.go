package enterpriseconnector

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

// DocumentSourceNode 是个人授权可读取的来源节点；ID可直接用于同步范围。
// Path相对本页父节点，由调用方依据ParentID组成完整展示路径。
// URL仅携带供应商返回或已验证的原始链接，不推测租户域名。
type DocumentSourceNode struct {
	ID                string `json:"id"`
	ParentID          string `json:"parentId,omitempty"`
	Name              string `json:"name"`
	Path              string `json:"path"`
	URL               string `json:"url,omitempty"`
	Kind              string `json:"kind"`
	HasChildren       bool   `json:"hasChildren"`
	Selectable        bool   `json:"selectable"`
	UnsupportedReason string `json:"unsupportedReason,omitempty"`
}

// DocumentSourcePage 保留供应商分页游标，空NextCursor表示本页结束。
type DocumentSourcePage struct {
	Nodes      []DocumentSourceNode `json:"nodes"`
	NextCursor string               `json:"nextCursor,omitempty"`
}

type larkTreeBrowser interface {
	BrowseTree(context.Context, grantedCredential, string, string) (DocumentSourcePage, error)
	ResolveTreeLink(context.Context, grantedCredential, string) (DocumentSourceNode, error)
}

type documentBrowserAccess struct {
	connection ContentConnection
	grant      grantedCredential
	runtime    providerRuntime
	browser    larkTreeBrowser
}

func (p *DocumentTreeProvider) documentBrowser(ctx context.Context, connectionID, workspaceID, userID string) (documentBrowserAccess, error) {
	connection, _, err := p.service.repository.GetConnection(ctx, strings.TrimSpace(connectionID))
	if err != nil || connection.Status != ConnectionActive || connection.OwnerUserID != strings.TrimSpace(userID) || strings.TrimSpace(userID) == "" || connection.WorkspaceID != strings.TrimSpace(workspaceID) {
		return documentBrowserAccess{}, ErrForbidden
	}
	root := documentsync.SourceRoot{ConnectionID: connection.ID, WorkspaceID: connection.WorkspaceID, Provider: connection.Provider}
	connection, grant, runtime, err := p.service.documentSyncGrant(ctx, root)
	if err != nil {
		return documentBrowserAccess{}, err
	}
	browser, ok := runtime.provider.(larkTreeBrowser)
	if !ok {
		return documentBrowserAccess{}, ErrProviderUnavailable
	}
	return documentBrowserAccess{connection: connection, grant: grant, runtime: runtime, browser: browser}, nil
}

// Browse 只枚举当前用户在指定工作区的个人授权内容，返回前复验撤权与配置代次。
func (p *DocumentTreeProvider) Browse(ctx context.Context, connectionID, workspaceID, userID, parentID, cursor string) (DocumentSourcePage, error) {
	access, err := p.documentBrowser(ctx, connectionID, workspaceID, userID)
	if err != nil {
		return DocumentSourcePage{}, mapDocumentSyncError(err)
	}
	page, err := access.browser.BrowseTree(ctx, access.grant, parentID, cursor)
	if err == nil {
		err = p.service.verifyGrantUse(ctx, access.connection, access.grant, access.runtime)
	}
	if err != nil {
		return DocumentSourcePage{}, mapDocumentSyncError(err)
	}
	return page, nil
}

// ResolveLink 将已验证的飞书/Lark链接解析为真实来源节点，不返回旧代次的解析结果。
func (p *DocumentTreeProvider) ResolveLink(ctx context.Context, connectionID, workspaceID, userID, rawURL string) (DocumentSourceNode, error) {
	access, err := p.documentBrowser(ctx, connectionID, workspaceID, userID)
	if err != nil {
		return DocumentSourceNode{}, mapDocumentSyncError(err)
	}
	node, err := access.browser.ResolveTreeLink(ctx, access.grant, rawURL)
	if err == nil {
		err = p.service.verifyGrantUse(ctx, access.connection, access.grant, access.runtime)
	}
	if err != nil {
		return DocumentSourceNode{}, mapDocumentSyncError(err)
	}
	return node, nil
}

var _ larkTreeBrowser = (*LarkAdapter)(nil)

func (a *DingTalkAdapter) exchangeDingTalkContentToken(ctx context.Context, grantType, codeOrToken string) (grantedCredential, error) {
	if codeOrToken == "" {
		return grantedCredential{}, ErrAuthorization
	}
	payload := map[string]string{"clientId": a.config.ClientID, "clientSecret": a.config.ClientSecret, "grantType": grantType}
	if grantType == "refresh_token" {
		payload["refreshToken"] = codeOrToken
	} else {
		payload["code"] = codeOrToken
	}
	var resp struct {
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
		ExpireIn     int64  `json:"expireIn"`
	}
	if err := doChinaSSOJSON(ctx, a.client, "dingtalk", http.MethodPost, a.config.APIBaseURL+"/v1.0/oauth2/userAccessToken", "", payload, &resp); err != nil {
		return grantedCredential{}, err
	}
	if strings.TrimSpace(resp.AccessToken) == "" {
		return grantedCredential{}, ErrAuthorization
	}
	grant := grantedCredential{AccessToken: strings.TrimSpace(resp.AccessToken), RefreshToken: strings.TrimSpace(resp.RefreshToken), TenantID: a.config.CorpID, Scopes: []string{"openid", "corpid"}}
	if resp.ExpireIn > 0 {
		exp := time.Now().UTC().Add(time.Duration(resp.ExpireIn) * time.Second)
		grant.ExpiresAt = &exp
	}
	if grantType == "authorization_code" {
		unionID, _, _, err := a.fetchCurrentUser(ctx, grant.AccessToken)
		if err != nil {
			return grantedCredential{}, err
		}
		grant.Subject = unionID
	}
	return grant, nil
}

func (a *DingTalkAdapter) ensureDingTalkOperator(ctx context.Context, credential grantedCredential) (string, error) {
	if s := strings.TrimSpace(credential.Subject); s != "" {
		return s, nil
	}
	unionID, _, _, err := a.fetchCurrentUser(ctx, credential.AccessToken)
	return unionID, err
}

func (a *DingTalkAdapter) fetchDingTalkDocument(ctx context.Context, credential grantedCredential, rawURL string) (fetchedDocument, error) {
	wsID, nodeID, isDoc, err := parseDingTalkDocRef(rawURL)
	if err != nil {
		return fetchedDocument{}, err
	}
	operatorID, err := a.ensureDingTalkOperator(ctx, credential)
	if err != nil {
		return fetchedDocument{}, err
	}
	if isDoc && wsID != "" {
		return a.getDingTalkWorkspaceDoc(ctx, credential.AccessToken, operatorID, wsID, nodeID, rawURL)
	}
	return a.getDingTalkNodeDoc(ctx, credential.AccessToken, operatorID, nodeID, rawURL)
}

func (a *DingTalkAdapter) getDingTalkNodeDoc(ctx context.Context, userToken, operatorID, nodeID, fallbackURL string) (fetchedDocument, error) {
	endpoint := a.config.APIBaseURL + "/v1.0/doc/nodes/" + url.PathEscape(nodeID) + "?" + url.Values{"operatorId": {operatorID}}.Encode()
	var resp struct {
		Name     string `json:"name"`
		Title    string `json:"title"`
		URL      string `json:"url"`
		Version  int64  `json:"version"`
		Content  string `json:"content"`
		Markdown string `json:"markdown"`
	}
	if err := doChinaSSOJSON(ctx, a.client, "dingtalk", http.MethodGet, endpoint, userToken, nil, &resp); err != nil {
		return fetchedDocument{}, err
	}
	title := firstNonEmptyString(resp.Title, resp.Name, nodeID)
	body := firstNonEmptyString(resp.Markdown, resp.Content)
	if body == "" {
		return fetchedDocument{}, ErrInvalid
	}
	return fetchedDocument{Ref: ExternalDocumentRef{Provider: a.ID(), ExternalDocumentID: nodeID, CanonicalURL: firstNonEmptyString(resp.URL, fallbackURL), ExternalRevision: fmt.Sprint(resp.Version)}, Title: title, Markdown: body}, nil
}

func (a *DingTalkAdapter) getDingTalkWorkspaceDoc(ctx context.Context, userToken, operatorID, wsID, docID, fallbackURL string) (fetchedDocument, error) {
	endpoint := a.config.APIBaseURL + "/v1.0/doc/workspaces/" + url.PathEscape(wsID) + "/docs/" + url.PathEscape(docID) + "?" + url.Values{"operatorId": {operatorID}}.Encode()
	var resp struct {
		Title    string `json:"title"`
		Name     string `json:"name"`
		URL      string `json:"url"`
		Revision int64  `json:"revision"`
		Content  string `json:"content"`
		Markdown string `json:"markdown"`
	}
	if err := doChinaSSOJSON(ctx, a.client, "dingtalk", http.MethodGet, endpoint, userToken, nil, &resp); err != nil {
		return fetchedDocument{}, err
	}
	body := firstNonEmptyString(resp.Markdown, resp.Content)
	if body == "" {
		return fetchedDocument{}, ErrInvalid
	}
	return fetchedDocument{Ref: ExternalDocumentRef{Provider: a.ID(), ExternalDocumentID: docID, CanonicalURL: firstNonEmptyString(resp.URL, fallbackURL), ExternalRevision: fmt.Sprint(resp.Revision)}, Title: firstNonEmptyString(resp.Title, resp.Name, docID), Markdown: body}, nil
}

func (a *DingTalkAdapter) BrowseTree(ctx context.Context, credential grantedCredential, parentID, cursor string) (DocumentSourcePage, error) {
	operatorID, err := a.ensureDingTalkOperator(ctx, credential)
	if err != nil {
		return DocumentSourcePage{}, err
	}
	if strings.TrimSpace(parentID) == "" {
		return a.browseDingTalkWorkspaces(ctx, credential.AccessToken, operatorID, cursor)
	}
	return a.browseDingTalkNodes(ctx, credential.AccessToken, operatorID, parentID, cursor)
}

func (a *DingTalkAdapter) browseDingTalkWorkspaces(ctx context.Context, userToken, operatorID, cursor string) (DocumentSourcePage, error) {
	q := url.Values{"operatorId": {operatorID}}
	if cursor != "" {
		q.Set("nextToken", cursor)
	}
	var resp struct {
		NextToken  string `json:"nextToken"`
		Workspaces []struct {
			WorkspaceID string `json:"workspaceId"`
			Name        string `json:"name"`
			URL         string `json:"url"`
		} `json:"workspaces"`
	}
	if err := doChinaSSOJSON(ctx, a.client, "dingtalk", http.MethodGet, a.config.APIBaseURL+"/v1.0/doc/workspaces?"+q.Encode(), userToken, nil, &resp); err != nil {
		return DocumentSourcePage{}, err
	}
	nodes := make([]DocumentSourceNode, 0, len(resp.Workspaces))
	for _, ws := range resp.Workspaces {
		if strings.TrimSpace(ws.WorkspaceID) == "" {
			continue
		}
		name := firstNonEmptyString(ws.Name, ws.WorkspaceID)
		nodes = append(nodes, DocumentSourceNode{ID: "ws:" + ws.WorkspaceID, Name: name, Path: safeLarkPathName(name, ws.WorkspaceID), URL: ws.URL, Kind: "space", HasChildren: true, Selectable: false})
	}
	return DocumentSourcePage{Nodes: nodes, NextCursor: strings.TrimSpace(resp.NextToken)}, nil
}

func (a *DingTalkAdapter) browseDingTalkNodes(ctx context.Context, userToken, operatorID, parentID, cursor string) (DocumentSourcePage, error) {
	wsID, nodeID := parseDingTalkParent(parentID)
	if wsID == "" {
		return DocumentSourcePage{}, ErrInvalid
	}
	q := url.Values{"operatorId": {operatorID}}
	if nodeID != "" {
		q.Set("parentNodeId", nodeID)
	}
	if cursor != "" {
		q.Set("nextToken", cursor)
	}
	var resp struct {
		NextToken string `json:"nextToken"`
		Nodes     []struct {
			NodeID   string `json:"nodeId"`
			Name     string `json:"name"`
			Type     string `json:"type"`
			URL      string `json:"url"`
			HasChild bool   `json:"hasChildren"`
		} `json:"nodes"`
	}
	endpoint := a.config.APIBaseURL + "/v1.0/doc/workspaces/" + url.PathEscape(wsID) + "/nodes?" + q.Encode()
	if err := doChinaSSOJSON(ctx, a.client, "dingtalk", http.MethodGet, endpoint, userToken, nil, &resp); err != nil {
		return DocumentSourcePage{}, err
	}
	nodes := make([]DocumentSourceNode, 0, len(resp.Nodes))
	for _, n := range resp.Nodes {
		if strings.TrimSpace(n.NodeID) == "" {
			continue
		}
		name := firstNonEmptyString(n.Name, n.NodeID)
		isFolder := strings.EqualFold(n.Type, "FOLDER") || n.HasChild
		id := "dingtalk-doc:" + n.NodeID
		kind := "document"
		if isFolder {
			id = "folder:" + wsID + ":" + n.NodeID
			kind = "folder"
		}
		nodes = append(nodes, DocumentSourceNode{ID: id, ParentID: parentID, Name: name, Path: safeLarkPathName(name, n.NodeID), URL: n.URL, Kind: kind, HasChildren: isFolder, Selectable: !isFolder})
	}
	return DocumentSourcePage{Nodes: nodes, NextCursor: strings.TrimSpace(resp.NextToken)}, nil
}

func (a *DingTalkAdapter) ResolveTreeLink(ctx context.Context, credential grantedCredential, rawURL string) (DocumentSourceNode, error) {
	doc, err := a.fetchDingTalkDocument(ctx, credential, rawURL)
	if err != nil {
		return DocumentSourceNode{}, err
	}
	id := doc.Ref.ExternalDocumentID
	return DocumentSourceNode{ID: "dingtalk-doc:" + id, Name: doc.Title, Path: safeLarkPathName(doc.Title, id), URL: doc.Ref.CanonicalURL, Kind: "document", Selectable: true}, nil
}

func (a *DingTalkAdapter) ListTree(ctx context.Context, credential grantedCredential, rawRoot string) ([]documentsync.ProviderDocument, string, error) {
	doc, err := a.fetchDingTalkDocument(ctx, credential, rawRoot)
	if err != nil {
		return nil, "", err
	}
	return []documentsync.ProviderDocument{{ExternalID: doc.Ref.ExternalDocumentID, Name: doc.Title, Path: safeLarkPathName(doc.Title, doc.Ref.ExternalDocumentID), CanonicalURL: doc.Ref.CanonicalURL, Revision: doc.Ref.ExternalRevision}}, "", nil
}

func (a *DingTalkAdapter) FetchTreeDocument(ctx context.Context, credential grantedCredential, document documentsync.ProviderDocument) (documentsync.ProviderContent, error) {
	fetched, err := a.fetchDingTalkDocument(ctx, credential, "dingtalk-doc:"+document.ExternalID)
	if err != nil {
		return documentsync.ProviderContent{}, err
	}
	return documentsync.ProviderContent{Body: []byte(fetched.Markdown), MediaType: "text/markdown"}, nil
}

func parseDingTalkParent(parentID string) (string, string) {
	if wsID, ok := strings.CutPrefix(strings.TrimSpace(parentID), "ws:"); ok {
		return strings.TrimSpace(wsID), ""
	}
	if rest, ok := strings.CutPrefix(strings.TrimSpace(parentID), "folder:"); ok {
		wsID, nodeID, found := strings.Cut(rest, ":")
		if found {
			return strings.TrimSpace(wsID), strings.TrimSpace(nodeID)
		}
	}
	return "", ""
}

func parseDingTalkDocRef(raw string) (wsID, nodeID string, isDoc bool, err error) {
	trimmed := strings.TrimSpace(raw)
	if id, ok := strings.CutPrefix(trimmed, "dingtalk-doc:"); ok && strings.TrimSpace(id) != "" {
		return "", strings.TrimSpace(id), false, nil
	}
	parsed, parseErr := url.Parse(trimmed)
	if parseErr != nil || parsed.Scheme != "https" || !isDingTalkDocHost(parsed.Hostname()) {
		return "", "", false, ErrInvalid
	}
	return parseDingTalkDocPath(strings.Split(strings.Trim(parsed.Path, "/"), "/"))
}

func parseDingTalkDocPath(parts []string) (wsID, nodeID string, isDoc bool, err error) {
	if len(parts) < 3 || parts[0] != "i" {
		return "", "", false, ErrInvalid
	}
	if parts[1] == "nodes" && parts[2] != "" {
		return "", parts[2], false, nil
	}
	if len(parts) >= 5 && parts[1] == "spaces" && parts[3] == "docs" && parts[2] != "" && parts[4] != "" {
		return parts[2], parts[4], true, nil
	}
	return "", "", false, ErrInvalid
}

func isDingTalkDocHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "alidocs.dingtalk.com" || h == "docs.dingtalk.com" || strings.HasSuffix(h, ".dingtalk.com")
}

var _ larkTreeBrowser = (*DingTalkAdapter)(nil)
var _ larkTreeProvider = (*DingTalkAdapter)(nil)
