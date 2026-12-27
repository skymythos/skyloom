package enterpriseconnector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/coreos/go-oidc/v3/oidc"
)

const maxSlackDocumentBytes = 10 << 20

type SlackConfig struct {
	ClientID     string
	ClientSecret string
	WorkspaceID  string
	RedirectURL  string
	Issuer       string
	APIBaseURL   string
	HTTPClient   *http.Client
}

type SlackAdapter struct {
	config SlackConfig
	client *http.Client
}

func NewSlackAdapter(config SlackConfig) (*SlackAdapter, error) {
	config.ClientID = strings.TrimSpace(config.ClientID)
	config.ClientSecret = strings.TrimSpace(config.ClientSecret)
	config.WorkspaceID = strings.TrimSpace(config.WorkspaceID)
	config.Issuer = strings.TrimRight(strings.TrimSpace(config.Issuer), "/")
	config.APIBaseURL = strings.TrimRight(strings.TrimSpace(config.APIBaseURL), "/")
	if config.Issuer == "" {
		config.Issuer = "https://slack.com"
	}
	if config.APIBaseURL == "" {
		config.APIBaseURL = "https://slack.com/api"
	}
	if config.ClientID == "" || config.ClientSecret == "" || config.WorkspaceID == "" || config.RedirectURL == "" {
		return nil, ErrInvalid
	}
	client := config.HTTPClient
	if client == nil {
		client = safehttp.New(15 * time.Second)
	}
	return &SlackAdapter{config: config, client: client}, nil
}

func (a *SlackAdapter) ID() string { return "slack" }

func (a *SlackAdapter) RedirectURI(Purpose) string { return a.config.RedirectURL }

func (a *SlackAdapter) AuthorizationURL(_ context.Context, request AuthorizationRequest) (string, error) {
	base := a.config.Issuer + "/oauth/v2/authorize"
	query := url.Values{"client_id": {a.config.ClientID}, "redirect_uri": {request.RedirectURI}, "state": {request.State}, "team": {a.config.WorkspaceID}}
	if isIdentityAuthPurpose(request.Purpose) {
		base = a.config.Issuer + "/openid/connect/authorize"
		query.Set("response_type", "code")
		query.Set("scope", "openid profile email")
		query.Set("nonce", request.Nonce)
	} else {
		query.Set("user_scope", "files:read")
	}
	if request.CodeChallenge != "" {
		query.Set("code_challenge", request.CodeChallenge)
		query.Set("code_challenge_method", "S256")
	}
	return base + "?" + query.Encode(), nil
}

func (a *SlackAdapter) ExchangeLogin(ctx context.Context, code, verifier, nonce string) (ExternalIdentity, error) {
	values := url.Values{"client_id": {a.config.ClientID}, "client_secret": {a.config.ClientSecret}, "code": {strings.TrimSpace(code)}, "redirect_uri": {a.config.RedirectURL}, "grant_type": {"authorization_code"}, "code_verifier": {verifier}}
	var token struct {
		OK          bool   `json:"ok"`
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
		Error       string `json:"error"`
	}
	if err := a.formJSON(ctx, a.config.APIBaseURL+"/openid.connect.token", values, &token); err != nil || !token.OK || token.AccessToken == "" || token.IDToken == "" {
		if err != nil {
			return ExternalIdentity{}, err
		}
		return ExternalIdentity{}, fmt.Errorf("%w: slack openid token: %s", ErrAuthorization, token.Error)
	}
	oidcContext := oidc.ClientContext(ctx, a.client)
	provider, err := oidc.NewProvider(oidcContext, a.config.Issuer)
	if err != nil {
		return ExternalIdentity{}, err
	}
	idToken, err := provider.Verifier(&oidc.Config{ClientID: a.config.ClientID}).Verify(oidcContext, token.IDToken)
	if err != nil {
		return ExternalIdentity{}, ErrAuthorization
	}
	var claims struct {
		Nonce  string   `json:"nonce"`
		Groups []string `json:"groups"`
	}
	if err = idToken.Claims(&claims); err != nil || nonce == "" || claims.Nonce != nonce {
		return ExternalIdentity{}, ErrAuthorization
	}
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, a.config.APIBaseURL+"/openid.connect.userInfo", nil)
	request.Header.Set("Authorization", "Bearer "+token.AccessToken)
	var user struct {
		OK      bool     `json:"ok"`
		Subject string   `json:"sub"`
		Email   string   `json:"email"`
		Name    string   `json:"name"`
		TeamID  string   `json:"https://slack.com/team_id"`
		UserID  string   `json:"https://slack.com/user_id"`
		Groups  []string `json:"groups"`
	}
	if err = a.requestJSON(request, &user); err != nil || !user.OK || user.TeamID != a.config.WorkspaceID {
		if err != nil {
			return ExternalIdentity{}, err
		}
		return ExternalIdentity{}, ErrAuthorization
	}
	subject := user.UserID
	if subject == "" {
		subject = user.Subject
	}
	if subject == "" {
		return ExternalIdentity{}, ErrAuthorization
	}
	return ExternalIdentity{Provider: a.ID(), ExternalTenantID: user.TeamID, Issuer: a.config.Issuer, Subject: subject, Email: user.Email, DisplayName: user.Name, Groups: mergeUniqueStrings(claims.Groups, user.Groups)}, nil
}

