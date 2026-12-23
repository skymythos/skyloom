package dingtalk

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// 只有受信 Stream 的匹配回调才能证明冻结身份，错误机器人不得打开出站门。
func TestReceiverBindingRequiresRobotCode(t *testing.T) {
	cfg := config(&receiptStore{})
	states := 0
	cfg.OnState = func(string, error) { states++ }
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{`{"chatbotUserId":"bot","robotCode":"other"}`, `{}`} {
		if err := a.handleCallback(context.Background(), streamMessage{Data: data}); err == nil || a.gate() || states != 0 {
			t.Fatal("mismatched identity opened gate")
		}
	}
	msg := streamMessage{Data: `{"chatbotUserId":"bot","robotCode":"robot"}`}
	_ = a.handleCallback(context.Background(), msg)
	_ = a.handleCallback(context.Background(), msg)
	if !a.gate() || states != 1 {
		t.Fatal("matching identity did not open gate once")
	}
}

func TestConfigRequiresFrozenApplicationAndRobot(t *testing.T) {
	for _, mutate := range []func(*imgateway.AdapterConfig){
		func(c *imgateway.AdapterConfig) { c.RoleIngress.ExternalBotID = "other" },
		func(c *imgateway.AdapterConfig) { c.AppID = "other" },
	} {
		cfg := config(&receiptStore{})
		mutate(&cfg)
		if _, err := New(cfg); !errors.Is(err, imgateway.ErrInvalid) {
			t.Fatal("mismatched frozen identity accepted")
		}
	}
}

// HTTP 服务器模拟认证错误和成功状态，确保失败不会继续拨 WebSocket。
func TestOpenAuthenticationAndURLBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name    string
		code    int
		body    string
		success bool
	}{
		{"rejected", 401, `{}`, false},
		{"insecure endpoint", 200, `{"endpoint":"ws://example/ws","ticket":"ticket"}`, false},
		{"existing ticket", 200, `{"endpoint":"wss://wss-open-connection.dingtalk.com/ws?ticket=old","ticket":"ticket"}`, false},
		{"foreign endpoint", 200, `{"endpoint":"wss://example.com/ws","ticket":"ticket"}`, false},
		{"suffix spoof", 200, `{"endpoint":"wss://dingtalk.com.example.com/ws","ticket":"ticket"}`, false},
		{"foreign port", 200, `{"endpoint":"wss://wss-open-connection.dingtalk.com:8443/ws","ticket":"ticket"}`, false},
		{"valid", 200, `{"endpoint":"wss://wss-open-connection.dingtalk.com/ws?x=1","ticket":"a+b"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			a, err := New(config(&receiptStore{}))
			if err != nil {
				t.Fatal(err)
			}
			target, _ := url.Parse(server.URL)
			a.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
				return http.DefaultTransport.RoundTrip(r)
			})
			endpoint, err := a.open(context.Background())
			if (err == nil) != tc.success {
				t.Fatalf("endpoint=%q err=%v", endpoint, err)
			}
			if tc.success && !strings.Contains(endpoint, "ticket=a%2Bb") {
				t.Fatalf("ticket encoding: %s", endpoint)
			}
		})
	}
}

func TestCancelledOpenAndStopBeforeStart(t *testing.T) {
	a, err := New(config(&receiptStore{}))
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	a.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		close(entered)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	done := make(chan error, 1)
	go func() { done <- a.Start(context.Background()) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("open did not start")
	}
	_ = a.Stop(context.Background())
	select {
	case err := <-done:
		if !errors.Is(err, imgateway.ErrUnavailable) {
			t.Fatalf("start=%v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancel blocked")
	}
	if err := a.Start(context.Background()); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatalf("restart=%v", err)
	}
}

func TestDeliveryRejectsUnsupportedOrForeignTargets(t *testing.T) {
	a, err := New(config(&receiptStore{}))
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.ready = true
	a.mu.Unlock()
	a.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected network request")
		return nil, errors.New("unexpected request")
	})
	base := imgateway.Reply{ID: "reply", Provider: "dingtalk", TenantID: "app", ChatID: "group", ChatType: imgateway.ChatTypeGroup, Text: "hello", ConnectionID: "conn", ManagedAgentID: "role", ExternalScope: "app", ExternalBotID: "robot", BindingGeneration: 1}
	for _, modify := range []func(*imgateway.Reply){
		func(r *imgateway.Reply) { r.BindingGeneration++ },
		func(r *imgateway.Reply) { r.Threaded = true },
		func(r *imgateway.Reply) { r.AnswerActions = true },
		func(r *imgateway.Reply) { r.Setup = &imgateway.RoleSetupCard{} },
		func(r *imgateway.Reply) { r.Text = strings.Repeat("字", 20001) },
	} {
		r := base
		modify(&r)
		if err := a.SendBotReply(context.Background(), r); err == nil {
			t.Fatal("unsupported reply accepted")
		}
	}
}
