package gitconnector

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const remoteResponseLimit = 4 << 20
const repositoryFileLimit = 64 << 10
const repositoryFilesLimit = 256 << 10
const repositoryFileResponseLimit = 128 << 10

type HTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}

type RemoteRepository struct {
	ConnectorID   string   `json:"connectorId"`
	Provider      Provider `json:"provider"`
	FullName      string   `json:"fullName"`
	CloneURL      string   `json:"cloneUrl"`
	WebURL        string   `json:"webUrl"`
	DefaultBranch string   `json:"defaultBranch"`
	Private       bool     `json:"private"`
}

type RemoteBranch struct {
	Name      string `json:"name"`
	Protected bool   `json:"protected"`
}

type RemoteIssue struct {
	ConnectorID string   `json:"connectorId"`
	Provider    Provider `json:"provider"`
	Repository  string   `json:"repository"`
	Key         string   `json:"key"`
	Title       string   `json:"title"`
	WebURL      string   `json:"webUrl"`
	State       string   `json:"state"`
}

// ResolveRevision freezes a user-selected branch to the immutable commit that
// the Git provider reports at task creation time. The credential remains
// in-process and is only sent to the already selected provider API.
func ResolveRevision(ctx context.Context, credential ResolvedCredential, repositoryURL, branch string, client HTTPClient) (string, error) {
	parsed, err := url.Parse(repositoryURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || !validBranchName(branch) {
		return "", ErrInvalid
	}
	repository := strings.Trim(strings.TrimSuffix(parsed.EscapedPath(), ".git"), "/")
	decodedRepository, err := url.PathUnescape(repository)
	if err != nil || !validRepositoryPath(decodedRepository) {
		return "", ErrInvalid
	}
	if credential.RepositoryAuthority != "" && credential.RepositoryAuthority != canonicalAuthority(parsed) {
		return "", ErrRevisionConflict
	}
	if gitRevisionPattern.MatchString(branch) {
		return branch, nil
	}
	if client == nil {
		client = defaultHTTPClient()
	}
	apiBase := strings.TrimRight(credential.APIBaseURL, "/")
	var endpoint string
	var target struct {
		Commit struct {
			SHA string `json:"sha"`
			ID  string `json:"id"`
		} `json:"commit"`
	}
	switch credential.Provider {
	case ProviderGitHub:
		parts := strings.Split(decodedRepository, "/")
		if len(parts) != 2 {
			return "", ErrInvalid
		}
		endpoint = apiBase + "/repos/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1]) + "/branches/" + url.PathEscape(branch)
	case ProviderGitLab:
		endpoint = apiBase + "/projects/" + url.PathEscape(decodedRepository) + "/repository/branches/" + url.PathEscape(branch)
	default:
		return "", ErrInvalid
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", ErrRemoteUnavailable
	}
	if credential.Provider == ProviderGitHub && !credential.Anonymous {
		request.Header.Set("Authorization", "Bearer "+credential.Secret)
		request.Header.Set("Accept", "application/vnd.github+json")
		request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	} else if credential.Provider == ProviderGitLab && !credential.Anonymous {
		request.Header.Set("Authorization", "Bearer "+credential.Secret)
	}
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrRemoteUnavailable, err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return "", ErrRemoteUnauthorized
	}
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, remoteResponseLimit))
		return "", fmt.Errorf("%w: remote returned %s", ErrRemoteUnavailable, response.Status)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, remoteResponseLimit)).Decode(&target); err != nil {
		return "", fmt.Errorf("%w: invalid response", ErrRemoteUnavailable)
	}
	revision := target.Commit.SHA
	if credential.Provider == ProviderGitLab {
		revision = target.Commit.ID
	}
	if !gitRevisionPattern.MatchString(revision) {
		return "", fmt.Errorf("%w: provider returned an invalid commit revision", ErrRemoteUnavailable)
	}
	return revision, nil
}