func (a *SlackAdapter) ExchangeContentGrant(ctx context.Context, code, verifier string) (grantedCredential, error) {
	values := url.Values{"client_id": {a.config.ClientID}, "client_secret": {a.config.ClientSecret}, "code": {strings.TrimSpace(code)}, "redirect_uri": {a.config.RedirectURL}, "code_verifier": {verifier}}
	return a.exchangeContent(ctx, a.config.APIBaseURL+"/oauth.v2.access", values)
}

func (a *SlackAdapter) RefreshContentGrant(ctx context.Context, refreshToken string) (grantedCredential, error) {
	values := url.Values{"client_id": {a.config.ClientID}, "client_secret": {a.config.ClientSecret}, "grant_type": {"refresh_token"}, "refresh_token": {strings.TrimSpace(refreshToken)}}
	return a.exchangeContent(ctx, a.config.APIBaseURL+"/oauth.v2.access", values)
}

func (a *SlackAdapter) exchangeContent(ctx context.Context, endpoint string, values url.Values) (grantedCredential, error) {
	var response struct {
		OK           bool   `json:"ok"`
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Scope        string `json:"scope"`
		Error        string `json:"error"`
		Team         struct {
			ID string `json:"id"`
		} `json:"team"`
		AuthedUser struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			ExpiresIn    int64  `json:"expires_in"`
			Scope        string `json:"scope"`
		} `json:"authed_user"`
	}
	if err := a.formJSON(ctx, endpoint, values, &response); err != nil || !response.OK || response.Team.ID != a.config.WorkspaceID {
		if err != nil {
			return grantedCredential{}, err
		}
		return grantedCredential{}, fmt.Errorf("%w: slack oauth: %s", ErrAuthorization, response.Error)
	}
	accessToken, refreshToken, expiresIn, scope := response.AuthedUser.AccessToken, response.AuthedUser.RefreshToken, response.AuthedUser.ExpiresIn, response.AuthedUser.Scope
	if accessToken == "" {
		accessToken, refreshToken, expiresIn, scope = response.AccessToken, response.RefreshToken, response.ExpiresIn, response.Scope
	}
	if accessToken == "" {
		return grantedCredential{}, ErrAuthorization
	}
	var expiresAt *time.Time
	if expiresIn > 0 {
		value := time.Now().UTC().Add(time.Duration(expiresIn) * time.Second)
		expiresAt = &value
	}
	return grantedCredential{AccessToken: accessToken, RefreshToken: refreshToken, ExpiresAt: expiresAt, Scopes: strings.Fields(strings.ReplaceAll(scope, ",", " ")), TenantID: response.Team.ID}, nil
}

func (a *SlackAdapter) FetchDocument(ctx context.Context, credential grantedCredential, rawURL string) (fetchedDocument, error) {
	fileID, err := slackFileID(rawURL)
	if err != nil {
		return fetchedDocument{}, err
	}
	return a.fetchSlackFileByID(ctx, credential, fileID, rawURL)
}

func (a *SlackAdapter) fetchSlackFileByID(ctx context.Context, credential grantedCredential, fileID, fallbackURL string) (fetchedDocument, error) {
	info, err := a.fetchSlackFileInfo(ctx, credential.AccessToken, fileID)
	if err != nil {
		return fetchedDocument{}, err
	}
	body, err := a.downloadSlackFile(ctx, credential.AccessToken, info.URLPrivateDownload)
	if err != nil {
		return fetchedDocument{}, err
	}
	title := firstNonEmptyString(info.Title, info.Name)
	canonical := firstNonEmptyString(info.Permalink, fallbackURL)
	return fetchedDocument{Ref: ExternalDocumentRef{Provider: a.ID(), ExternalDocumentID: fileID, CanonicalURL: canonical, ExternalRevision: fmt.Sprint(info.Timestamp)}, Title: title, Markdown: string(body)}, nil
}

