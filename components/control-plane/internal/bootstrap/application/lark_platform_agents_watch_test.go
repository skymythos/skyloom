package application

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"

	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type idlePlatformBackend struct{}

func (idlePlatformBackend) Resolve(context.Context, botchannel.Event) (botchannel.Actor, error) {
	return botchannel.Actor{}, botchannel.ErrUnauthorized
}
func (idlePlatformBackend) Process(context.Context, botchannel.Actor, botchannel.Session, botchannel.Input) (botchannel.Result, error) {
	return botchannel.Result{}, nil
}
func (idlePlatformBackend) Poll(context.Context, botchannel.Actor, botchannel.Session, botchannel.Execution) (botchannel.PollResult, error) {
	return botchannel.PollResult{Done: true}, nil
}
func (idlePlatformBackend) CanDeliver(context.Context, botchannel.Actor, botchannel.Session) error {
	return nil
}

// 平台 Bot 会话启动任务处理、回复投递和运行卡扫描，关闭时等待三者结束。
func TestManagedLarkSessionStartsPlatformBotWithRunCardWatcher(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := botchannel.NewPostgresStore(pool)
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	platform := &larkPlatformChannel{store: store, agentRuns: &larkAgentRunBridge{}, backend: func(larkChannelBootstrap) (botchannel.Backend, error) {
		return idlePlatformBackend{}, nil
	}}
	factory := managedLarkFactory(conversationtest.NewMemoryRepository(), replyCandidatesStub{}, nil, nil, nil, nil, "worker-test", "", nil, platform)
	config := imgateway.ChannelConfig{Provider: "lark", TenantID: "tenant-a", AppID: "cli_test", AppSecret: "test-secret", Domain: "http://127.0.0.1:1", Enabled: true}
	session, err := factory(t.Context(), config, func(string, error) {})
	if err != nil {
		t.Fatal(err)
	}
	session.Close()
}
