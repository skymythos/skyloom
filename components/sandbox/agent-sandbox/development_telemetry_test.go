package agentsandbox

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/sandboxtoken"
)

func testDevelopmentTelemetry() []sandbox.EnvVar {
	return []sandbox.EnvVar{{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: "http://collector:4318"}, {Name: "OTEL_EXPORTER_OTLP_PROTOCOL", Value: "http/protobuf"}, {Name: "OTEL_METRIC_EXPORT_INTERVAL", Value: "5000"}}
}

// 标准出口可进入个人Runtime；凭据字段、不安全URL或错误单位在创建前拒绝。
func TestDevelopmentTelemetryConfigurationIsBounded(t *testing.T) {
	valid := testDevelopmentTelemetry()
	if err := validateDevelopmentTelemetry(valid); err != nil {
		t.Fatal(err)
	}
	invalid := [][]sandbox.EnvVar{
		{{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: "http://user:secret@collector:4318"}},
		{{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: "file:///tmp/trace"}},
		{{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: "http://collector?token=secret"}},
		{{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: "http://collector#fragment"}},
		{{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: ""}},
		{{Name: "OTEL_EXPORTER_OTLP_HEADERS", Value: "secret"}},
		{valid[0], valid[0]},
		{valid[0], {Name: "OTEL_EXPORTER_OTLP_PROTOCOL", Value: "json"}},
		{valid[0], {Name: "OTEL_METRIC_EXPORT_INTERVAL", Value: "0"}},
		{valid[0], {Name: "OTEL_METRIC_EXPORT_INTERVAL", Value: "NaN"}},
		{{Name: "OTEL_EXPORTER_OTLP_PROTOCOL", Value: "grpc"}},
	}
	for i, values := range invalid {
		_, err := New(Config{APIURL: "https://kubernetes.example", Namespace: "fusion", InstallationID: "fusion-local", DefaultImage: "runner:v1", DevelopmentTelemetryEnv: values})
		if err == nil {
			t.Fatalf("invalid case %d accepted", i)
		}
	}
}

func TestDevelopmentTelemetryOnlyProjectsToPersonalRuntime(t *testing.T) {
	a, err := New(Config{APIURL: "https://kubernetes.example", Namespace: "fusion", InstallationID: "fusion-local", DefaultImage: "runner:v1", DevelopmentTelemetryEnv: testDevelopmentTelemetry()})
	if err != nil {
		t.Fatal(err)
	}
	for _, purpose := range []sandbox.Purpose{sandbox.PurposeDevelopment, sandbox.PurposeTask} {
		object := a.sandboxObject("sandbox", nil, kubeworkload.Task{Purpose: purpose, Env: []sandbox.EnvVar{{Name: "KEEP", Value: "yes"}}})
		containers := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)
		runner := containers[0].(map[string]any)
		found := false
		for _, value := range runner["env"].([]any) {
			entry := value.(map[string]any)
			found = found || entry["name"] == "OTEL_EXPORTER_OTLP_ENDPOINT"
		}
		if found != (purpose == sandbox.PurposeDevelopment) {
			t.Fatalf("purpose=%s env=%v", purpose, runner["env"])
		}
	}
}

