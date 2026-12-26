package sandboxprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

func closePublicationBody(body io.Closer) {
	if err := body.Close(); err != nil {
		slog.Debug("close git publication response body", "error", err)
	}
}

func publicationBody(request PublishRequest) string {
	if strings.TrimSpace(request.Body) != "" {
		return request.Body
	}
	return "Automated delivery created by SkyMythos.\n\nTask: `" + request.TaskID + "`"
}

func publicationHTTPClient(request PublishRequest) (*http.Client, error) {
	client := safehttp.NewWithHeaderTimeout(30*time.Second, 30*time.Second, false)
	if tr, ok := client.Transport.(*http.Transport); ok {
		tr.Proxy = nil
		if proxyURL := publicationProxyURL(request); proxyURL != "" {
			parsedProxy, err := url.Parse(proxyURL)
			if err != nil {
				return nil, errors.New("invalid Git publication proxy")
			}
			tr.Proxy = http.ProxyURL(parsedProxy)
		}
	}
	return client, nil
}

func findExistingGitLabMergeRequest(ctx context.Context, client *http.Client, endpoint string, request PublishRequest, branch string) (int, string, error) {
	query := url.Values{"state": {"opened"}, "source_branch": {branch}, "target_branch": {request.BaseBranch}}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return 0, "", err
	}
	httpRequest.Header.Set("PRIVATE-TOKEN", request.Token)
	response, err := client.Do(httpRequest)
	if err != nil {
		return 0, "", fmt.Errorf("resolve existing GitLab merge request: %w", err)
	}
	defer closePublicationBody(response.Body)
	if response.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("resolve existing GitLab merge request returned %s", response.Status)
	}
	var results []struct {
		IID    int    `json:"iid"`
		WebURL string `json:"web_url"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&results); err != nil || len(results) != 1 || results[0].IID <= 0 || results[0].WebURL == "" {
		return 0, "", errors.New("existing GitLab merge request could not be resolved uniquely")
	}
	return results[0].IID, results[0].WebURL, nil
}

func findExistingGitHubPullRequest(ctx context.Context, client *http.Client, endpoint string, request PublishRequest, owner, branch string) (int, string, error) {
	query := url.Values{"state": {"open"}, "head": {owner + ":" + branch}, "base": {request.BaseBranch}}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return 0, "", err
	}
	httpRequest.Header.Set("Authorization", "Bearer "+request.Token)
	httpRequest.Header.Set("Accept", "application/vnd.github+json")
	httpRequest.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	response, err := client.Do(httpRequest)
	if err != nil {
		return 0, "", fmt.Errorf("resolve existing GitHub merge request: %w", err)
	}
	defer closePublicationBody(response.Body)
	if response.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("resolve existing GitHub merge request returned %s", response.Status)
	}
	var results []struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&results); err != nil || len(results) != 1 || results[0].Number <= 0 || results[0].HTMLURL == "" {
		return 0, "", errors.New("existing GitHub merge request could not be resolved uniquely")
	}
	return results[0].Number, results[0].HTMLURL, nil
}