// ReadFilesAtRevision reads a small, caller-controlled allowlist from the
// already frozen commit. Missing files are omitted; authorization, transport,
// redirect, malformed content, and size failures are fail-closed.
func ReadFilesAtRevision(ctx context.Context, credential ResolvedCredential, repositoryURL, revision string, paths []string, client HTTPClient) (map[string][]byte, error) {
	parsed, err := url.Parse(repositoryURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || !gitRevisionPattern.MatchString(revision) || len(paths) == 0 {
		return nil, ErrInvalid
	}
	repository := strings.Trim(strings.TrimSuffix(parsed.EscapedPath(), ".git"), "/")
	decodedRepository, err := url.PathUnescape(repository)
	if err != nil || !validRepositoryPath(decodedRepository) || credential.RepositoryAuthority != "" && credential.RepositoryAuthority != canonicalAuthority(parsed) {
		return nil, ErrInvalid
	}
	if client == nil {
		client = defaultHTTPClient()
	}
	result, seen, total := make(map[string][]byte), map[string]struct{}{}, 0
	for _, filePath := range paths {
		if !validRepositoryFilePath(filePath) {
			return nil, ErrInvalid
		}
		if _, exists := seen[filePath]; exists {
			return nil, ErrInvalid
		}
		seen[filePath] = struct{}{}
		var endpoint string
		switch credential.Provider {
		case ProviderGitHub:
			parts := strings.Split(decodedRepository, "/")
			if len(parts) != 2 {
				return nil, ErrInvalid
			}
			if credential.Anonymous {
				rawBaseURL := strings.TrimRight(credential.RawBaseURL, "/")
				if rawBaseURL == "" {
					rawBaseURL = "https://raw.githubusercontent.com"
				}
				endpoint = rawBaseURL + "/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1]) + "/" + url.PathEscape(revision) + "/" + escapePath(filePath)
			} else {
				endpoint = strings.TrimRight(credential.APIBaseURL, "/") + "/repos/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1]) + "/contents/" + escapePath(filePath) + "?ref=" + url.QueryEscape(revision)
			}
		case ProviderGitLab:
			endpoint = strings.TrimRight(credential.APIBaseURL, "/") + "/projects/" + url.PathEscape(decodedRepository) + "/repository/files/" + url.PathEscape(filePath) + "/raw?ref=" + url.QueryEscape(revision)
		default:
			return nil, ErrInvalid
		}
		request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if requestErr != nil {
			return nil, ErrRemoteUnavailable
		}
		if credential.Provider == ProviderGitHub && !credential.Anonymous {
			request.Header.Set("Authorization", "Bearer "+credential.Secret)
			request.Header.Set("Accept", "application/vnd.github+json")
			request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		} else if credential.Provider == ProviderGitLab && !credential.Anonymous {
			request.Header.Set("Authorization", "Bearer "+credential.Secret)
		}
		response, requestErr := client.Do(request)
		if requestErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrRemoteUnavailable, requestErr)
		}
		if response.Request != nil && response.Request.URL.Host != request.URL.Host {
			response.Body.Close()
			return nil, fmt.Errorf("%w: cross-authority redirect", ErrRemoteUnavailable)
		}
		if response.StatusCode == http.StatusNotFound {
			response.Body.Close()
			continue
		}
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			response.Body.Close()
			return nil, ErrRemoteUnauthorized
		}
		if response.StatusCode != http.StatusOK {
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, repositoryFileLimit+1))
			response.Body.Close()
			return nil, fmt.Errorf("%w: remote returned %s", ErrRemoteUnavailable, response.Status)
		}
		limited, readErr := io.ReadAll(io.LimitReader(response.Body, repositoryFileResponseLimit+1))
		response.Body.Close()
		if readErr != nil || len(limited) > repositoryFileResponseLimit {
			return nil, fmt.Errorf("%w: repository file exceeds limit", ErrRemoteUnavailable)
		}
		content := limited
		if credential.Provider == ProviderGitHub && !credential.Anonymous {
			var payload struct {
				Content  string `json:"content"`
				Encoding string `json:"encoding"`
				Type     string `json:"type"`
			}
			if json.Unmarshal(limited, &payload) != nil || payload.Encoding != "base64" || payload.Type != "file" {
				return nil, fmt.Errorf("%w: invalid GitHub file response", ErrRemoteUnavailable)
			}
			content, readErr = base64.StdEncoding.DecodeString(strings.ReplaceAll(payload.Content, "\n", ""))
			if readErr != nil {
				return nil, fmt.Errorf("%w: invalid GitHub file content", ErrRemoteUnavailable)
			}
		}
		if len(content) > repositoryFileLimit || total+len(content) > repositoryFilesLimit {
			return nil, fmt.Errorf("%w: repository files exceed limit", ErrRemoteUnavailable)
		}
		total += len(content)
		result[filePath] = append([]byte(nil), content...)
	}
	return result, nil
}

