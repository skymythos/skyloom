package development

import (
	"context"
	"log/slog"
	"os"
	"time"

	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// startConversationTelemetry 由进程拥有标准批量出口；配置故障降级，不中断会话执行。
// 复用查询后端认可的 runner service 名，业务来源由 workload.kind 区分。
// 返回的关闭函数在取消后仍有独立的10秒刷新预算，不延长会话执行期限。
func startConversationTelemetry(ctx context.Context) (observability.Recorder, func()) {
	runtime, err := observability.NewOTelRuntime(ctx, observability.OTelConfig{
		Enabled: observability.OTelEnabledFromEnvironment(os.LookupEnv), ServiceName: "fusion-runner-controller", CaptureContent: false,
	})
	if err != nil {
		slog.Warn("configure conversation OpenTelemetry failed; execution continues without traces")
		return nil, func() {}
	}
	return runtime.Recorder, func() {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := runtime.Shutdown(shutdownCtx); err != nil {
			slog.Warn("conversation OpenTelemetry did not finish flushing")
		}
	}
}
