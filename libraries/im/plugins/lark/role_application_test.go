package lark

import "testing"

// 飞书负责应用的可见范围；可信连接已核对 App/Bot 后，Fusion 不再按企业信息
// 拒绝事件。事件仍使用连接冻结的命名空间，不能从原始 tenant 字段改写路由。
func TestRoleAdapterUsesApplicationIdentityWithoutTenantAdmission(t *testing.T) {
	for _, tenant := range []string{"another-enterprise", ""} {
		t.Run(tenant, func(t *testing.T) {
			h := newRoleHarness(t, matchingBot())
			h.start(t)
			spec := humanEvent("application")
			spec.headerTenant, spec.senderTenant = tenant, tenant
			if err := h.transport.handler(t.Context(), spec.normalized(t)); err != nil {
				t.Fatal(err)
			}
			if len(h.inbound) != 1 || h.inbound[0].RoleIngress() != testRoleIngress() || h.inbound[0].TenantID != roleScope {
				t.Fatalf("connection namespace changed: %+v", h.inbound)
			}
		})
	}
}

func TestOfficialSDKPreservesConnectionNamespaceWithoutTenantAdmission(t *testing.T) {
	pipeline := newSDKPipeline(t, matchingBotInfo)
	pipeline.start(t)
	spec := humanEvent("independent-tenant")
	spec.headerTenant, spec.senderTenant = "other-tenant", ""
	pipeline.deliver(t, spec)
	event := pipeline.next(t)
	if event.ExternalMessageID != "om_independent-tenant" || event.RoleIngress() != testRoleIngress() || event.TenantID != roleScope {
		t.Fatalf("connection namespace changed: %+v", event)
	}
}
