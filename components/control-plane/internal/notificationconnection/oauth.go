package notificationconnection

import (
	"context"
	"errors"

	custom "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// OAuthOption 指向共享的应用定义，个人账号授权仍由“连接与授权”管理。
type OAuthOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s Service) OAuthOptions(ctx context.Context, p iam.Principal, workspace string) ([]OAuthOption, error) {
	if !canManage(p, Connection{Scope: "workspace", WorkspaceID: workspace}) {
		return nil, ErrForbidden
	}
	if s.OAuth == nil {
		return nil, ErrUnavailable
	}
	connectors, err := s.OAuth.List(ctx, p, workspace)
	if err != nil {
		return nil, oauthError(err)
	}
	options := []OAuthOption{}
	for _, c := range connectors {
		if c.Exposed && len(c.NotificationOrigins) > 0 {
			options = append(options, OAuthOption{ID: c.ID, Name: c.Name})
		}
	}
	return options, nil
}

func (s Service) configureOAuth(ctx context.Context, p iam.Principal, c *Connection) error {
	c.OAuthConnectorRevision = 0
	if c.AuthType != "oauth2" {
		return nil
	}
	connector, err := s.oauthConnector(ctx, p, c.WorkspaceID, *c, c.URL)
	if err == nil {
		c.OAuthConnectorRevision = connector.Revision
	}
	return err
}

func (s Service) oauthConnector(ctx context.Context, p iam.Principal, workspace string, c Connection, target string) (custom.Connector, error) {
	if s.OAuth == nil {
		return custom.Connector{}, ErrUnavailable
	}
	connectors, err := s.OAuth.List(ctx, p, workspace)
	if err != nil {
		return custom.Connector{}, oauthError(err)
	}
	for _, connector := range connectors {
		if connector.ID != c.OAuthConnectorID {
			continue
		}
		if connector.WorkspaceID != workspace || !connector.Exposed || !custom.AllowsNotification(connector, target) {
			return custom.Connector{}, ErrForbidden
		}
		if c.OAuthConnectorRevision != 0 && connector.Revision != c.OAuthConnectorRevision {
			return custom.Connector{}, ErrConflict
		}
		return connector, nil
	}
	return custom.Connector{}, ErrForbidden
}

func (s Service) checkOAuthDefinition(ctx context.Context, p iam.Principal, workspace string, c Connection) error {
	if c.AuthType != "oauth2" {
		return nil
	}
	if c.OAuthConnectorRevision == 0 {
		return ErrConflict
	}
	credentials, err := s.Credentials(ctx, p, workspace, c.ID, c.Revision)
	if err != nil {
		return err
	}
	if _, err = s.oauthConnector(ctx, p, workspace, c, credentials.URL); err != nil {
		return err
	}
	return nil
}

// CheckAuthorization 仅在运行准入时检查执行者本人授权，配置和发布不要求管理员个人先授权。
func (s Service) CheckAuthorization(ctx context.Context, p iam.Principal, workspace, id string, revision uint64) error {
	c, err := s.Resolve(ctx, p, workspace, id, revision)
	if err != nil {
		return err
	}
	if err = s.checkOAuthDefinition(ctx, p, workspace, c); err != nil {
		return err
	}
	if c.AuthType != "oauth2" {
		return nil
	}
	_, err = s.OAuth.SelectedAuthorization(ctx, p, workspace, c.OAuthConnectorID)
	return oauthError(err)
}

// DeliveryCredentials 按 Run 执行者解析当前本人授权，复用已有续期与撤权复核；token 不落入快照。
func (s Service) DeliveryCredentials(ctx context.Context, p iam.Principal, workspace string, c Connection, fields map[string]string) (Credentials, error) {
	credentials, err := s.Credentials(ctx, p, workspace, c.ID, c.Revision)
	if err != nil {
		return Credentials{}, err
	}
	var reference custom.SelectedConnection
	if c.AuthType == "oauth2" {
		reference, credentials.Secret, err = s.resolveOAuthToken(ctx, p, workspace, c, credentials.URL)
		if err != nil {
			return Credentials{}, err
		}
	}
	if err = s.checkDeliveryPolicy(ctx, p, workspace, c, fields, reference); err != nil {
		return Credentials{}, err
	}
	return credentials, nil
}

func (s Service) resolveOAuthToken(ctx context.Context, p iam.Principal, workspace string, c Connection, target string) (custom.SelectedConnection, string, error) {
	if _, err := s.oauthConnector(ctx, p, workspace, c, target); err != nil {
		return custom.SelectedConnection{}, "", err
	}
	ctx = iam.WithPrincipal(ctx, p)
	reference, material, err := s.OAuth.ResolveSelected(ctx, p.SubjectID, workspace, c.OAuthConnectorID)
	if err != nil {
		return custom.SelectedConnection{}, "", oauthError(err)
	}
	defer func() {
		for _, secret := range material {
			clear(secret)
		}
	}()
	if reference.Revision != c.OAuthConnectorRevision {
		return custom.SelectedConnection{}, "", ErrConflict
	}
	token := string(material[reference.EnvironmentName])
	if !validBearer(token) {
		return custom.SelectedConnection{}, "", ErrAuthorization
	}
	return reference, token, nil
}

// checkDeliveryPolicy 在解密/续期后复核通知政策，最后比较个人授权，拒绝期间失效的 token。
func (s Service) checkDeliveryPolicy(ctx context.Context, p iam.Principal, workspace string, c Connection, fields map[string]string, reference custom.SelectedConnection) error {
	if _, err := s.ResolveExport(ctx, p, workspace, c.ID, c.Revision, fields); err != nil {
		return err
	}
	if c.AuthType != "oauth2" {
		return nil
	}
	current, err := s.OAuth.SelectedAuthorization(ctx, p, workspace, c.OAuthConnectorID)
	if err != nil {
		return oauthError(err)
	}
	if current != reference {
		return ErrAuthorization
	}
	return nil
}

func oauthError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, custom.ErrAuthorization), errors.Is(err, custom.ErrNotFound):
		return ErrAuthorization
	case errors.Is(err, custom.ErrForbidden):
		return ErrForbidden
	case errors.Is(err, custom.ErrRevisionConflict):
		return ErrConflict
	default:
		return ErrUnavailable
	}
}
