package application

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
)

// relayStoreStub 记录每个 relay 来源被轮询的次数。
type relayStoreStub struct {
	conversation.ProgressStore
	calls [2]atomic.Int32
	err   error
}

func (stub *relayStoreStub) ListProgressCandidates(context.Context, int) ([]conversation.ProgressCandidate, error) {
	stub.calls[0].Add(1)
	return nil, stub.err
}

func (stub *relayStoreStub) ListFlowCompletions(context.Context, int) ([]conversation.FlowCompletion, error) {
	stub.calls[1].Add(1)
	return nil, stub.err
}

func (stub *relayStoreStub) polledAll() bool {
	for index := range stub.calls {
		if stub.calls[index].Load() == 0 {
			return false
		}
	}
	return true
}

// 每个会话为两个 relay 各启动一个轮询循环，其中包括编排结果 relay；没有 progress 存储时不启动。
func TestLarkCompletionRelaysPollEverySource(t *testing.T) {
	t.Parallel()
	application, err := conversation.NewApplication(conversationtest.NewMemoryRepository(), larkIdentityResolver{}, larkAgentSubmitter{})
	if err != nil {
		t.Fatal(err)
	}
	if relays, err := newLarkCompletionRelays(nil, nil, application, ""); relays != nil || err != nil {
		t.Fatalf("relays=%v err=%v", relays, err)
	}
	(*larkCompletionRelays)(nil).start(t.Context(), &sync.WaitGroup{})
	if _, err = newLarkCompletionRelays(&relayStoreStub{}, nil, application, ""); err == nil {
		t.Fatal("a missing projection source must be refused")
	}
	// 来源报错时 relay 记录警告并继续轮询。
	stub := &relayStoreStub{err: errors.New("source unavailable")}
	relays, err := newLarkCompletionRelays(stub, stub, application, "https://console.example.com")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	relays.start(ctx, &wg)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for !stub.polledAll() {
		select {
		case <-deadline.C:
			t.Fatal("timed out waiting for lark completion relays to poll all")
		case <-ticker.C:
		}
	}
	cancel()
	wg.Wait()
	if !stub.polledAll() {
		t.Fatal("every relay source must be polled")
	}
}

type replyCandidatesStub struct{}

func (replyCandidatesStub) ListReplyCandidates(context.Context, int) ([]conversation.ReplyCandidate, error) {
	return nil, nil
}

// 没有 progress 存储的会话只启动回复 relay，关闭时等待全部循环结束。
func TestManagedLarkSessionWithoutProgressStartsAndCloses(t *testing.T) {
	t.Parallel()
	factory := managedLarkFactory(conversationtest.NewMemoryRepository(), replyCandidatesStub{}, nil, nil, nil, nil, "worker-test", "", nil)
	config := imgateway.ChannelConfig{Provider: "lark", TenantID: "tenant-a", AppID: "cli_test", AppSecret: "test-secret", Domain: "http://127.0.0.1:1", Enabled: true}
	session, err := factory(t.Context(), config, func(string, error) {})
	if err != nil {
		t.Fatal(err)
	}
	session.Close()
}
