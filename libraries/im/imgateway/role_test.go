package imgateway

import (
	"errors"
	"testing"
)

func testRole() RoleIngress {
	return RoleIngress{ConnectionID: "conn-1", ManagedAgentID: "role-bot-1", ExternalScope: "tenant-a", ExternalBotID: "ou_bot", BindingGeneration: 3}
}

// ChannelConfig 依赖 == 判断配置是否变化；角色身份不能引入 map/slice 而破坏可比较性。
var _ = ChannelConfig{RoleIngress: testRole()} == ChannelConfig{}

func TestRoleIngressModeDistinguishesLegacyCompleteAndPartial(t *testing.T) {
	t.Parallel()
	if active, err := (RoleIngress{}).Mode(); active || err != nil {
		t.Fatalf("zero value must stay the legacy platform Bot mode: active=%v err=%v", active, err)
	}
	if active, err := testRole().Mode(); !active || err != nil {
		t.Fatalf("complete role: active=%v err=%v", active, err)
	}
	// 每一个字段单独缺失、只含空白、带首尾空白或代次为 0 都必须拒绝，不能回落旧模式。
	mutations := map[string]func(*RoleIngress){
		"missing connection":   func(r *RoleIngress) { r.ConnectionID = "" },
		"missing role bot":     func(r *RoleIngress) { r.ManagedAgentID = "" },
		"missing scope":        func(r *RoleIngress) { r.ExternalScope = "" },
		"missing external bot": func(r *RoleIngress) { r.ExternalBotID = "" },
		"zero generation":      func(r *RoleIngress) { r.BindingGeneration = 0 },
		"blank connection":     func(r *RoleIngress) { r.ConnectionID = "  " },
		"padded scope":         func(r *RoleIngress) { r.ExternalScope = " tenant-a" },
		"padded external bot":  func(r *RoleIngress) { r.ExternalBotID = "ou_bot\n" },
	}
	for name, mutate := range mutations {
		role := testRole()
		mutate(&role)
		if active, err := role.Mode(); active || !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: active=%v err=%v", name, active, err)
		}
	}
	// 只有一个字段（含仅空白）也不是零值。
	for _, role := range []RoleIngress{{ConnectionID: "conn-1"}, {ExternalBotID: " "}, {BindingGeneration: 1}} {
		if role.IsZero() {
			t.Errorf("%#v is partial, not legacy", role)
		}
		if _, err := role.Mode(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%#v err=%v", role, err)
		}
	}
}

