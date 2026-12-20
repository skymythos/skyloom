package gitconnector

import (
	"context"
	"net/url"
	"strings"
)

// ResolveRemoteRepository 使用当前用户的连接器凭据核验远端仓库，并返回不含凭据的规范地址。
// SSH 形式只作为仓库身份输入；执行 clone 仍使用连接器受管的 HTTPS 凭据通道。
func (r *Registry) ResolveRemoteRepository(ctx context.Context, connectorID, reference string) (RemoteRepository, error) {
	connector, secret, err := r.resolveCurrentCredential(ctx, connectorID)
	if err != nil {
		return RemoteRepository{}, err
	}
	repository, err := repositoryReferencePath(connector, reference)
	if err != nil {
		return RemoteRepository{}, err
	}
	var payload struct {
		FullName          string `json:"full_name"`
		PathWithNamespace string `json:"path_with_namespace"`
		DefaultBranch     string `json:"default_branch"`
		Private           bool   `json:"private"`
		Visibility        string `json:"visibility"`
	}
	endpoint := strings.TrimRight(connector.APIBaseURL, "/")
	switch connector.Provider {
	case ProviderGitHub:
		parts := strings.Split(repository, "/")
		if len(parts) != 2 {
			return RemoteRepository{}, ErrInvalid
		}
		err = r.getGitHub(ctx, endpoint+"/repos/"+url.PathEscape(parts[0])+"/"+url.PathEscape(parts[1]), secret, &payload)
	case ProviderGitLab:
		err = r.getGitLab(ctx, endpoint+"/projects/"+url.PathEscape(repository), secret, &payload)
		payload.FullName, payload.Private = payload.PathWithNamespace, payload.Visibility != "public"
	default:
		return RemoteRepository{}, ErrInvalid
	}
	if err != nil {
		return RemoteRepository{}, err
	}
	if !validRepositoryPath(payload.FullName) {
		return RemoteRepository{}, ErrRemoteUnavailable
	}
	return RemoteRepository{ConnectorID: connector.ID, Provider: connector.Provider, FullName: payload.FullName, CloneURL: repositoryCloneURL(connector.BaseURL, payload.FullName), WebURL: strings.TrimRight(connector.BaseURL, "/") + "/" + payload.FullName, DefaultBranch: payload.DefaultBranch, Private: payload.Private}, nil
}

func repositoryReferencePath(connector Connector, reference string) (string, error) {
	parsed, err := parseRepositoryReference(reference)
	if err != nil {
		return "", err
	}
	base, err := url.Parse(connector.BaseURL)
	if err != nil || parsed.Scheme != base.Scheme || canonicalAuthority(parsed) != canonicalAuthority(base) {
		return "", ErrInvalid
	}
	return repositoryPathUnderBase(parsed.Path, base.Path)
}

func parseRepositoryReference(reference string) (*url.URL, error) {
	reference = strings.TrimSpace(reference)
	if len(reference) > 4096 || strings.ContainsAny(reference, "\x00\r\n") {
		return nil, ErrInvalid
	}
	reference, err := expandSCPRepositoryReference(reference)
	if err != nil {
		return nil, err
	}
	parsed, err := url.Parse(reference)
	if err != nil || parsed.Host == "" || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return nil, ErrInvalid
	}
	if err = normalizeRepositoryTransport(parsed); err != nil {
		return nil, err
	}
	return parsed, nil
}

func expandSCPRepositoryReference(reference string) (string, error) {
	if !strings.HasPrefix(reference, "git@") || strings.Contains(reference, "://") {
		return reference, nil
	}
	host, path, ok := strings.Cut(strings.TrimPrefix(reference, "git@"), ":")
	if !ok || host == "" || path == "" {
		return "", ErrInvalid
	}
	return "ssh://git@" + host + "/" + path, nil
}

func normalizeRepositoryTransport(parsed *url.URL) error {
	switch parsed.Scheme {
	case "https", "http":
		if parsed.User != nil {
			return ErrInvalid
		}
	case "ssh":
		if parsed.User == nil || parsed.User.Username() != "git" {
			return ErrInvalid
		}
		if _, password := parsed.User.Password(); password {
			return ErrInvalid
		}
		if parsed.Port() != "" && parsed.Port() != "22" {
			return ErrInvalid
		}
		parsed.Scheme = "https"
		parsed.Host = parsed.Hostname()
		parsed.User = nil
	default:
		return ErrInvalid
	}
	return nil
}

func repositoryPathUnderBase(repositoryPath, installationPath string) (string, error) {
	path := strings.TrimSuffix(strings.Trim(repositoryPath, "/"), ".git")
	basePath := strings.Trim(installationPath, "/")
	if basePath != "" {
		if !strings.HasPrefix(path, basePath+"/") {
			return "", ErrInvalid
		}
		path = strings.TrimPrefix(path, basePath+"/")
	}
	if !validRepositoryPath(path) {
		return "", ErrInvalid
	}
	return path, nil
}
