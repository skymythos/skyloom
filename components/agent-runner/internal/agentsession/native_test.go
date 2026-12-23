package agentsession

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	acp "github.com/coder/acp-go-sdk"

	acpbot "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/acp"
)

func newTestManager(cfg Config) (*Manager, error) {
	return newTestManagerContext(context.Background(), cfg)
}
func newTestManagerContext(ctx context.Context, cfg Config) (*Manager, error) {
	cfg.NativeFactory = acpbot.New
	return NewContext(ctx, cfg)
}

// client 只保留旧测试的接线形状；通知解码与业务回调均调用生产实现。
type client struct {
	runtime       *runtime
	native        *acpbot.Client
	configuration harness.Configuration
}

func (c *client) receiver() *acpbot.Client {
	if c.native == nil {
		c.native = acpbot.NewClient(c.runtime.runtimeID, &c.configuration, c.runtime.observer(), func() string { return c.runtime.sessionID })
	}
	return c.native
}
func (c *client) SessionUpdate(ctx context.Context, in acp.SessionNotification) error {
	return c.receiver().SessionUpdate(ctx, in)
}
func (c *client) RequestPermission(ctx context.Context, in acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
	return c.receiver().RequestPermission(ctx, in)
}
func (c *client) HandleExtensionMethod(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	return c.receiver().HandleExtensionMethod(ctx, method, raw)
}

func newTestNative(t *testing.T) port.Driver {
	t.Helper()
	driver, err := acpbot.New("")
	if err != nil {
		t.Fatal(err)
	}
	return driver
}

// 空字符串选项 ID 与取消不同，迁移到消费方端口不能丢失选择信息。
func TestPermissionOutcomePreservesOptionIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		offered  bool
	}{
		{name: "empty ID", offered: true},
		{name: "native ID", id: "once", offered: true},
		{name: "no allow-once option"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := &runtime{runtimeID: "codex", current: &activeTurn{actionMode: "automatic"}}
			input := acp.RequestPermissionRequest{}
			if tc.offered {
				input.Options = []acp.PermissionOption{{OptionId: acp.PermissionOptionId(tc.id), Kind: acp.PermissionOptionKindAllowOnce}}
			}
			result, err := (&client{runtime: rt}).RequestPermission(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			if (result.Outcome.Selected != nil) != tc.offered {
				t.Fatalf("permission outcome: %+v", result.Outcome)
			}
			if result.Outcome.Selected != nil && string(result.Outcome.Selected.OptionId) != tc.id {
				t.Fatalf("permission option changed: %+v", result.Outcome)
			}
		})
	}
}

func TestAutomaticModeSwitchModePermission(t *testing.T) {
	for _, tc := range []struct {
		name     string
		workMode string
		wantAsk  bool
	}{
		{name: "default work mode auto-allows switch_mode", workMode: "default", wantAsk: false},
		{name: "empty work mode auto-allows switch_mode", workMode: "", wantAsk: false},
		{name: "plan work mode asks confirmation with plan exit reason", workMode: "plan", wantAsk: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var emitted []agentbotv1.Event
			rt := &runtime{
				runtimeID: "codex",
				current: &activeTurn{
					id:          "turn-1",
					actionMode:  "automatic",
					workMode:    tc.workMode,
					permissions: map[string]*permissionWait{},
					emit: func(ev agentbotv1.Event) error {
						emitted = append(emitted, ev)
						return nil
					},
				},
			}
			ctx, cancel := context.WithCancel(t.Context())
			if tc.wantAsk {
				cancel()
			} else {
				defer cancel()
			}
			title := "Exit plan mode"
			kind := acp.ToolKindSwitchMode
			res, err := (&client{runtime: rt}).RequestPermission(ctx, acp.RequestPermissionRequest{
				ToolCall: acp.ToolCallUpdate{Title: &title, Kind: &kind},
				Options: []acp.PermissionOption{
					{OptionId: "once", Name: "Allow once", Kind: acp.PermissionOptionKindAllowOnce},
					{OptionId: "always", Name: "Allow always", Kind: acp.PermissionOptionKindAllowAlways},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantAsk {
				if len(emitted) != 1 || emitted[0].Kind != "permission" || emitted[0].Permission == nil {
					t.Fatalf("expected permission prompt, got %+v", emitted)
				}
				if !strings.Contains(emitted[0].Permission.Title, "计划已完成，确认切回执行模式") {
					t.Fatalf("unexpected switch_mode title: %q", emitted[0].Permission.Title)
				}
			} else {
				if len(emitted) != 0 || res.Outcome.Selected == nil || string(res.Outcome.Selected.OptionId) != "once" {
					t.Fatalf("expected auto allow, emitted=%+v outcome=%+v", emitted, res.Outcome)
				}
			}
		})
	}
}
