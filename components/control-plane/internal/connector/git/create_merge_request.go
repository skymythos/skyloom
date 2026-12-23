package gitconnector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// MergeRequestPublication 固定已登记仓库、分支和已推送提交，不接受任意 Provider endpoint。
type MergeRequestPublication struct {
	RepositoryURL string
	Branch        string
	BaseBranch    string
	Head          string
	Title         string
	Body          string
}

type publicationPayload struct {
	mergeRequestPayload
	Head struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref  string `json:"ref"`
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"base"`
	SourceBranch    string `json:"source_branch"`
	TargetBranch    string `json:"target_branch"`
	SourceProjectID int64  `json:"source_project_id"`
	TargetProjectID int64  `json:"target_project_id"`
	SHA             string `json:"sha"`
}

type publicationRepository struct {
	Path      string
	Endpoint  string
	ProjectID int64
}

// CreateMergeRequest 为已推送的精确提交创建或复用未合并 PR/MR；凭据仅发送到配置的 API。
// 网络、身份或提交校验失败返回错误，不执行 Git push、合并或 Task 生命周期操作。
func (r *Registry) CreateMergeRequest(ctx context.Context, credential ResolvedCredential, publication MergeRequestPublication) (MergeRequestState, error) {
	if !validPublication(publication) {
		return MergeRequestState{}, ErrInvalid
	}
	safe, repository, err := r.preparePublication(ctx, credential, publication)
	if err != nil {
		return MergeRequestState{}, err
	}
	if existing, found, err := findPublication(ctx, safe, credential, repository, publication); err != nil || found {
		return existing, err
	}
	payload, err := postPublication(ctx, safe, credential, repository.Endpoint, publication)
	if errors.Is(err, ErrRevisionConflict) {
		if existing, found, lookupErr := findPublication(ctx, safe, credential, repository, publication); lookupErr != nil || found {
			return existing, lookupErr
		}
	}
	if err != nil {
		return MergeRequestState{}, err
	}
	return publicationState(credential, repository, publication, payload)
}

func validPublication(publication MergeRequestPublication) bool {
	return validBranchName(publication.Branch) && validBranchName(publication.BaseBranch) && publication.Branch != publication.BaseBranch &&
		gitRevisionPattern.MatchString(publication.Head) && strings.TrimSpace(publication.Title) != "" && len(publication.Title) <= 500 && len(publication.Body) <= 64<<10
}

func (r *Registry) preparePublication(ctx context.Context, credential ResolvedCredential, publication MergeRequestPublication) (HTTPClient, publicationRepository, error) {
	path, endpoint, err := mergeRequestEndpoint(credential, publication.RepositoryURL, 1)
	if err != nil {
		return nil, publicationRepository{}, err
	}
	safe, ok := noRedirectHTTPClient(r.httpClient)
	if !ok {
		return nil, publicationRepository{}, ErrRemoteUnavailable
	}
	repository := publicationRepository{Path: path, Endpoint: strings.TrimSuffix(endpoint, "/1")}
	if err = repository.resolveProject(ctx, safe, credential); err != nil {
		return nil, publicationRepository{}, err
	}
	if err = repository.verifyHead(ctx, safe, credential, publication); err != nil {
		return nil, publicationRepository{}, err
	}
	return safe, repository, nil
}

// resolveProject 将安装目录内的规范项目路径解析为 GitLab 的不可歧义项目 ID。
func (repository *publicationRepository) resolveProject(ctx context.Context, client HTTPClient, credential ResolvedCredential) error {
	if credential.Provider != ProviderGitLab {
		return nil
	}
	endpoint := strings.TrimSuffix(repository.Endpoint, "/merge_requests")
	response, err := publicationRequest(ctx, client, credential, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if err := mergeRequestResponseError(response); err != nil {
		return err
	}
	var project struct {
		ID   int64  `json:"id"`
		Path string `json:"path_with_namespace"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, remoteResponseLimit)).Decode(&project) != nil || project.ID <= 0 || project.Path != repository.Path {
		return ErrRemoteUnavailable
	}
	repository.ProjectID = project.ID
	return nil
}

