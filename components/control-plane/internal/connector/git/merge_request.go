package gitconnector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var ErrMergeRequestNotFound = errors.New("merge request not found")
var ErrMergeRequestRateLimited = errors.New("merge request rate limited")

type MergeRequestRateLimitError struct{ RetryAfter time.Duration }

func (e *MergeRequestRateLimitError) Error() string { return ErrMergeRequestRateLimited.Error() }
func (e *MergeRequestRateLimitError) Unwrap() error { return ErrMergeRequestRateLimited }

func retryAfter(value string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 32); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if until, err := http.ParseTime(value); err == nil && until.After(now) {
		return until.Sub(now)
	}
	return 0
}

type MergeRequestState struct {
	Provider   Provider
	Repository string
	Number     int
	URL        string
	Title      string
	State      string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	MergedAt   *time.Time
}

type mergeRequestPayload struct {
	Number         int        `json:"number"`
	IID            int        `json:"iid"`
	HTMLURL        string     `json:"html_url"`
	WebURL         string     `json:"web_url"`
	Title          string     `json:"title"`
	State          string     `json:"state"`
	Draft          bool       `json:"draft"`
	WorkInProgress bool       `json:"work_in_progress"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	MergedAt       *time.Time `json:"merged_at"`
	Base           struct {
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"base"`
}

// ReadMergeRequest 使用当前已解析凭据读取固定仓库与编号的 Provider 事实；不跟随发布 URL 或重定向。
// 例如合法的 GitHub repo/1 返回 open/draft/merged；身份不匹配或凭据不可用返回错误，不推断已关闭。
func (r *Registry) ReadMergeRequest(ctx context.Context, credential ResolvedCredential, repositoryURL string, number int) (MergeRequestState, error) {
	repository, endpoint, err := mergeRequestEndpoint(credential, repositoryURL, number)
	if err != nil {
		return MergeRequestState{}, err
	}
	payload, err := r.fetchMergeRequest(ctx, credential, endpoint)
	if err != nil {
		return MergeRequestState{}, err
	}
	return normalizeMergeRequest(credential, repository, number, payload)
}

func mergeRequestEndpoint(credential ResolvedCredential, repositoryURL string, number int) (string, string, error) {
	if credential.Anonymous || strings.TrimSpace(credential.Secret) == "" || number <= 0 {
		return "", "", ErrInvalid
	}
	repository, err := repositoryReferencePath(Connector{BaseURL: credential.BaseURL}, repositoryURL)
	if err != nil {
		return "", "", err
	}
	parsed, err := url.Parse(repositoryURL)
	if err != nil || credential.RepositoryAuthority == "" || canonicalAuthority(parsed) != credential.RepositoryAuthority {
		return "", "", ErrInvalid
	}
	api, err := url.Parse(credential.APIBaseURL)
	if err != nil || !validMergeRequestAPI(api) {
		return "", "", ErrInvalid
	}
	endpoint, err := mergeRequestProviderEndpoint(credential, repository, number)
	return repository, endpoint, err
}

func mergeRequestProviderEndpoint(credential ResolvedCredential, repository string, number int) (string, error) {
	endpoint := strings.TrimRight(credential.APIBaseURL, "/")
	switch credential.Provider {
	case ProviderGitHub:
		parts := strings.Split(repository, "/")
		if len(parts) != 2 {
			return "", ErrInvalid
		}
		endpoint += "/repos/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1]) + "/pulls/" + strconv.Itoa(number)
	case ProviderGitLab:
		endpoint += "/projects/" + url.PathEscape(repository) + "/merge_requests/" + strconv.Itoa(number)
	default:
		return "", ErrInvalid
	}
	return endpoint, nil
}

func validMergeRequestAPI(api *url.URL) bool {
	return api.Scheme == "https" && api.Host != "" && api.User == nil && api.RawQuery == "" && api.Fragment == ""
}