func TestInboundEventRoleIdentityIsAllOrNothingAndHumanOnly(t *testing.T) {
	t.Parallel()
	legacy := InboundEvent{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat", EventID: "event", ExternalMessageID: "message", ExternalThreadID: "thread", SenderExternalID: "ou_alice", ChatType: ChatTypeDirect, Text: "hi"}
	if !legacy.Valid() || !legacy.RoleIngress().IsZero() {
		t.Fatal("platform Bot events without role identity must stay valid")
	}
	role := testRole()
	stamp := func(event InboundEvent, kind SenderKind) InboundEvent {
		event.ConnectionID, event.ManagedAgentID, event.ExternalScope = role.ConnectionID, role.ManagedAgentID, role.ExternalScope
		event.ReceiverExternalBotID, event.BindingGeneration, event.SenderKind = role.ExternalBotID, role.BindingGeneration, kind
		return event
	}
	human := stamp(legacy, SenderKindUser)
	if !human.Valid() || human.RoleIngress() != role {
		t.Fatalf("complete human role event rejected: %#v", human.RoleIngress())
	}
	for _, kind := range []SenderKind{SenderKindBot, SenderKindUnknown, ""} {
		if stamp(legacy, kind).Valid() {
			t.Errorf("role event with sender kind %q must never be valid", kind)
		}
	}
	partial := human
	partial.ReceiverExternalBotID = ""
	if partial.Valid() {
		t.Error("role event missing the receiver Bot identity must be invalid")
	}
	partial = human
	partial.BindingGeneration = 0
	if partial.Valid() {
		t.Error("role event missing the binding generation must be invalid")
	}
}

func TestReplyRoleIngressMirrorsFrozenFields(t *testing.T) {
	t.Parallel()
	role := testRole()
	reply := Reply{ConnectionID: role.ConnectionID, ManagedAgentID: role.ManagedAgentID, ExternalScope: role.ExternalScope, ExternalBotID: role.ExternalBotID, BindingGeneration: role.BindingGeneration}
	if reply.RoleIngress() != role || !(Reply{}).RoleIngress().IsZero() {
		t.Fatalf("reply role=%#v", reply.RoleIngress())
	}
}

func TestRegistryRejectsPartialRoleIngressBeforeAnyProvider(t *testing.T) {
	t.Parallel()
	opened := 0
	registry, err := NewRegistry(Provider{ID: "test", Open: func(AdapterConfig) (Adapter, error) { opened++; return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Open(AdapterConfig{Provider: "test", RoleIngress: RoleIngress{ConnectionID: "conn-1"}}); !errors.Is(err, ErrInvalid) || opened != 0 {
		t.Fatalf("partial role reached provider: opened=%d err=%v", opened, err)
	}
	if _, err := registry.Open(AdapterConfig{Provider: "test", RoleIngress: testRole()}); err != nil || opened != 1 {
		t.Fatalf("complete role: opened=%d err=%v", opened, err)
	}
	if _, err := registry.Open(AdapterConfig{Provider: "test"}); err != nil || opened != 2 {
		t.Fatalf("legacy config must still open: opened=%d err=%v", opened, err)
	}
}

func TestControllerRefusesPartialRoleConfigAndReplacesSessionOnGenerationChange(t *testing.T) {
	t.Parallel()
	source, factory := &fakeSource{}, &fakeFactory{}
	controller, err := NewController(source, factory.start)
	if err != nil {
		t.Fatal(err)
	}
	base := ChannelConfig{Provider: "lark", TenantID: "tenant-a", AppID: "app", AppSecret: "secret", Revision: 1, Enabled: true}

	partial := base
	partial.RoleIngress = RoleIngress{ConnectionID: "conn-1"}
	source.set(partial, nil)
	controller.Reconcile(t.Context())
	if status := controller.Status(); status.State != StateConfigurationUnavailable || factory.count() != 0 {
		t.Fatalf("partial role config started a session: status=%#v started=%d", status, factory.count())
	}

	complete := base
	complete.RoleIngress = testRole()
	source.set(complete, nil)
	controller.Reconcile(t.Context())
	if factory.count() != 1 || factory.started[0].RoleIngress != testRole() {
		t.Fatalf("complete role config did not start with its identity: %#v", factory.started)
	}
	controller.Reconcile(t.Context())
	if factory.count() != 1 {
		t.Fatal("unchanged role config must not restart the session")
	}

	next := complete
	next.RoleIngress.BindingGeneration++
	source.set(next, nil)
	controller.Reconcile(t.Context())
	if factory.count() != 2 || !closed(factory.sessions[0]) || factory.started[1].RoleIngress.BindingGeneration != 4 {
		t.Fatalf("a new binding generation must replace the session: started=%d", factory.count())
	}

	// 凭据轮换（只改 AppSecret，代次不变）同样替换会话，但不改变角色身份。
	rotated := next
	rotated.AppSecret = "rotated"
	source.set(rotated, nil)
	controller.Reconcile(t.Context())
	if factory.count() != 3 || factory.started[2].RoleIngress != next.RoleIngress {
		t.Fatalf("credential rotation changed identity or did not reconnect: %#v", factory.started)
	}

	source.set(partial, nil)
	controller.Reconcile(t.Context())
	if status := controller.Status(); status.State != StateConfigurationUnavailable || !closed(factory.sessions[2]) {
		t.Fatalf("a config that became partial must stop the running session: %#v", status)
	}
}

func TestControllerLegacyConfigWithoutRoleIngressStillStarts(t *testing.T) {
	t.Parallel()
	source, factory := &fakeSource{}, &fakeFactory{}
	controller, err := NewController(source, factory.start)
	if err != nil {
		t.Fatal(err)
	}
	source.set(ChannelConfig{Provider: "lark", TenantID: "tenant-a", AppID: "app", AppSecret: "secret", Revision: 1, Enabled: true}, nil)
	controller.Reconcile(t.Context())
	if factory.count() != 1 || !factory.started[0].RoleIngress.IsZero() {
		t.Fatalf("legacy platform Bot config regressed: %#v", factory.started)
	}
}