type slackFileInfoData struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Title              string `json:"title"`
	Mimetype           string `json:"mimetype"`
	Filetype           string `json:"filetype"`
	URLPrivateDownload string `json:"url_private_download"`
	Permalink          string `json:"permalink"`
	Timestamp          int64  `json:"timestamp"`
}

func (a *SlackAdapter) fetchSlackFileInfo(ctx context.Context, accessToken, fileID string) (slackFileInfoData, error) {
	endpoint := a.config.APIBaseURL + "/files.info?" + url.Values{"file": {fileID}}.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return slackFileInfoData{}, err
	}
	request.Header.Set("Authorization", "Bearer "+accessToken)
	var info struct {
		OK    bool              `json:"ok"`
		Error string            `json:"error"`
		File  slackFileInfoData `json:"file"`
	}
	if err = a.requestJSON(request, &info); err != nil {
		return slackFileInfoData{}, err
	}
	if !info.OK || info.File.ID != fileID || info.File.URLPrivateDownload == "" {
		return slackFileInfoData{}, fmt.Errorf("%w: slack file: %s", ErrAuthorization, info.Error)
	}
	return info.File, nil
}

func (a *SlackAdapter) downloadSlackFile(ctx context.Context, accessToken, downloadURL string) ([]byte, error) {
	download, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return nil, err
	}
	download.Header.Set("Authorization", "Bearer "+accessToken)
	response, err := a.client.Do(download)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, ErrAuthorization
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxSlackDocumentBytes+1))
	if err != nil || len(body) == 0 || len(body) > maxSlackDocumentBytes || bytes.IndexByte(body, 0) >= 0 {
		return nil, ErrInvalid
	}
	return body, nil
}

func (a *SlackAdapter) BrowseTree(ctx context.Context, credential grantedCredential, parentID, cursor string) (DocumentSourcePage, error) {
	if strings.TrimSpace(parentID) != "" {
		return DocumentSourcePage{}, ErrInvalid
	}
	pageNum := 1
	if strings.TrimSpace(cursor) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(cursor))
		if err != nil || n < 1 {
			return DocumentSourcePage{}, ErrInvalid
		}
		pageNum = n
	}
	query := url.Values{"count": {"50"}, "page": {strconv.Itoa(pageNum)}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, a.config.APIBaseURL+"/files.list?"+query.Encode(), nil)
	if err != nil {
		return DocumentSourcePage{}, err
	}
	request.Header.Set("Authorization", "Bearer "+credential.AccessToken)
	var resp struct {
		OK     bool                `json:"ok"`
		Error  string              `json:"error"`
		Files  []slackFileInfoData `json:"files"`
		Paging struct {
			Page  int `json:"page"`
			Pages int `json:"pages"`
		} `json:"paging"`
	}
	if err = a.requestJSON(request, &resp); err != nil {
		return DocumentSourcePage{}, err
	}
	if !resp.OK {
		return DocumentSourcePage{}, fmt.Errorf("%w: slack files.list: %s", ErrAuthorization, resp.Error)
	}
	return buildSlackSourcePage(resp.Files, resp.Paging.Page, resp.Paging.Pages), nil
}

func buildSlackSourcePage(files []slackFileInfoData, page, pages int) DocumentSourcePage {
	nodes := make([]DocumentSourceNode, 0, len(files))
	for _, f := range files {
		if strings.TrimSpace(f.ID) == "" {
			continue
		}
		title := firstNonEmptyString(f.Title, f.Name, f.ID)
		selectable := isSlackSyncableFile(f.Mimetype, f.Filetype)
		node := DocumentSourceNode{ID: "file:" + f.ID, Name: title, Path: safeLarkPathName(title, f.ID), URL: f.Permalink, Kind: "document", Selectable: selectable}
		if !selectable {
			node.UnsupportedReason = "暂不支持二进制文件类型；请选择文本、Markdown 或 Canvas 文档。"
		}
		nodes = append(nodes, node)
	}
	next := ""
	if pages > page && page > 0 {
		next = strconv.Itoa(page + 1)
	}
	return DocumentSourcePage{Nodes: nodes, NextCursor: next}
}

