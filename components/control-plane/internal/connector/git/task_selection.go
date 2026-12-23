package gitconnector

import (
	"context"
	"errors"
	"net/url"
)

// ErrConnectionAmbiguous 表示同一站点匹配多个当前用户已授权账号，不能自动替用户选择。
var ErrConnectionAmbiguous = errors.New("multiple authorized Git connections match this repository; select the account by name in the Task repository list")

// selectUserConnector 按仓库站点和当前用户授权选择连接；冻结选择始终保持精确。
func (r *Registry) selectUserConnector(ctx context.Context, userID string, repository *url.URL, requested *Selection, allowHTTP bool) (*Connector, error) {
	connectors, err := r.repository.ListConnectors(ctx)
	if err != nil {
		return nil, err
	}
	candidates := []Connector{}
	for _, connector := range connectors {
		if connectorMatchesRepository(connector, repository, allowHTTP) && (requested == nil || requested.ConnectorID == connector.ID) {
			candidates = append(candidates, connector)
		}
	}
	if len(candidates) == 0 {
		return nil, ErrNotFound
	}
	if requested != nil {
		return &candidates[0], nil
	}
	return r.selectAuthorizedConnector(ctx, userID, candidates)
}

func connectorMatchesRepository(connector Connector, repository *url.URL, allowHTTP bool) bool {
	base, err := url.Parse(connector.BaseURL)
	return err == nil && connector.Enabled && canonicalAuthority(base) == canonicalAuthority(repository) && (!allowHTTP || base.Scheme == repository.Scheme)
}

func (r *Registry) selectAuthorizedConnector(ctx context.Context, userID string, candidates []Connector) (*Connector, error) {
	selected := -1
	for index, connector := range candidates {
		credential, err := r.repository.GetCredential(ctx, userID, connector.ID, 0)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		if err == nil && credential.Configured {
			if selected >= 0 {
				return nil, ErrConnectionAmbiguous
			}
			selected = index
		}
	}
	if selected < 0 {
		selected = 0
	}
	return &candidates[selected], nil
}
