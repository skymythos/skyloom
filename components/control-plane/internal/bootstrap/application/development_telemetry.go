package application

import (
	"strings"

	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// developmentTelemetryEnvironment 只将平台标准出口投影到个人 Runtime。
// SDK 显式关闭或没有基址时返回空；不复制 headers、数据库或模型凭据。
func developmentTelemetryEnvironment(lookup func(string) (string, bool)) []sandbox.EnvVar {
	if !observability.OTelEnabledFromEnvironment(lookup) {
		return nil
	}
	endpoint, _ := lookup("OTEL_EXPORTER_OTLP_ENDPOINT")
	if strings.TrimSpace(endpoint) == "" {
		return nil
	}
	result := []sandbox.EnvVar{}
	for _, name := range []string{"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_PROTOCOL", "OTEL_METRIC_EXPORT_INTERVAL"} {
		if value, _ := lookup(name); strings.TrimSpace(value) != "" {
			result = append(result, sandbox.EnvVar{Name: name, Value: strings.TrimSpace(value)})
		}
	}
	return result
}
