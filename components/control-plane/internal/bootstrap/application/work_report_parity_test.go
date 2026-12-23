package application

import (
	"encoding/json"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestWorkReportProviderParity(t *testing.T) {
	t.Parallel()
	for provider, domain := range map[string]string{"lark": "https://open.larksuite.com", "feishu": "https://open.feishu.cn"} {
		t.Run(provider, func(t *testing.T) {
			f := newReportIntegration(t, provider)
			ctx := identity.WithPrincipal(t.Context(), f.owner)
			tools, err := f.bridge.ResolveWorkTools(ctx, f.owner, "workspace", "conv", "turn")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = tools[6].Execute(ctx, agentruntime.RuntimeToolCall{Name: "skymythos_work_start__v1", WorkspaceID: "workspace", TurnID: "turn", Arguments: json.RawMessage(`{"title":"群报告"}`)}); err != nil {
				t.Fatal(err)
			}
			scope, err := f.reports.scope(ctx, f.owner, f.root)
			if err != nil || scope.Provider != provider || scope.APIDomain != domain {
				t.Fatalf("wrong report provider or region: %+v error=%v", scope, err)
			}
			input := nativereport.Input{CommandID: "provider-report", Title: "完整报告", Summary: "群共享结论", Markdown: "# 完整报告", Connection: nativereport.Connection{AssetID: "lark-mcp", Version: "1", EnvironmentID: "default"}}
			arguments, _ := json.Marshal(input)
			raw, err := tools[7].Execute(ctx, agentruntime.RuntimeToolCall{Name: "skymythos_work_report__v1", WorkspaceID: "workspace", TurnID: "turn", Arguments: arguments})
			if err != nil {
				t.Fatal(err)
			}
			var result nativereport.Version
			if json.Unmarshal(raw, &result) != nil || result.RootID != f.root.ID || result.State != "queued" || result.URL == "" || f.nativeCreates.Load() != 1 {
				t.Fatalf("report not delivered through shared protocol: %s", raw)
			}
		})
	}
}