func escapePath(value string) string {
	parts := strings.Split(value, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}
func validRepositoryFilePath(value string) bool {
	if value == "" || strings.HasPrefix(value, "/") || strings.ContainsAny(value, "\\\x00\r\n") {
		return false
	}
	for _, part := range strings.Split(value, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func defaultHTTPClient() HTTPClient { return safehttp.New(15 * time.Second) }

func (r *Registry) ListRemoteRepositories(ctx context.Context, connectorID string) ([]RemoteRepository, error) {
	connector, secret, err := r.resolveCurrentCredential(ctx, connectorID)
	if err != nil {
		return nil, err
	}
	switch connector.Provider {
	case ProviderGitHub:
		return r.listGitHubRepositories(ctx, connector, secret)
	case ProviderGitLab:
		return r.listGitLabRepositories(ctx, connector, secret)
	default:
		return nil, ErrInvalid
	}
}

func (r *Registry) ListRemoteBranches(ctx context.Context, connectorID, repository string) ([]RemoteBranch, error) {
	if !validRepositoryPath(repository) {
		return nil, ErrInvalid
	}
	connector, secret, err := r.resolveCurrentCredential(ctx, connectorID)
	if err != nil {
		return nil, err
	}
	switch connector.Provider {
	case ProviderGitHub:
		return r.listGitHubBranches(ctx, connector, secret, repository)
	case ProviderGitLab:
		return r.listGitLabBranches(ctx, connector, secret, repository)
	default:
		return nil, ErrInvalid
	}
}

func (r *Registry) GetRemoteIssue(ctx context.Context, connectorID, issueURL string) (RemoteIssue, error) {
	connector, secret, err := r.resolveCurrentCredential(ctx, connectorID)
	if err != nil {
		return RemoteIssue{}, err
	}
	repository, key, err := parseIssueReference(connector, issueURL)
	if err != nil {
		return RemoteIssue{}, err
	}
	var payload struct {
		Title   string `json:"title"`
		HTMLURL string `json:"html_url"`
		WebURL  string `json:"web_url"`
		State   string `json:"state"`
	}
	apiBase := strings.TrimRight(connector.APIBaseURL, "/")
	switch connector.Provider {
	case ProviderGitHub:
		parts := strings.Split(repository, "/")
		if len(parts) != 2 {
			return RemoteIssue{}, ErrInvalid
		}
		err = r.getGitHub(ctx, apiBase+"/repos/"+url.PathEscape(parts[0])+"/"+url.PathEscape(parts[1])+"/issues/"+url.PathEscape(key), secret, &payload)
	case ProviderGitLab:
		err = r.getGitLab(ctx, apiBase+"/projects/"+url.PathEscape(repository)+"/issues/"+url.PathEscape(key), secret, &payload)
	default:
		return RemoteIssue{}, ErrInvalid
	}
	if err != nil {
		return RemoteIssue{}, err
	}
	payload.Title = strings.TrimSpace(payload.Title)
	if payload.Title == "" || len(payload.Title) > 512 {
		return RemoteIssue{}, fmt.Errorf("%w: provider returned an invalid Issue title", ErrRemoteUnavailable)
	}
	webURL := payload.HTMLURL
	if connector.Provider == ProviderGitLab {
		webURL = payload.WebURL
	}
	if !validRemoteURL(webURL) {
		webURL = issueURL
	}
	return RemoteIssue{ConnectorID: connector.ID, Provider: connector.Provider, Repository: repository, Key: key, Title: payload.Title, WebURL: webURL, State: strings.TrimSpace(payload.State)}, nil
}

func parseIssueReference(connector Connector, rawURL string) (string, string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return "", "", ErrInvalid
	}
	base, err := url.Parse(connector.BaseURL)
	if err != nil || base.Scheme != "https" || base.Host == "" || canonicalAuthority(parsed) != canonicalAuthority(base) {
		return "", "", ErrInvalid
	}
	path := strings.Trim(parsed.Path, "/")
	basePath := strings.Trim(base.Path, "/")
	if basePath != "" {
		if path == basePath || !strings.HasPrefix(path, basePath+"/") {
			return "", "", ErrInvalid
		}
		path = strings.TrimPrefix(path, basePath+"/")
	}
	parts := strings.Split(path, "/")
	var repository, key string
	switch connector.Provider {
	case ProviderGitHub:
		if len(parts) != 4 || parts[2] != "issues" {
			return "", "", ErrInvalid
		}
		repository, key = strings.Join(parts[:2], "/"), parts[3]
	case ProviderGitLab:
		if len(parts) < 5 || parts[len(parts)-3] != "-" || parts[len(parts)-2] != "issues" {
			return "", "", ErrInvalid
		}
		repository, key = strings.Join(parts[:len(parts)-3], "/"), parts[len(parts)-1]
	default:
		return "", "", ErrInvalid
	}
	issueNumber, err := strconv.ParseUint(key, 10, 64)
	if err != nil || issueNumber == 0 || !validRepositoryPath(repository) {
		return "", "", ErrInvalid
	}
	return repository, strconv.FormatUint(issueNumber, 10), nil
}

func (r *Registry) resolveCurrentCredential(ctx context.Context, connectorID string) (Connector, string, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return Connector{}, "", err
	}
	if !idPattern.MatchString(connectorID) {
		return Connector{}, "", ErrInvalid
	}
	connector, err := r.repository.GetConnector(ctx, connectorID)
	if err != nil || !connector.Enabled {
		return Connector{}, "", ErrNotFound
	}
	credential, err := r.repository.GetCredential(ctx, userID, connectorID, 0)
	if err != nil || !credential.Configured {
		return Connector{}, "", ErrSecretUnavailable
	}
	secret, err := r.personalCredentialSecret(ctx, connector, credential)
	return connector, secret, err
}

func (r *Registry) listGitHubRepositories(ctx context.Context, connector Connector, secret string) ([]RemoteRepository, error) {
	endpoint := strings.TrimSuffix(connector.APIBaseURL, "/") + "/user/repos?affiliation=owner%2Ccollaborator%2Corganization_member&sort=updated&direction=desc&per_page=100"
	var payload []struct {
		FullName      string `json:"full_name"`
		HTMLURL       string `json:"html_url"`
		DefaultBranch string `json:"default_branch"`
		Private       bool   `json:"private"`
	}
	if err := readRemoteCatalog(ctx, r, ProviderGitHub, endpoint, secret, &payload); err != nil {
		return nil, err
	}
	values := make([]RemoteRepository, 0, len(payload))
	for _, item := range payload {
		if !validRepositoryPath(item.FullName) || !validBranchName(item.DefaultBranch) || !validRemoteURL(item.HTMLURL) {
			continue
		}
		values = append(values, RemoteRepository{ConnectorID: connector.ID, Provider: connector.Provider, FullName: item.FullName, CloneURL: repositoryCloneURL(connector.BaseURL, item.FullName), WebURL: item.HTMLURL, DefaultBranch: item.DefaultBranch, Private: item.Private})
	}
	return values, nil
}

func (r *Registry) listGitLabRepositories(ctx context.Context, connector Connector, secret string) ([]RemoteRepository, error) {
	endpoint := strings.TrimSuffix(connector.APIBaseURL, "/") + "/projects?membership=true&simple=true&order_by=last_activity_at&sort=desc&per_page=100"
	var payload []struct {
		PathWithNamespace string `json:"path_with_namespace"`
		WebURL            string `json:"web_url"`
		DefaultBranch     string `json:"default_branch"`
		Visibility        string `json:"visibility"`
	}
	if err := readRemoteCatalog(ctx, r, ProviderGitLab, endpoint, secret, &payload); err != nil {
		return nil, err
	}
	values := make([]RemoteRepository, 0, len(payload))
	for _, item := range payload {
		if !validRepositoryPath(item.PathWithNamespace) || !validBranchName(item.DefaultBranch) || !validRemoteURL(item.WebURL) {
			continue
		}
		values = append(values, RemoteRepository{ConnectorID: connector.ID, Provider: connector.Provider, FullName: item.PathWithNamespace, CloneURL: repositoryCloneURL(connector.BaseURL, item.PathWithNamespace), WebURL: item.WebURL, DefaultBranch: item.DefaultBranch, Private: item.Visibility != "public"})
	}
	return values, nil
}

func (r *Registry) listGitHubBranches(ctx context.Context, connector Connector, secret, repository string) ([]RemoteBranch, error) {
	parts := strings.Split(repository, "/")
	if len(parts) != 2 {
		return nil, ErrInvalid
	}
	endpoint := strings.TrimSuffix(connector.APIBaseURL, "/") + "/repos/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1]) + "/branches?per_page=100"
	var payload []struct {
		Name      string `json:"name"`
		Protected bool   `json:"protected"`
	}
	if err := readRemoteCatalog(ctx, r, ProviderGitHub, endpoint, secret, &payload); err != nil {
		return nil, err
	}
	values := make([]RemoteBranch, 0, len(payload))
	for _, item := range payload {
		if validBranchName(item.Name) {
			values = append(values, RemoteBranch{Name: item.Name, Protected: item.Protected})
		}
	}
	return values, nil
}

func (r *Registry) listGitLabBranches(ctx context.Context, connector Connector, secret, repository string) ([]RemoteBranch, error) {
	endpoint := strings.TrimSuffix(connector.APIBaseURL, "/") + "/projects/" + url.PathEscape(repository) + "/repository/branches?per_page=100"
	var payload []struct {
		Name      string `json:"name"`
		Protected bool   `json:"protected"`
	}
	if err := readRemoteCatalog(ctx, r, ProviderGitLab, endpoint, secret, &payload); err != nil {
		return nil, err
	}
	values := make([]RemoteBranch, 0, len(payload))
	for _, item := range payload {
		if validBranchName(item.Name) {
			values = append(values, RemoteBranch{Name: item.Name, Protected: item.Protected})
		}
	}
	return values, nil
}

func (r *Registry) getGitHub(ctx context.Context, endpoint, secret string, target any) error {
	_, err := r.getRemotePage(ctx, ProviderGitHub, endpoint, secret, target)
	return err
}

func (r *Registry) getGitLab(ctx context.Context, endpoint, secret string, target any) error {
	_, err := r.getRemotePage(ctx, ProviderGitLab, endpoint, secret, target)
	return err
}

func (r *Registry) getRemotePage(ctx context.Context, provider Provider, endpoint, secret string, target any) (http.Header, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, ErrRemoteUnavailable
	}
	switch provider {
	case ProviderGitHub:
		request.Header.Set("Authorization", "Bearer "+secret)
		request.Header.Set("Accept", "application/vnd.github+json")
		request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	case ProviderGitLab:
		request.Header.Set("Authorization", "Bearer "+secret)
	default:
		return nil, ErrInvalid
	}
	return r.doRemoteWithHeaders(request, target)
}

func (r *Registry) doRemoteWithHeaders(request *http.Request, target any) (http.Header, error) {
	response, err := r.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRemoteUnavailable, err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return nil, ErrRemoteUnauthorized
	}
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, remoteResponseLimit))
		return nil, fmt.Errorf("%w: remote returned %s", ErrRemoteUnavailable, response.Status)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, remoteResponseLimit)).Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, ErrRemoteUnavailable
		}
		return nil, fmt.Errorf("%w: invalid response", ErrRemoteUnavailable)
	}
	return response.Header, nil
}

func validRepositoryPath(value string) bool {
	if value == "" || len(value) > 512 || strings.TrimSpace(value) != value || strings.HasPrefix(value, "/") || strings.HasSuffix(value, "/") {
		return false
	}
	parts := strings.Split(value, "/")
	if len(parts) < 2 {
		return false
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "\\?#\x00") {
			return false
		}
	}
	return true
}

func validBranchName(value string) bool {
	return value != "" && len(value) <= 255 && strings.TrimSpace(value) == value && !strings.ContainsAny(value, "\x00\n\r")
}

func repositoryCloneURL(baseURL, repository string) string {
	return strings.TrimSuffix(baseURL, "/") + "/" + repository + ".git"
}

func validRemoteURL(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil
}