func isSlackSyncableFile(mimetype, filetype string) bool {
	mime := strings.ToLower(strings.TrimSpace(mimetype))
	ext := strings.ToLower(strings.TrimSpace(filetype))
	if strings.HasPrefix(mime, "text/") || mime == "application/json" || mime == "application/vnd.slack-docs" {
		return true
	}
	switch ext {
	case "text", "markdown", "md", "csv", "json", "yaml", "yml", "quip", "canvas":
		return true
	default:
		return false
	}
}

func (a *SlackAdapter) ResolveTreeLink(ctx context.Context, credential grantedCredential, rawURL string) (DocumentSourceNode, error) {
	fileID, err := slackFileID(rawURL)
	if err != nil {
		return DocumentSourceNode{}, err
	}
	info, err := a.fetchSlackFileInfo(ctx, credential.AccessToken, fileID)
	if err != nil {
		return DocumentSourceNode{}, err
	}
	title := firstNonEmptyString(info.Title, info.Name, fileID)
	selectable := isSlackSyncableFile(info.Mimetype, info.Filetype)
	node := DocumentSourceNode{ID: "file:" + fileID, Name: title, Path: safeLarkPathName(title, fileID), URL: firstNonEmptyString(info.Permalink, rawURL), Kind: "document", Selectable: selectable}
	if !selectable {
		node.UnsupportedReason = "暂不支持二进制文件类型；请选择文本、Markdown 或 Canvas 文档。"
	}
	return node, nil
}

func (a *SlackAdapter) ListTree(ctx context.Context, credential grantedCredential, rawRoot string) ([]documentsync.ProviderDocument, string, error) {
	fileID, err := slackTreeFileID(rawRoot)
	if err != nil {
		return nil, "", err
	}
	info, err := a.fetchSlackFileInfo(ctx, credential.AccessToken, fileID)
	if err != nil {
		return nil, "", err
	}
	title := firstNonEmptyString(info.Title, info.Name, fileID)
	doc := documentsync.ProviderDocument{ExternalID: fileID, Name: title, Path: safeLarkPathName(title, fileID), CanonicalURL: info.Permalink, Revision: fmt.Sprint(info.Timestamp)}
	return []documentsync.ProviderDocument{doc}, "", nil
}

func (a *SlackAdapter) FetchTreeDocument(ctx context.Context, credential grantedCredential, document documentsync.ProviderDocument) (documentsync.ProviderContent, error) {
	fileID := strings.TrimPrefix(strings.TrimSpace(document.ExternalID), "file:")
	if fileID == "" {
		return documentsync.ProviderContent{}, ErrInvalid
	}
	fetched, err := a.fetchSlackFileByID(ctx, credential, fileID, document.CanonicalURL)
	if err != nil {
		return documentsync.ProviderContent{}, err
	}
	return documentsync.ProviderContent{Body: []byte(fetched.Markdown), MediaType: "text/markdown"}, nil
}

func slackTreeFileID(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if id, ok := strings.CutPrefix(trimmed, "file:"); ok {
		if len(id) >= 9 && strings.HasPrefix(id, "F") {
			return id, nil
		}
		return "", ErrInvalid
	}
	return slackFileID(trimmed)
}

var _ larkTreeBrowser = (*SlackAdapter)(nil)
var _ larkTreeProvider = (*SlackAdapter)(nil)

func slackFileID(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	host := strings.ToLower(parsed.Hostname())
	if err != nil || parsed.Scheme != "https" || host != "slack.com" && !strings.HasSuffix(host, ".slack.com") {
		return "", ErrInvalid
	}
	if value := strings.TrimSpace(parsed.Query().Get("file")); strings.HasPrefix(value, "F") {
		return value, nil
	}
	for _, segment := range strings.Split(path.Clean(parsed.Path), "/") {
		if len(segment) >= 9 && strings.HasPrefix(segment, "F") {
			return segment, nil
		}
	}
	return "", ErrInvalid
}

func (a *SlackAdapter) formJSON(ctx context.Context, endpoint string, values url.Values, target any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return a.requestJSON(request, target)
}

func (a *SlackAdapter) requestJSON(request *http.Request, target any) error {
	response, err := a.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("%w: slack HTTP %d", ErrAuthorization, response.StatusCode)
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 2<<20))
	if err = decoder.Decode(target); err != nil {
		return err
	}
	return nil
}
