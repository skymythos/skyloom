package agentsandbox

import (
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"strconv"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/sandboxtoken"
)

// validateDevelopmentTelemetry 限定 provider 可投影的无凭据 OTLP 配置。
// 例如 endpoint=http://collector:4318 可接受；headers、URL userinfo 均在创建前拒绝。
func validateDevelopmentTelemetry(values []sandbox.EnvVar) error {
	seen := map[string]bool{}
	for _, v := range values {
		if seen[v.Name] || v.Value == "" {
			return errors.New("invalid development telemetry environment")
		}
		seen[v.Name] = true
		if err := validateDevelopmentTelemetryValue(v); err != nil {
			return err
		}
	}
	if len(values) > 0 && !seen["OTEL_EXPORTER_OTLP_ENDPOINT"] {
		return errors.New("development OTLP endpoint is required")
	}
	return nil
}

func validateDevelopmentTelemetryValue(v sandbox.EnvVar) error {
	switch v.Name {
	case "OTEL_EXPORTER_OTLP_ENDPOINT":
		return validateDevelopmentOTLPEndpoint(v.Value)
	case "OTEL_EXPORTER_OTLP_PROTOCOL":
		if v.Value == "grpc" || v.Value == "http/protobuf" {
			return nil
		}
	case "OTEL_METRIC_EXPORT_INTERVAL":
		milliseconds, err := strconv.ParseInt(v.Value, 10, 64)
		if err == nil && milliseconds > 0 {
			return nil
		}
	}
	return errors.New("invalid development OTLP setting")
}

func validateDevelopmentOTLPEndpoint(value string) error {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("development OTLP endpoint must be a safe HTTP(S) base URL")
	}
	return nil
}

func developmentTelemetryKey(name any) bool {
	return name == "OTEL_EXPORTER_OTLP_ENDPOINT" || name == "OTEL_EXPORTER_OTLP_PROTOCOL" || name == "OTEL_METRIC_EXPORT_INTERVAL"
}

func (a *Adapter) projectDevelopmentTelemetry(containers []any) {
	for _, value := range containers {
		if c, ok := value.(map[string]any); ok && c["name"] == "runner" {
			a.projectTelemetryContainer(c)
		}
	}
}

// projectTelemetryContainer 保留模型 secret 引用和用户环境，只替换平台拥有的三个 OTLP 字段。
func (a *Adapter) projectTelemetryContainer(container map[string]any) {
	env, _ := container["env"].([]any)
	result := make([]any, 0, len(env)+len(a.developmentTelemetryEnv))
	for _, value := range env {
		if entry, ok := value.(map[string]any); !ok || !developmentTelemetryKey(entry["name"]) {
			result = append(result, value)
		}
	}
	for _, value := range a.developmentTelemetryEnv {
		result = append(result, map[string]any{"name": value.Name, "value": value.Value})
	}
	if len(result) > 0 || len(env) > 0 {
		container["env"] = result
	}
}

func (a *Adapter) developmentTelemetryMatches(containers []map[string]any) bool {
	for _, c := range containers {
		if c["name"] != "runner" {
			continue
		}
		var current []any
		env, _ := c["env"].([]any)
		for _, v := range env {
			if e, ok := v.(map[string]any); ok && developmentTelemetryKey(e["name"]) {
				current = append(current, e)
			}
		}
		var expected []any
		for _, v := range a.developmentTelemetryEnv {
			expected = append(expected, map[string]any{"name": v.Name, "value": v.Value})
		}
		return reflect.DeepEqual(current, expected)
	}
	return false
}

func expectedDaemonSecretEnv(secretName string) map[string]any {
	return map[string]any{
		"name": sandboxtoken.DaemonTokenEnv,
		"valueFrom": map[string]any{
			"secretKeyRef": map[string]any{
				"name": secretName,
				"key":  sandboxtoken.DaemonTokenEnv,
			},
		},
	}
}

func (a *Adapter) projectDaemonAuthContainer(container map[string]any, secretName string) {
	if len(a.developmentDaemonTokenKey) < 32 || secretName == "" {
		return
	}
	env, _ := container["env"].([]any)
	result := make([]any, 0, len(env)+1)
	for _, value := range env {
		if entry, ok := value.(map[string]any); !ok || entry["name"] != sandboxtoken.DaemonTokenEnv {
			result = append(result, value)
		}
	}
	result = append(result, expectedDaemonSecretEnv(secretName))
	container["env"] = result
}

func (a *Adapter) developmentDaemonAuthMatches(containers []map[string]any, secretName string) bool {
	if len(a.developmentDaemonTokenKey) < 32 || secretName == "" {
		return true
	}
	expected := []any{expectedDaemonSecretEnv(secretName)}
	for _, c := range containers {
		if c["name"] != "runner" {
			continue
		}
		var current []any
		env, _ := c["env"].([]any)
		for _, v := range env {
			if e, ok := v.(map[string]any); ok && e["name"] == sandboxtoken.DaemonTokenEnv {
				current = append(current, e)
			}
		}
		return reflect.DeepEqual(current, expected)
	}
	return false
}

// developmentRuntimeState 将遥测配置与 Daemon Bearer Secret 引用纳入镜像升级的完整目标判定。
// 缺失 OTLP 字段或 Daemon Bearer 引用的 target 镜像不能当作已完成；只有授权的 source 才会进入原子 CAS。
func (a *Adapter) developmentRuntimeState(resource sandboxRead, from sandbox.DevelopmentRuntimeImages, image string) (string, []map[string]any, []map[string]any) {
	secretName := resource.Metadata.Name
	matches := a.developmentTelemetryMatches(resource.Spec.PodTemplate.Spec.Containers) &&
		a.developmentDaemonAuthMatches(resource.Spec.PodTemplate.Spec.Containers, secretName)
	state, containers, inits := runtimeImageState(resource, from, image)
	if state == "target" && !matches {
		state = "mixed"
	}
	for _, c := range containers {
		if c["name"] == "runner" {
			a.projectTelemetryContainer(c)
			a.projectDaemonAuthContainer(c, secretName)
		}
	}
	return state, containers, inits
}

func (a *Adapter) developmentRuntimeFence(image string) string {
	base := imageFence(image)
	if len(a.developmentTelemetryEnv) > 0 {
		env, _ := json.Marshal(a.developmentTelemetryEnv)
		base = imageFence(base + "\notlp=" + string(env))
	}
	if len(a.developmentDaemonTokenKey) >= 32 {
		base = imageFence(base + "\ndaemon-auth=" + sandboxtoken.DaemonTokenEnv)
	}
	return base
}
