package application

import (
	"context"
	"errors"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	lark "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark"
	slack "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/slack"
)

func (r *workReports) materialConfiguration(ctx context.Context, j groups.Invocation) (lark.SDKConfig, error) {
	c, err := r.materialChannelConfiguration(ctx, j)
	if err != nil {
		return lark.SDKConfig{}, err
	}
	if !imgateway.IsLarkProvider(c.Provider) {
		return lark.SDKConfig{}, groupmaterials.ErrSourceUnavailable
	}
	domain := c.Domain
	if domain == "" {
		domain = c.Issuer
	}
	return lark.SDKConfig{AppID: c.AppID, AppSecret: c.AppSecret, Domain: domain}, nil
}

func (r *workReports) materialChannelConfiguration(ctx context.Context, j groups.Invocation) (larkChannelBootstrap, error) {
	if r.sourceAuthority == nil {
		return larkChannelBootstrap{}, groups.ErrForbidden
	}
	p, err := r.sourceAuthority(ctx, j)
	if err != nil {
		return larkChannelBootstrap{}, err
	}
	g, err := r.groups.GetTopic(ctx, p, j.GroupID, j.TopicID)
	if err != nil {
		return larkChannelBootstrap{}, err
	}
	if g.Membership.WorkspaceID != j.WorkspaceID || !g.Membership.Read {
		return larkChannelBootstrap{}, groups.ErrForbidden
	}
	c, err := r.sourceDownloadConfiguration(ctx, j)
	if err != nil {
		return larkChannelBootstrap{}, err
	}
	if c.Provider != j.Source.Provider || c.AppID != j.Source.AppID || c.TenantID != j.Source.TenantID {
		return larkChannelBootstrap{}, groups.ErrForbidden
	}
	return c, nil
}
func (r *workReports) sourceDownloadConfiguration(ctx context.Context, j groups.Invocation) (larkChannelBootstrap, error) {
	if j.Source.ManagedAgentID != "" {
		return larkChannelBootstrap{}, groups.ErrForbidden
	}
	if r.channels == nil {
		return larkChannelBootstrap{}, groups.ErrForbidden
	}
	config, err := r.channels.ResolveMessageChannel(ctx, j.Source.OrganizationID)
	return larkChannelBootstrap{Provider: config.ID, AppID: config.AppID, AppSecret: config.AppSecret, Issuer: larkAPIDomain(config.Region, config.ID), TenantID: config.ExternalTenantID}, err
}

func (r *workReports) materialSource(ctx context.Context, j groups.Invocation, a gc.Attachment) (string, error) {
	if r.inspectMaterial != nil {
		if _, err := r.sourceAuthority(ctx, j); err != nil {
			return "", err
		}
		return r.inspectMaterial(ctx, j, a)
	}
	if j.Source.Provider == "slack" {
		c, err := r.materialChannelConfiguration(ctx, j)
		if err != nil {
			return "", err
		}
		link, err := slack.MessageResourceSource(ctx, c.BotToken, j.Source.ExternalGroupID, a)
		return link, slackMaterialError(err)
	}
	c, err := r.materialConfiguration(ctx, j)
	if err != nil {
		return "", err
	}
	link, err := lark.MessageResourceSource(ctx, c, j.Source.ExternalGroupID, a)
	if errors.Is(err, lark.ErrResourceAccess) {
		err = groupmaterials.ErrSourceUnavailable
	}
	return link, err
}

func (r *workReports) fetchMaterial(ctx context.Context, j groups.Invocation, a gc.Attachment) ([]byte, error) {
	if r.downloadMaterial != nil {
		if _, err := r.sourceAuthority(ctx, j); err != nil {
			return nil, err
		}
		return r.downloadMaterial(ctx, j, a)
	}
	if j.Source.Provider == "slack" {
		c, err := r.materialChannelConfiguration(ctx, j)
		if err != nil {
			return nil, err
		}
		body, err := slack.DownloadMessageResource(ctx, c.BotToken, j.Source.ExternalGroupID, a)
		return body, slackMaterialError(err)
	}
	c, err := r.materialConfiguration(ctx, j)
	if err != nil {
		return nil, err
	}
	body, err := lark.DownloadMessageResource(ctx, c, a)
	if errors.Is(err, lark.ErrResourceAccess) {
		err = groupmaterials.ErrSourceUnavailable
	}
	if errors.Is(err, lark.ErrResourceLimit) {
		err = groupmaterials.ErrLimit
	}
	return body, err
}

func slackMaterialError(err error) error {
	if errors.Is(err, slack.ErrResourceLimit) {
		return groupmaterials.ErrLimit
	}
	if errors.Is(err, slack.ErrResourceAccess) || errors.Is(err, slack.ErrResourceUnavailable) {
		return groupmaterials.ErrSourceUnavailable
	}
	return err
}