// verifyHead 从已解析的同一项目 API 路径核对 SHA，不重新解析带安装前缀的 clone URL。
func (repository publicationRepository) verifyHead(ctx context.Context, client HTTPClient, credential ResolvedCredential, publication MergeRequestPublication) error {
	endpoint := strings.TrimSuffix(repository.Endpoint, "/pulls") + "/branches/"
	if credential.Provider == ProviderGitLab {
		endpoint = strings.TrimSuffix(repository.Endpoint, "/merge_requests") + "/repository/branches/"
	}
	response, err := publicationRequest(ctx, client, credential, http.MethodGet, endpoint+url.PathEscape(publication.Branch), nil)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return ErrRemoteUnavailable
	}
	var branch struct {
		Commit struct {
			SHA string `json:"sha"`
			ID  string `json:"id"`
		} `json:"commit"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, remoteResponseLimit)).Decode(&branch) != nil {
		return ErrRemoteUnavailable
	}
	revision := branch.Commit.SHA
	if credential.Provider == ProviderGitLab {
		revision = branch.Commit.ID
	}
	if !gitRevisionPattern.MatchString(revision) {
		return ErrRemoteUnavailable
	}
	if revision != publication.Head {
		return ErrRevisionConflict
	}
	return nil
}

func findPublication(ctx context.Context, client HTTPClient, credential ResolvedCredential, repository publicationRepository, publication MergeRequestPublication) (MergeRequestState, bool, error) {
	query := url.Values{}
	if credential.Provider == ProviderGitHub {
		query.Set("state", "open")
		query.Set("head", strings.Split(repository.Path, "/")[0]+":"+publication.Branch)
		query.Set("base", publication.BaseBranch)
	} else {
		query.Set("state", "opened")
		query.Set("source_branch", publication.Branch)
		query.Set("target_branch", publication.BaseBranch)
	}
	query.Set("per_page", "100")
	response, err := publicationRequest(ctx, client, credential, http.MethodGet, repository.Endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return MergeRequestState{}, false, err
	}
	defer func() { _ = response.Body.Close() }()
	if err := mergeRequestResponseError(response); err != nil {
		return MergeRequestState{}, false, err
	}
	var payloads []publicationPayload
	if json.NewDecoder(io.LimitReader(response.Body, remoteResponseLimit)).Decode(&payloads) != nil {
		return MergeRequestState{}, false, ErrRemoteUnavailable
	}
	payloads, err = repository.publications(credential.Provider, payloads)
	if err != nil {
		return MergeRequestState{}, false, err
	}
	if len(payloads) == 0 {
		return MergeRequestState{}, false, nil
	}
	state, err := publicationState(credential, repository, publication, payloads[0])
	return state, err == nil, err
}

func (repository publicationRepository) matchesProjects(provider Provider, payload publicationPayload) bool {
	if provider != ProviderGitLab {
		return true
	}
	return repository.ProjectID > 0 && payload.SourceProjectID == repository.ProjectID && payload.TargetProjectID == repository.ProjectID
}

func (repository publicationRepository) publications(provider Provider, payloads []publicationPayload) ([]publicationPayload, error) {
	matches := make([]publicationPayload, 0, len(payloads))
	for _, payload := range payloads {
		if provider == ProviderGitLab && (payload.SourceProjectID <= 0 || payload.TargetProjectID <= 0) {
			return nil, ErrRemoteUnavailable
		}
		if repository.matchesProjects(provider, payload) {
			matches = append(matches, payload)
		}
	}
	if len(matches) > 1 {
		return nil, ErrRemoteUnavailable
	}
	return matches, nil
}

func postPublication(ctx context.Context, client HTTPClient, credential ResolvedCredential, endpoint string, publication MergeRequestPublication) (publicationPayload, error) {
	body := map[string]any{"title": publication.Title}
	if credential.Provider == ProviderGitHub {
		body["head"], body["base"], body["body"], body["draft"] = publication.Branch, publication.BaseBranch, publication.Body, false
	} else {
		body["source_branch"], body["target_branch"], body["description"] = publication.Branch, publication.BaseBranch, publication.Body
	}
	encoded, _ := json.Marshal(body)
	response, err := publicationRequest(ctx, client, credential, http.MethodPost, endpoint, encoded)
	if err != nil {
		return publicationPayload{}, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusConflict || response.StatusCode == http.StatusUnprocessableEntity {
		return publicationPayload{}, ErrRevisionConflict
	}
	if response.StatusCode != http.StatusCreated {
		if response.StatusCode == http.StatusOK {
			return publicationPayload{}, ErrRemoteUnavailable
		}
		return publicationPayload{}, mergeRequestResponseError(response)
	}
	var payload publicationPayload
	if json.NewDecoder(io.LimitReader(response.Body, remoteResponseLimit)).Decode(&payload) != nil {
		return publicationPayload{}, ErrRemoteUnavailable
	}
	return payload, nil
}

func publicationRequest(ctx context.Context, client HTTPClient, credential ResolvedCredential, method, endpoint string, body []byte) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, ErrInvalid
	}
	request.Header.Set("Content-Type", "application/json")
	if credential.Provider == ProviderGitHub {
		request.Header.Set("Authorization", "Bearer "+credential.Secret)
		request.Header.Set("Accept", "application/vnd.github+json")
	} else {
		request.Header.Set("Authorization", "Bearer "+credential.Secret)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, ErrRemoteUnavailable
	}
	return response, nil
}

func publicationState(credential ResolvedCredential, repository publicationRepository, publication MergeRequestPublication, payload publicationPayload) (MergeRequestState, error) {
	if !repository.matchesProjects(credential.Provider, payload) {
		return MergeRequestState{}, ErrRevisionConflict
	}
	branch, base, revision, number := payload.Head.Ref, payload.Base.Ref, payload.Head.SHA, payload.Number
	payload.mergeRequestPayload.Base.Repo.FullName = payload.Base.Repo.FullName
	if credential.Provider == ProviderGitLab {
		branch, base, revision, number = payload.SourceBranch, payload.TargetBranch, payload.SHA, payload.IID
	}
	if number <= 0 {
		return MergeRequestState{}, ErrRemoteUnavailable
	}
	if branch != publication.Branch || base != publication.BaseBranch || revision != publication.Head {
		return MergeRequestState{}, ErrRevisionConflict
	}
	state, err := normalizeMergeRequest(credential, repository.Path, number, payload.mergeRequestPayload)
	if err != nil {
		return MergeRequestState{}, err
	}
	if state.State != "open" && state.State != "draft" {
		return MergeRequestState{}, ErrRevisionConflict
	}
	return state, nil
}
