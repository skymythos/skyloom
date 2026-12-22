package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notification"
	development "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/consolestate"
	conversation "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// registerConsoleState 在全部领域表建好后接入事务通知与开发机权威水位。
// 失败阻止启动，不能在浏览器已停轮询时静默提供不完整的通知模式。
func registerConsoleState(life *lifecycle, mux *http.ServeMux, f foundation, x *execution, c collabLayer) error {
	ctx, cancel := context.WithCancel(context.Background())
	if err := notification.Migrate(ctx, f.stores.postgresPool); err != nil {
		cancel()
		return err
	}
	sources := consoleStateSources{identities: f.identity.service}
	if x.developmentEnvironmentService != nil {
		sources.environment = x.developmentEnvironmentService
	}
	if c.workspace.conversations.local != nil {
		sources.local = c.workspace.conversations.local
	}
	service, err := notification.NewService(f.stores.postgresPool, notification.Options{FollowScope: sources.follow})
	if err == nil && sources.environment != nil {
		err = sources.environment.SetStateObserver(func(ctx context.Context, value development.Environment) error {
			return observeEnvironment(ctx, service, value)
		})
	}
	if err == nil {
		err = service.Start(ctx)
	}
	if err != nil {
		cancel()
		return err
	}
	life.OnStop(service.Close, cancel)
	f.stores.workspaceAgentRepository.SetEventWake(service.SubscribeWake)
	authzHub := consolestate.NewAuthzHub()
	if f.stores.authorizer.SetNotifier != nil {
		f.stores.authorizer.SetNotifier(func(_ context.Context, userIDs []string, workspaceID string) {
			authzHub.Publish(userIDs, workspaceID)
		})
	}
	handler := consolestate.New(consolestate.Config{
		Subscribe:      stateSubscriber(service),
		SubscribeAuthz: authzHub.Subscribe,
		Revalidate: func(ctx context.Context, r *http.Request) (iam.Principal, bool) {
			if f.identity.session != nil {
				return f.identity.session.AuthenticateRequest(ctx, r)
			}
			p, ok := iam.PrincipalFromContext(ctx)
			return p, ok
		},
	})
	mux.Handle("GET /api/v1/console/state-events", f.identity.authenticator.Middleware(handler))
	return nil
}

func stateSubscriber(service *notification.Service) consolestate.SubscribeFunc {
	return func(ctx context.Context, scope notification.Scope) (notification.Snapshot, <-chan notification.Update, func(), error) {
		subscription, err := service.Subscribe(ctx, scope)
		if err != nil {
			return notification.Snapshot{}, nil, nil, err
		}
		return subscription.Initial, subscription.Updates, subscription.Close, nil
	}
}

type consoleStateSources struct {
	identities interface {
		ResolveActivePrincipal(context.Context, string) (iam.Principal, error)
	}
	environment interface {
		List(context.Context, iam.Principal) ([]development.Environment, error)
		SetStateObserver(func(context.Context, development.Environment) error) error
	}
	local interface {
		WatchLocalStateChanges(context.Context, string, string, *conversation.StateChangeSnapshot) (conversation.StateChangeSnapshot, error)
	}
}

type consoleStateSink interface {
	Observe(context.Context, notification.Scope, string, string) error
	SetScopeModes(notification.Scope, map[string]string) error
}

// follow 每个实例/用户/Workspace 只运行一份等待，不随同页组件数或SSE连接数增加。
// 本地向量的 epoch/代次也进入摘要，因此旧进程未投递的变化由新权威基线覆盖。
func (sources consoleStateSources) follow(ctx context.Context, scope notification.Scope, service *notification.Service) {
	sources.followChanges(ctx, scope, service)
}

func (sources consoleStateSources) followChanges(ctx context.Context, scope notification.Scope, service consoleStateSink) {
	var after *conversation.StateChangeSnapshot
	modes := sources.environmentBaseline(ctx, scope, service)
	for ctx.Err() == nil {
		if sources.local == nil {
			_ = service.SetScopeModes(scope, modes)
			return
		}
		snapshot, err := sources.local.WatchLocalStateChanges(ctx, scope.UserID, scope.WorkspaceID, after)
		if err == nil {
			err = observeLocalState(ctx, service, scope, snapshot)
		}
		if err != nil {
			after = nil
			setLocalStateModes(modes, "legacy")
			_ = service.SetScopeModes(scope, modes)
			if !waitStateRetry(ctx) {
				return
			}
			continue
		}
		setLocalStateModes(modes, "notification")
		if service.SetScopeModes(scope, modes) != nil {
			return
		}
		after = &snapshot
	}
}

var localStateTopics = []string{"chat.projects", "chat.conversations", "chat.threads", "chat.roles"}

func setLocalStateModes(modes map[string]string, mode string) {
	for _, topic := range localStateTopics {
		modes[topic] = mode
	}
}

func (sources consoleStateSources) environmentBaseline(ctx context.Context, scope notification.Scope, service consoleStateSink) map[string]string {
	modes := map[string]string{"environment.personal": "legacy"}
	if sources.environment == nil {
		return modes
	}
	p, err := sources.identities.ResolveActivePrincipal(ctx, scope.UserID)
	if err != nil || !p.CanAccessWorkspace(scope.WorkspaceID) {
		return modes
	}
	values, err := sources.environment.List(ctx, p)
	if err != nil {
		return modes
	}
	for _, value := range values {
		if observeEnvironment(ctx, service, value) != nil {
			return modes
		}
	}
	modes["environment.personal"] = "notification"
	return modes
}

func observeLocalState(ctx context.Context, service consoleStateSink, scope notification.Scope, snapshot conversation.StateChangeSnapshot) error {
	for _, version := range snapshot.Versions {
		digest := fmt.Sprintf("%s:%d:%d", snapshot.SourceEpoch, snapshot.RuntimeGeneration, version.Version)
		if err := service.Observe(ctx, scope, version.Topic, digest); err != nil {
			return err
		}
	}
	return nil
}

// observeEnvironment 同步健康探测时间，防止通知模式下页面缓存超过健康新鲜度期限。
func observeEnvironment(ctx context.Context, service consoleStateSink, value development.Environment) error {
	type health struct {
		ID, State, Code string
		CheckedAt       *time.Time
	}
	if !value.Ready {
		// 停止/恢复中的 GET 可能仍携带上次 Provider 代次；它不表示当前可用计算状态。
		value.Generation, value.PodIP = 0, ""
	}
	services := make([]health, 0, len(value.ManagedServices))
	for _, item := range value.ManagedServices {
		services = append(services, health{item.ID, item.Health.State, item.Health.Code, item.Health.CheckedAt})
	}
	data, err := json.Marshal(struct {
		ID, Status, PodIP string
		Ready             bool
		Generation        uint64
		Services          []health
	}{value.ID, value.Status, value.PodIP, value.Ready, value.Generation, services})
	if err != nil {
		return err
	}
	digest := sha256.Sum256(data)
	return service.Observe(ctx, notification.Scope{UserID: value.OwnerID}, "environment.personal", hex.EncodeToString(digest[:]))
}

func waitStateRetry(ctx context.Context) bool {
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