func (r *Registry) fetchMergeRequest(ctx context.Context, credential ResolvedCredential, endpoint string) (mergeRequestPayload, error) {
	safe, ok := noRedirectHTTPClient(r.httpClient)
	if !ok {
		return mergeRequestPayload{}, ErrRemoteUnavailable
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return mergeRequestPayload{}, ErrInvalid
	}
	if credential.Provider == ProviderGitHub {
		request.Header.Set("Authorization", "Bearer "+credential.Secret)
		request.Header.Set("Accept", "application/vnd.github+json")
	} else {
		request.Header.Set("Authorization", "Bearer "+credential.Secret)
	}
	response, err := safe.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return mergeRequestPayload{}, ctx.Err()
		}
		return mergeRequestPayload{}, fmt.Errorf("%w: request failed", ErrRemoteUnavailable)
	}
	defer func() { _ = response.Body.Close() }()
	if err = mergeRequestResponseError(response); err != nil {
		return mergeRequestPayload{}, err
	}
	var payload mergeRequestPayload
	if json.NewDecoder(io.LimitReader(response.Body, remoteResponseLimit)).Decode(&payload) != nil {
		return mergeRequestPayload{}, ErrRemoteUnavailable
	}
	return payload, nil
}

func mergeRequestResponseError(response *http.Response) error {
	switch response.StatusCode {
	case 200:
		return nil
	case 401, 403:
		return ErrRemoteUnauthorized
	case 404:
		return ErrMergeRequestNotFound
	case 429:
		return &MergeRequestRateLimitError{RetryAfter: retryAfter(response.Header.Get("Retry-After"), time.Now())}
	default:
		return ErrRemoteUnavailable
	}
}

func normalizeMergeRequest(credential ResolvedCredential, repository string, number int, p mergeRequestPayload) (MergeRequestState, error) {
	rawURL, id := p.HTMLURL, p.Number
	expectedPath := strings.TrimRight(mustURLPath(credential.BaseURL), "/") + "/" + repository + "/pull/" + strconv.Itoa(number)
	if credential.Provider == ProviderGitLab {
		rawURL, id = p.WebURL, p.IID
		expectedPath = strings.TrimRight(mustURLPath(credential.BaseURL), "/") + "/" + repository + "/-/merge_requests/" + strconv.Itoa(number)
	}
	if !validMergeRequestURL(credential, repository, expectedPath, rawURL, id, number, p) || !validMergeRequestDates(p) {
		return MergeRequestState{}, ErrRemoteUnavailable
	}
	state, ok := mergeRequestStatus(p)
	if !ok {
		return MergeRequestState{}, ErrRemoteUnavailable
	}
	return MergeRequestState{Provider: credential.Provider, Repository: repository, Number: number, URL: rawURL, Title: p.Title, State: state, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, MergedAt: p.MergedAt}, nil
}

func validMergeRequestURL(credential ResolvedCredential, repository, expectedPath, rawURL string, id, number int, p mergeRequestPayload) bool {
	parsed, err := url.Parse(rawURL)
	base, baseErr := url.Parse(credential.BaseURL)
	if err != nil || baseErr != nil {
		return false
	}
	if !validMergeRequestURLAuthority(parsed, base) {
		return false
	}
	if parsed.Path != expectedPath && (credential.Provider != ProviderGitHub || !strings.EqualFold(parsed.Path, expectedPath)) {
		return false
	}
	if id != number || strings.TrimSpace(p.Title) == "" {
		return false
	}
	return credential.Provider != ProviderGitHub || strings.EqualFold(p.Base.Repo.FullName, repository)
}

func validMergeRequestURLAuthority(parsed, base *url.URL) bool {
	return parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == "" && parsed.Scheme == base.Scheme && canonicalAuthority(parsed) == canonicalAuthority(base)
}

func validMergeRequestDates(p mergeRequestPayload) bool {
	if p.CreatedAt.IsZero() || p.UpdatedAt.IsZero() || p.UpdatedAt.Before(p.CreatedAt) {
		return false
	}
	if p.State == "merged" && (p.MergedAt == nil || p.MergedAt.IsZero()) {
		return false
	}
	return p.MergedAt == nil || (!p.MergedAt.IsZero() && !p.MergedAt.Before(p.CreatedAt) && !p.MergedAt.After(p.UpdatedAt))
}

func mergeRequestStatus(p mergeRequestPayload) (string, bool) {
	state := p.State
	if p.MergedAt != nil || state == "merged" {
		state = "merged"
	} else if state == "opened" {
		state = "open"
	}
	if state == "open" && (p.Draft || p.WorkInProgress) {
		state = "draft"
	}
	switch state {
	case "open", "draft", "closed", "merged":
		return state, true
	default:
		return "", false
	}
}

func mustURLPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Path
}
