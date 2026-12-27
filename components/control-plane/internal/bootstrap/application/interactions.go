package application

import (
	"context"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"

	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	channelinteraction "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/interaction"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
	tasksource "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction/source/task"
	interactionhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/interaction"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/userstate"
	"github.com/jackc/pgx/v5/pgxpool"
)

type interactionBundle struct {
	handler *interactionhttp.Handler
	runtime interaction.Runtime
	lark    *chatbridge.LarkInteractionBridge
}

func configureInteractions(pool *pgxpool.Pool, tasks *remotetask.Manager, identities *identity.Service, inbox *userstate.Service, upgrade bool) (*interactionBundle, error) {
	operations, err := interaction.NewPostgresStore(pool)
	if err != nil {
		return nil, err
	}
	items, err := interaction.NewPostgresItemStore(pool)
	if err != nil {
		return nil, err
	}
	messages, err := channelinteraction.NewMessageStore(pool)
	if err != nil {
		return nil, err
	}
	for _, migrate := range []func(context.Context) error{operations.Migrate, items.Migrate, operations.MigrateDeliveries, messages.Migrate} {
		if err = migrateForStartup(upgrade, migrate); err != nil {
			return nil, err
		}
	}
	access := taskpolicy.AccessAuthorizer{Principals: identities, Organizations: identities}
	authorize := interactionAuthorization(access)
	source, err := tasksource.New(tasks, items, authorize)
	if err != nil {
		return nil, err
	}
	service, err := interaction.NewService(operations, map[string]interaction.Source{tasksource.Kind: source}, authorize)
	if err != nil {
		return nil, err
	}
	itemService, err := interaction.NewItemService(items, service, map[string]interaction.ItemSource{tasksource.Kind: source}, authorize)
	if err != nil {
		return nil, err
	}
	bridge := &chatbridge.LarkInteractionBridge{Messages: messages, Items: itemService}
	policy := interactionNotificationPolicy{identity: identities, authorize: authorize, items: itemService}
	deliveries, err := interaction.NewDeliveryService(operations, policy, map[string]interaction.DeliverySender{
		"web": channelinteraction.WebInboxSender{Service: inbox, Items: itemService}, "lark": bridge, "feishu": bridge, "slack": bridge, "dingtalk": bridge, "wecom": bridge,
	})
	if err != nil {
		return nil, err
	}
	return &interactionBundle{handler: interactionhttp.New(itemService, service), lark: bridge, runtime: interaction.Runtime{
		Operations: service, Notifications: interaction.ItemEventPlanner{Events: items, Deliveries: deliveries}, Deliveries: deliveries, Scanner: source,
	}}, nil
}

func interactionAuthorization(access taskpolicy.AccessAuthorizer) interaction.ReceiptAuthorizer {
	return func(ctx context.Context, scope interaction.Scope) error {
		_, err := access.Authorize(ctx, scope.ActorUserID, scope.WorkspaceID)
		if errors.Is(err, taskpolicy.ErrForbidden) || errors.Is(err, taskpolicy.ErrOrganizationInactive) {
			return interaction.ErrForbidden
		}
		if err != nil {
			return interaction.ErrUnavailable
		}
		return nil
	}
}

type interactionIdentity interface {
	ResolveActivePrincipal(context.Context, string) (identity.Principal, error)
	GetAccountProfile(context.Context, identity.Principal) (identity.AccountProfile, error)
}
type interactionItemReader interface {
	GetItem(context.Context, interaction.Scope, string) (interaction.Item, error)
}
type interactionNotificationPolicy struct {
	identity  interactionIdentity
	authorize interaction.ReceiptAuthorizer
	items     interactionItemReader
}

func (p interactionNotificationPolicy) eligible(ctx context.Context, event interaction.NotificationEvent) error {
	if event.RecipientUserID == "" {
		return interaction.ErrForbidden
	}
	scope := interaction.Scope{WorkspaceID: event.WorkspaceID, ActorUserID: event.RecipientUserID}
	if err := p.authorize(ctx, scope); err != nil {
		return err
	}
	principal, err := p.identity.ResolveActivePrincipal(ctx, event.RecipientUserID)
	if err != nil {
		return interaction.ErrUnavailable
	}
	profile, err := p.identity.GetAccountProfile(ctx, principal)
	if err != nil {
		return interaction.ErrUnavailable
	}
	if !profile.ApprovalNotifications {
		return interaction.ErrForbidden
	}
	_, err = p.items.GetItem(ctx, scope, event.ItemID)
	if errors.Is(err, interaction.ErrNotFound) {
		return interaction.ErrForbidden
	}
	return err
}
func (p interactionNotificationPolicy) Targets(ctx context.Context, event interaction.NotificationEvent) ([]interaction.DeliveryTarget, error) {
	if err := p.eligible(ctx, event); err != nil {
		// 明确撤权/关闭通知也冻结空目标，后续绑定或偏好变化不补发历史。
		if errors.Is(err, interaction.ErrForbidden) {
			return []interaction.DeliveryTarget{}, nil
		}
		return nil, err
	}
	// Web是所有平台用户的内置目的地。Task尚无显式外部来源绑定时，不猜测IM目的地。
	return []interaction.DeliveryTarget{{Channel: "web", DestinationKind: "user_inbox", UserID: event.RecipientUserID}}, nil
}
func (p interactionNotificationPolicy) AuthorizeDelivery(ctx context.Context, d interaction.NotificationDelivery) error {
	if d.Target.UserID != d.Event.RecipientUserID {
		return interaction.ErrForbidden
	}
	return p.eligible(ctx, d.Event)
}
