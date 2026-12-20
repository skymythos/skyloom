package application

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/webhookconfig"
)

// requireLiveWebhookSettings 验证真实装配不要求部署域名，且修改数据库立即改变运行时地址。
func requireLiveWebhookSettings(t *testing.T, st *smokeStack) {
	t.Helper()
	resolve := st.h.cowork.service.Webhooks.ResolveBaseURL
	if resolve == nil {
		t.Fatal("runtime webhook settings were not wired")
	}
	if address, err := resolve(t.Context()); err != nil || address != "" {
		t.Fatalf("initial=%q %v", address, err)
	}
	writer := webhookconfig.NewPostgresRepository(st.rt.foundation.stores.postgresPool)
	initial, err := writer.Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for index, address := range []string{"https://first.example", "https://changed.example", ""} {
		if _, err := writer.Save(t.Context(), address, initial.ConsolePublicBaseURL, initial.Revision+uint64(index)); err != nil {
			t.Fatal(err)
		}
		if got, err := resolve(t.Context()); err != nil || got != address {
			t.Fatalf("runtime=%q %v want=%q", got, err, address)
		}
	}
}