// 存量个人环境升级在镜像CAS内补齐出口；重试只写一次，字段丢失不能冒充完整target。
func TestDevelopmentUpgradeProjectsTelemetryAtomically(t *testing.T) {
	a, api, handle := newRuntimeProjectionFixture(t)
	a.developmentTelemetryEnv = testDevelopmentTelemetry()
	from, err := a.InspectDevelopmentRuntime(t.Context(), handle)
	if err != nil {
		t.Fatal(err)
	}
	writes := 0
	api.before = func(method, _ string, body map[string]any) {
		if method != http.MethodPatch {
			return
		}
		writes++
		containers := body["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)
		if !a.developmentTelemetryMatches([]map[string]any{containers[0].(map[string]any)}) {
			t.Error("upgrade omitted telemetry")
		}
	}
	for range 2 {
		if err = a.UpgradeDevelopmentRuntime(t.Context(), handle, from, runtimeTestImage("b")); err != nil {
			t.Fatal(err)
		}
	}
	if writes != 1 {
		t.Fatalf("writes=%d", writes)
	}
	object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
	runner := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	runner["env"] = []any{}
	if err = a.UpgradeDevelopmentRuntime(t.Context(), handle, from, runtimeTestImage("b")); err == nil {
		t.Fatal("partial target accepted")
	}
}

func TestDevelopmentTelemetryReplacementPreservesSecretReferences(t *testing.T) {
	a := &Adapter{developmentTelemetryEnv: testDevelopmentTelemetry()}
	secret := map[string]any{"name": "MODEL_KEY", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": "model", "key": "key"}}}
	c := map[string]any{"name": "runner", "env": []any{secret, map[string]any{"name": "OTEL_EXPORTER_OTLP_ENDPOINT", "value": "http://old"}}}
	a.projectTelemetryContainer(c)
	if !a.developmentTelemetryMatches([]map[string]any{c}) || c["env"].([]any)[0].(map[string]any)["valueFrom"] == nil {
		t.Fatalf("env=%v", c["env"])
	}
	a.developmentTelemetryEnv = nil
	a.projectTelemetryContainer(c)
	if !a.developmentTelemetryMatches([]map[string]any{c}) || len(c["env"].([]any)) != 1 {
		t.Fatalf("disabled env=%v", c["env"])
	}
	if a.developmentTelemetryMatches(nil) {
		t.Fatal("missing runner accepted")
	}
}

func TestDevelopmentUpgradeBackfillsDaemonTokenSecretAndEnv(t *testing.T) {
	a, api, handle := newRuntimeProjectionFixture(t)
	tokenKey := []byte(strings.Repeat("k", 32))
	a.developmentDaemonTokenKey = tokenKey
	secretName := handle.Properties["secret"]
	secretPath := a.coreResourcePath("secrets", secretName)
	sandboxPath := a.sandboxResourcePath(handle.Properties["sandbox"])
	if api.objects[secretPath] == nil {
		t.Fatalf("missing fixture secret at %s", secretPath)
	}
	from, err := a.InspectDevelopmentRuntime(t.Context(), handle)
	if err != nil {
		t.Fatal(err)
	}
	secretPatches, sandboxPatches := 0, 0
	api.before = func(method, path string, _ map[string]any) {
		if method != http.MethodPatch {
			return
		}
		if path == secretPath {
			secretPatches++
		}
		if path == sandboxPath {
			sandboxPatches++
		}
	}
	for range 2 {
		if err = a.UpgradeDevelopmentRuntime(t.Context(), handle, from, runtimeTestImage("b")); err != nil {
			t.Fatal(err)
		}
	}
	if secretPatches != 1 || sandboxPatches != 1 {
		t.Fatalf("expected 1 secret patch and 1 sandbox patch, got secret=%d sandbox=%d", secretPatches, sandboxPatches)
	}
	rawEncoded, _ := api.objects[secretPath]["data"].(map[string]any)[sandboxtoken.DaemonTokenEnv].(string)
	decoded, err := base64.StdEncoding.DecodeString(rawEncoded)
	if err != nil {
		t.Fatalf("invalid base64 daemon token: %v", err)
	}
	expected := sandboxtoken.DeriveDaemonToken(tokenKey, "development", handle.TaskID, 1)
	if string(decoded) != expected {
		t.Fatalf("decoded daemon token mismatch")
	}
	runner := api.objects[sandboxPath]["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	if !a.developmentDaemonAuthMatches([]map[string]any{runner}, secretName) {
		t.Fatalf("runner env missing daemon token secretKeyRef: %v", runner["env"])
	}
}
