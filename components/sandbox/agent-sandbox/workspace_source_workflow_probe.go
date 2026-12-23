package agentsandbox

import "encoding/json"

// API只补齐探针默认值；exec能够启动新进程，持内容卷的容器一律拒绝。
func workflowSourceProbe(container map[string]any, value any) (map[string]any, bool) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, false
	}
	var probe map[string]any
	if json.Unmarshal(raw, &probe) != nil || probe == nil {
		return nil, false
	}
	if probe["exec"] != nil && workflowContainerHasContent(container) {
		return nil, false
	}
	for key, expected := range map[string]float64{"initialDelaySeconds": 0, "timeoutSeconds": 1, "periodSeconds": 10, "successThreshold": 1, "failureThreshold": 3} {
		if actual, ok := probe[key].(float64); ok && actual == expected {
			delete(probe, key)
		}
	}
	normalizeWorkflowHTTPProbe(probe)
	return probe, true
}

func workflowContainerHasContent(container map[string]any) bool {
	raw, err := json.Marshal(container["volumeMounts"])
	if err != nil {
		return true
	}
	var mounts []map[string]any
	if json.Unmarshal(raw, &mounts) != nil {
		return true
	}
	for _, mount := range mounts {
		if mount["name"] == "workspace" || mount["name"] == "runtime" || mount["name"] == "home" {
			return true
		}
	}
	return false
}

func normalizeWorkflowHTTPProbe(probe map[string]any) {
	if http, ok := probe["httpGet"].(map[string]any); ok {
		if http["scheme"] == "HTTP" {
			delete(http, "scheme")
		}
		if http["host"] == "" {
			delete(http, "host")
		}
	}
}
