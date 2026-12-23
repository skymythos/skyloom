package application

import "testing"

func TestDevelopmentTelemetryEnvironmentUsesOnlyStandardMetadata(t *testing.T) {
	t.Parallel()
	values := map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": " http://collector:4318 ", "OTEL_EXPORTER_OTLP_PROTOCOL": " http/protobuf ", "OTEL_METRIC_EXPORT_INTERVAL": "5000", "OTEL_EXPORTER_OTLP_HEADERS": "secret", "PGPASSWORD": "secret"}
	lookup := func(name string) (string, bool) { v, ok := values[name]; return v, ok }
	got := developmentTelemetryEnvironment(lookup)
	if len(got) != 3 || got[0].Value != "http://collector:4318" || got[1].Value != "http/protobuf" {
		t.Fatalf("env=%v", got)
	}
	values["OTEL_SDK_DISABLED"] = "true"
	if got = developmentTelemetryEnvironment(lookup); len(got) != 0 {
		t.Fatalf("SDK disabled: %v", got)
	}
	delete(values, "OTEL_SDK_DISABLED")
	delete(values, "OTEL_EXPORTER_OTLP_ENDPOINT")
	values["OTEL_TRACES_EXPORTER"] = "otlp"
	if got = developmentTelemetryEnvironment(lookup); len(got) != 0 {
		t.Fatalf("missing endpoint: %v", got)
	}
	delete(values, "OTEL_TRACES_EXPORTER")
	if got = developmentTelemetryEnvironment(lookup); len(got) != 0 {
		t.Fatalf("no exporter: %v", got)
	}
}
