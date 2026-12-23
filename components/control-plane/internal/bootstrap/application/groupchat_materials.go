package application

import (
	"context"
	"errors"

	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	larkplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark"
	slackplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/slack"
)

type materialFetcherKey struct{}

func (b *groupChatIM) materialFetcher(c larkChannelBootstrap, j groups.Invocation) groupmaterials.Fetch {
	return func(ctx context.Context, a gc.Attachment) ([]byte, error) {
		if err := recheckGroupExecutionAuthority(ctx, j.WorkspaceID); err != nil {
			return nil, err
		}
		config, e := b.downloadConfiguration(ctx, c, j)
		if e != nil {
			return nil, e
		}
		domain := config.Domain
		if domain == "" {
			domain = config.Issuer
		}
		var body []byte
		var err error
		if config.Provider == "slack" {
			body, err = slackplugin.DownloadMessageResource(ctx, config.BotToken, j.Source.ExternalGroupID, a)
		} else if imgateway.IsLarkProvider(config.Provider) {
			body, err = larkplugin.DownloadMessageResource(ctx, larkplugin.SDKConfig{AppID: config.AppID, AppSecret: config.AppSecret, Domain: domain}, a)
		} else {
			return nil, groupmaterials.ErrSourceUnavailable
		}
		err = slackMaterialError(err)
		if errors.Is(err, larkplugin.ErrResourceLimit) {
			err = groupmaterials.ErrLimit
		}
		if errors.Is(err, larkplugin.ErrResourceAccess) {
			err = groupmaterials.ErrSourceUnavailable
		}
		return body, err
	}
}

// 独立材料快照绑定本人执行；原群 ACK 继续证明讨论及不可变资源引用。
func (x groupChatExecution) materialInput(ctx context.Context, p iam.Principal, id, workspace, conversation string, snap gc.Snapshot) (gc.MaterialInput, error) {
	if x.materials == nil {
		for _, m := range snap.Messages {
			if len(m.Attachments) > 0 {
				return gc.MaterialInput{}, groups.ErrWaitingContext
			}
		}
		return gc.MaterialInput{}, nil
	}
	fetch, _ := ctx.Value(materialFetcherKey{}).(groupmaterials.Fetch)
	q := groupmaterials.Scope{ExecutionID: id, OwnerID: p.SubjectID, WorkspaceID: workspace, ConversationID: conversation}
	var v gc.MaterialInput
	var err error
	if x.reports != nil && x.reports() != nil && ctx.Value(materialFetcherKey{}) != nil {
		var input string
		err = x.reports().store.Pool.QueryRow(ctx, `SELECT material_input_id FROM fusion_work_intakes WHERE execution_id=$1 AND phase IN ('ready','submitted')`, id).Scan(&input)
		if err == nil {
			v, err = x.materials.Input(ctx, input)
		}
	} else {
		v, err = x.materials.Prepare(ctx, q, snap, fetch)
	}
	if err != nil {
		return v, err
	}
	return v, x.importMaterialFiles(ctx, p, q, v)
}

func (x groupChatExecution) importMaterialFiles(ctx context.Context, p iam.Principal, q groupmaterials.Scope, v gc.MaterialInput) error {
	if len(v.Materials) == 0 {
		return nil
	}
	editor, ok := x.chat.(materialFileEditor)
	if !ok {
		return groups.ErrWaitingContext
	}
	importer := newMaterialFileImport(editor, p, q, v.ID)
	for _, m := range v.Materials {
		if m.State == "failed" {
			continue
		}
		if err := recheckGroupExecutionAuthority(ctx, q.WorkspaceID); err != nil {
			return err
		}
		body, err := x.materials.RawFile(ctx, q, v.ID, m.Attachment)
		if err != nil {
			return err
		}
		if len(body) == 0 {
			continue
		}
		err = importer.upload(ctx, m.RuntimePath, body)
		if err != nil {
			return err
		}
	}
	return nil
}

func (b *groupChatIM) downloadConfiguration(ctx context.Context, c larkChannelBootstrap, j groups.Invocation) (larkChannelBootstrap, error) {
	if b.materialConfig != nil {
		var err error
		c, err = b.materialConfig(ctx, j)
		if err != nil {
			return c, err
		}
	}
	if c.Provider != j.Source.Provider || c.AppID != j.Source.AppID || c.TenantID != j.Source.TenantID {
		return c, groups.ErrForbidden
	}
	return c, nil
}

func (b *groupChatIM) materialLimitNotice(ctx context.Context, j groups.Invocation, authority groupInvocationAuthority) error {
	p, err := authority(ctx, j)
	if err != nil {
		return err
	}
	_, err = b.groups.SendAgent(ctx, p, groups.SendAgentRequest{EmployeeID: j.EmployeeID, SendRequest: groups.SendRequest{GroupChatID: j.GroupID, TopicID: j.TopicID, ReplyTo: j.MessageID, Text: "本次讨论范围中的附件超过 20 份，尚未开始分析。请在新话题中提供所需材料后重新 @ 发起，或缩小讨论范围。", IdempotencyKey: "material-limit:" + j.ID, DeliveryChannel: &groups.Channel{Provider: j.Source.Provider, InstallationID: j.Source.InstallationID, ExternalGroupID: j.Source.ExternalGroupID}}})
	return err
}
