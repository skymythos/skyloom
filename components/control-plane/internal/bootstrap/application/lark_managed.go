package application

import (
	"context"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise/larkcli"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	implugins "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark/cliproxy"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// larkChannelSource adapts the enterprise connector's message-enabled
// provider configuration to the larkchannel controller's desired state. The
// deployment has one Organization, so the default organization is resolved.
type larkChannelSource struct {
	service        enterpriseconnector.Service
	organizationID string
}

func (source larkChannelSource) ResolveChannel(ctx context.Context) (imgateway.ChannelConfig, error) {
	config, err := source.service.ResolveMessageChannel(ctx, source.organizationID)
	if err != nil {
		return imgateway.ChannelConfig{}, err
	}
	if !config.MessageEnabled {
		return imgateway.ChannelConfig{}, nil
	}
	return imgateway.ChannelConfig{OrganizationID: config.OrganizationID, Provider: config.ID, TenantID: config.ExternalTenantID, AppID: config.AppID, AppSecret: config.AppSecret, Domain: larkAPIDomain(config.Region, config.ID), Revision: config.Revision, Enabled: true}, nil
}

func larkAPIDomain(region enterpriseconnector.ProviderRegion, provider string) string {
	if override := enterpriseconnector.OpenBaseURLOverride(); override != "" {
		return override
	}
	if region == enterpriseconnector.ProviderRegionLark || region == "" && provider == "lark" {
		return "https://open.larksuite.com"
	}
	return "https://open.feishu.cn"
}

// larkConfigSignal turns the enterprise connector's save notifications into
// controller kicks so a Console save restarts the long connection without
// waiting for the poll interval. The channel is created before the service
// exists, which is why it is a separate value.
type larkConfigSignal struct{ kicks chan struct{} }

func newLarkConfigSignal() *larkConfigSignal { return &larkConfigSignal{kicks: make(chan struct{}, 1)} }

func (signal *larkConfigSignal) ProviderConfigSaved(enterpriseconnector.ProviderConfig) {
	select {
	case signal.kicks <- struct{}{}:
	default:
	}
}

// managedLarkSession is one started long connection with its delivery worker
// and reply relay. Close cancels the session context and waits for all three.
type managedLarkSession struct {
	ctx     context.Context
	cancel  context.CancelFunc
	sdk     imgateway.Adapter
	wg      sync.WaitGroup
	onClose func()
}

func (session *managedLarkSession) Close() {
	if session.onClose != nil {
		session.onClose()
	}
	session.cancel()
	shutdownCtx, done := context.WithTimeout(context.WithoutCancel(defaultContext(session.ctx)), 5*time.Second)
	defer done()
	_ = session.sdk.Stop(shutdownCtx)
	session.wg.Wait()
}

// managedLarkFactory builds the SessionFactory used by the controller. Every
// session gets its own Application bound to the provider and tenant of the
// saved configuration, so a re-verified tenant never reuses an old binding.
// progress is the P2 seam: progress cards and Cowork Run notifications. A nil
// value keeps the session on P0/P1 behaviour (ack, reply, failure only).
// runLinkBase is the Console origin used in a Run notification link.
// allowlist 是每次接收与投递的权限门禁；缺失或读取失败时停止业务处理。
func managedLarkFactory(repository conversation.Repository, candidates conversation.ReplyCandidateSource, progress conversation.ProgressStore, identities *iam.Service, agent *workspaceagent.Application, allowlist conversation.ChatAllowlist, workerID, runLinkBase string, questions larkQuestionRuntime, platformChannels ...*larkPlatformChannel) imgateway.SessionFactory {
	return func(ctx context.Context, config imgateway.ChannelConfig, report func(string, error)) (imgateway.ManagedSession, error) {
		bootstrap := larkChannelBootstrap{Provider: config.Provider, TenantID: config.TenantID, AppID: config.AppID, AppSecret: config.AppSecret, Domain: config.Domain, OrganizationID: config.OrganizationID, ConnectionID: config.OrganizationID + ":" + config.Provider, Issuer: config.Domain}
		var resolveBotName func(context.Context) string
		if len(platformChannels) > 0 && platformChannels[0] != nil && platformChannels[0].botNames != nil {
			names := platformChannels[0].botNames
			resolveBotName = func(c context.Context) string { return names.Resolve(c, bootstrap) }
		}
		application, err := conversation.NewApplication(repository, larkIdentityResolver{identity: identities, config: bootstrap}, larkAgentSubmitter{identity: identities, agent: agent, resolveBotName: resolveBotName})
		if err != nil {
			return nil, err
		}
		deliveryActors, ok := repository.(conversation.DeliveryActorResolver)
		if !ok {
			return nil, conversation.ErrInvalid
		}
		application.SetDeliveryActorResolver(deliveryActors)
		application.SetWorkspaceAccess(chatbridge.LarkWorkspaceAccess{Identity: identities})
		if allowlist != nil {
			application.SetChatAllowlist(allowlist)
		}
		var cards conversation.ProgressCardStore
		var cardActions *conversation.CardActions
		var actionHandler conversation.CardActionHandler
		var projectionSource *larkChatProjectionSource
		if progress != nil {
			cards = progress
			pending, ok := progress.(conversation.PendingChatTurnStore)
			if !ok {
				return nil, conversation.ErrInvalid
			}
			projectionSource, err = newLarkChatProjectionSource(pending, agent, identities, config.Provider, config.TenantID)
			if err != nil {
				return nil, err
			}
			actionStore, ok := repository.(conversation.CardActionStore)
			if !ok {
				return nil, conversation.ErrInvalid
			}
			cardActions, err = conversation.NewCardActions(application, actionStore, larkChatActions{identity: identities, agent: agent, repository: repository, ownerQuestions: questions, resolveBotName: resolveBotName}, config.Provider, config.TenantID)
			if err != nil {
				return nil, err
			}
			actionHandler = cardActions
		}
		sdkConfig := imgateway.AdapterConfig{Provider: config.Provider, TenantID: config.TenantID, AppID: config.AppID, AppSecret: config.AppSecret, Domain: config.Domain, OnState: report, Cards: cards, Actions: actionHandler}
		var platform *larkPlatformChannel
		var platformBackend botchannel.Backend
		if len(platformChannels) > 0 {
			platform = platformChannels[0]
		}
		if platform != nil {
			if projectionSource != nil && resolveBotName != nil {
				projectionSource.resolveBotName = resolveBotName
			}
			platformBackend, err = platform.backend(bootstrap)
			if err != nil {
				return nil, err
			}
			sdkConfig.Actions, err = botchannel.NewReplyActions(platform.store, platformBackend, actionHandler)
			if err != nil {
				return nil, err
			}
			botReplies, ok := platform.store.(imgateway.ReplyDeliveryStore)
			if !ok {
				return nil, errors.New("platform bot card delivery store unavailable")
			}
			sdkConfig.BotReplies = botReplies
			if platform.groupChats != nil {
				sdkConfig.BotReplies = groupChatReplyStore{original: botReplies, autopilot: platform.autopilotReplies, groups: platform.groupChats.groups, progress: platform.groupChats.progress}
			}
			sdkConfig.InboundHook = platform.hook(bootstrap)
			sdkConfig.GroupLifecycle = platform.groupLifecycle(bootstrap)
			sdkConfig.MessageLifecycle = platform.messageLifecycle(bootstrap)
			sdkConfig.ThreadPolicy = platform.threaded
		}
		var interactionSession *chatbridge.LarkInteractionSession
		if platform != nil && platform.interactions != nil {
			interactionSession, err = platform.interactions.Configure(&sdkConfig, application, cardActions, repository)
			if err != nil {
				return nil, err
			}
		}
		sdkConfig.HandleInbound = func(ctx context.Context, event imgateway.InboundEvent) error {
			_, err := application.HandleInbound(ctx, event)
			return err
		}
		if platform != nil && platform.agentRuns != nil {
			configurePlatformIMDelivery(application, platform.agentRuns, config)
			application.SetFlowOriginAuthorizer(func(ctx context.Context, payload imgateway.OutboxPayload) error {
				if payload.ConnectionID != bootstrap.ConnectionID || payload.OriginAppID != bootstrap.AppID || payload.Provider != bootstrap.Provider || payload.TenantID != bootstrap.TenantID {
					return imgateway.ErrForbidden
				}
				if payload.OriginGroup {
					if platform.groupChats == nil {
						return imgateway.ErrForbidden
					}
					policy, ok := platform.groupChats.allowlist.(groupCollectionPolicy)
					if !ok {
						return imgateway.ErrForbidden
					}
					allowed, err := policy.CollectionAllowed(ctx, bootstrap.OrganizationID, payload.Provider, payload.ExternalChatID)
					if err != nil {
						return err
					}
					if !allowed {
						return imgateway.ErrForbidden
					}
				}
				bridge := platform.agentRuns
				if bridge.service == nil {
					return imgateway.ErrForbidden
				}
				origin := &automation.MessageOrigin{AppID: payload.OriginAppID, Provider: payload.Provider, ConnectionID: payload.ConnectionID, TenantID: payload.TenantID, ChatID: payload.ExternalChatID, RootMessageID: payload.ExternalThreadID, MessageID: payload.OriginMessageID}
				return bridge.service.AuthorizeMessageDelivery(ctx, payload.WorkspaceID, payload.RunID, payload.ExecutionGeneration, origin)
			})
		}
		sdkConfig.AuthorizeDelivery = application.AuthorizeDelivery
		sdk, err := chatbridge.OpenManagedLarkTransport(ctx, sdkConfig, implugins.NewRegistry)
		if err != nil {
			return nil, err
		}
		attached := false
		defer func() {
			if attached {
				return
			}
			shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = sdk.Stop(shutdownCtx)
		}()
		delivery, err := imgateway.NewDeliveryWorker(repository, sdk, "lark-outbox-"+workerID, 500*time.Millisecond)
		if err != nil {
			return nil, err
		}
		if err = delivery.SetChannelScope(config.Provider, config.TenantID); err != nil {
			return nil, err
		}
		relay, err := conversation.NewReplyRelay(candidates, application)
		if err != nil {
			return nil, err
		}
		relays, err := newLarkCompletionRelays(progress, projectionSource, application, runLinkBase)
		if err != nil {
			return nil, err
		}
		if platform != nil && relays != nil && relays.flow != nil {
			relays.flow.SetConsoleBaseResolver(platform.consoleBase)
		}
		sessionCtx, cancel := context.WithCancel(ctx)
		session := &managedLarkSession{ctx: sessionCtx, cancel: cancel, sdk: sdk}
		if interactionSession != nil {
			session.onClose = platform.interactions.Attach(sessionCtx, interactionSession, sdk)
		}
		if platform != nil {
			var senderRef imgateway.ReplySender = sdk
			platform.activeSender.Store(&senderRef)
			prevClose := session.onClose
			session.onClose = func() {
				platform.activeSender.CompareAndSwap(&senderRef, nil)
				if prevClose != nil {
					prevClose()
				}
			}
			if platform.groupChats != nil {
				safego.Go(&session.wg, "lark.group_delivery", func() { platform.groupChats.runDelivery(sessionCtx, bootstrap, sdk) })
			}
			guard := larkPlatformGuard{Backend: platformBackend, sender: sdk}
			engine, engineErr := botchannel.NewEngine(platform.store, guard, guard, config.Provider, config.TenantID, workerID, runLinkBase)
			if engineErr != nil {
				cancel()
				return nil, engineErr
			}
			engine.SetLoginURLResolver(platform.consoleBase)
			onBotError := func(err error) {
				slog.Warn("platform Bot durable work will retry", "provider", config.Provider, "error", imgateway.SanitizeChannelError(err))
			}
			runPlatformBot(sessionCtx, &session.wg, engine, platform.agentRunWatcher(config.Provider, config.TenantID), onBotError)
		}
		delivery.Start(sessionCtx)
		safego.Go(&session.wg, "lark.delivery_close", delivery.Close)
		if relays == nil {
			safego.Go(&session.wg, "lark.reply_relay", func() {
				relay.Run(sessionCtx, time.Second, 20, func(relayErr error) {
					slog.Warn("relay Workspace Agent result to Lark", "error", relayErr)
				})
			})
		}
		if cardActions != nil {
			safego.Go(&session.wg, "lark.card_actions", func() {
				cardActions.Run(sessionCtx, func(err error) { slog.Warn("process Lark card action", "error", imgateway.SanitizeChannelError(err)) })
			})
		}
		relays.start(sessionCtx, &session.wg)
		safego.Go(&session.wg, "lark.sdk", func() {
			if interactionSession != nil {
				defer session.onClose()
			}
			if startErr := sdk.Start(sessionCtx); startErr != nil && sessionCtx.Err() == nil {
				slog.Error("Lark long connection stopped", "provider", config.Provider, "error", startErr)
				report(imgateway.StateConnectionFailed, startErr)
				return
			}
			if sessionCtx.Err() == nil {
				report(imgateway.StateDisconnected, nil)
			}
		})
		attached = true
		return session, nil
	}
}

// larkCompletionRelays 是 progress 存储驱动的两个 relay：进度卡片和带结果去向的编排 Run。
type larkCompletionRelays struct {
	progress *conversation.ProgressRelay
	flow     *conversation.FlowCompletionRelay
}

// newLarkCompletionRelays 在 progress 为 nil 时返回 nil，会话只保留 P0/P1 行为。
func newLarkCompletionRelays(progress conversation.ProgressStore, projections conversation.ProgressCandidateSource, application *conversation.Application, runLinkBase string) (*larkCompletionRelays, error) {
	if progress == nil {
		return nil, nil
	}
	relays := &larkCompletionRelays{}
	var errs [2]error
	relays.progress, errs[0] = conversation.NewProgressRelay(projections, progress)
	relays.flow, errs[1] = conversation.NewFlowCompletionRelay(progress, application, runLinkBase)
	if err := errors.Join(errs[:]...); err != nil {
		return nil, err
	}
	return relays, nil
}

// start 在会话的 WaitGroup 中启动每个 relay，直到 ctx 结束。
func (relays *larkCompletionRelays) start(ctx context.Context, wg *sync.WaitGroup) {
	if relays == nil {
		return
	}
	loops := []struct {
		run      func(context.Context, time.Duration, int, func(error))
		interval time.Duration
		message  string
	}{
		{relays.progress.Run, time.Second, "relay progress card to Lark"},
		{relays.flow.Run, 2 * time.Second, "relay Fusion Agents flow result to Lark"},
	}
	for _, loop := range loops {
		wg.Go(func() {
			loop.run(ctx, loop.interval, 20, func(relayErr error) { slog.Warn(loop.message, "error", relayErr) })
		})
	}
}

// larkMessageStatus exposes the controller to the platform-config transport.
// Only the single deployment Organization is served; any other id reports
// disabled so the status never describes a foreign tenant.
type larkMessageStatus struct {
	controller     *imgateway.Controller
	organizationID string
}

func (status larkMessageStatus) MessageChannelStatus(_ context.Context, organizationID string) imgateway.ChannelStatus {
	if status.controller == nil || strings.TrimSpace(organizationID) != "" && organizationID != status.organizationID {
		return imgateway.ChannelStatus{State: imgateway.StateDisabled, UpdatedAt: time.Now().UTC()}
	}
	return status.controller.Status()
}

// larkChannelScope resolves the provider and tenant that chat bindings are
// keyed by from the saved message channel, so bindings follow the verified
// configuration instead of a boot-time environment value.
type larkChannelScope struct{ source imgateway.ConfigSource }

func (scope larkChannelScope) Resolve(ctx context.Context) (string, string, bool) {
	if scope.source == nil {
		return "", "", false
	}
	config, err := scope.source.ResolveChannel(ctx)
	if err != nil || !config.Enabled {
		return "", "", false
	}
	return config.Provider, config.TenantID, true
}

func newLarkCLIResolver(connector larkcli.CredentialService, registry *clibroker.Registry) *larkcli.Resolver {
	if connector == nil || registry == nil {
		return nil
	}
	return &larkcli.Resolver{Connector: connector, Registry: registry, Client: cliproxy.NewClient(nil)}
}

func newLarkConversationCLI(connector larkcli.CredentialService, registry *clibroker.Registry) workspaceagent.LarkCLIResolver {
	resolver := newLarkCLIResolver(connector, registry)
	if resolver == nil {
		return nil
	}
	return chatbridge.NewLarkConversationCLI(resolver)
}
