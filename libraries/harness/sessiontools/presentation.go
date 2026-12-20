// Package sessiontools 提供会话 MCP 工具的纯逻辑与共享协议。
package sessiontools

import (
	"encoding/json"
	"regexp"
	"strings"
)

const (
	// PresentationToolName 是只读展示工具的稳定协议名称。
	PresentationToolName = "skymythos_ui_present__v1"
	// PresentationDescription 描述只读展示工具的输入约束。
	PresentationDescription = "Present a read-only Fusion UI. Pass a fusion.ui/1 envelope with catalogVersion=fusion.console/1 and spec.root. Supported read-only subset of fusion.console/1: Stack, Row, Summary, Metric. Metric props: label (required string), value (required number or string), optional unit and tone (neutral/positive/warning/negative). Summary props require title and text; Stack/Row props optional gap (none/small/medium/large), Stack direction (row/column). Every component node requires a stable semantic key starting with a letter, using letters, digits, dot, underscore, colon or hyphen (max 128); never use indices or hashes, and use unique keys among siblings. Nodes use component, key, optional props/children. Host assigns identity; do not supply id/source/revision. No callbacks or external resource fetching."
	// PresentationInputSchema 是展示工具的 JSON Schema。
	PresentationInputSchema = `{"type":"object","required":["schemaVersion","catalogVersion","spec"],"properties":{"schemaVersion":{"const":"fusion.ui/1"},"catalogVersion":{"const":"fusion.console/1"},"spec":{"type":"object"}}}`
	// PresentationOutputSchema 是展示工具的输出 JSON Schema。
	PresentationOutputSchema = `{"type":"object"}`
)

var presentationKeyPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._:-]{0,127}$`)
var presentationHashPattern = regexp.MustCompile(`(?i)^[0-9a-f]{16,}$`)

// ValidatePresentation 验证只读 UI envelope 并剥离可信路由字段；非法或超限输入返回 false。
func ValidatePresentation(raw json.RawMessage) (json.RawMessage, bool) {
	var envelope map[string]any
	if len(raw) > 64<<10 || json.Unmarshal(raw, &envelope) != nil {
		return nil, false
	}
	delete(envelope, "workspaceId") // RuntimeTool 的可信路由字段不属于展示协议。
	if !validPresentationEnvelope(envelope) {
		return nil, false
	}
	spec, ok := envelope["spec"].(map[string]any)
	if !ok || len(spec) != 1 {
		return nil, false
	}
	count := 0
	if !validPresentationNode(spec["root"], 0, &count) {
		return nil, false
	}
	result, err := json.Marshal(envelope)
	return result, err == nil && len(result) <= 64<<10
}

func validPresentationEnvelope(envelope map[string]any) bool {
	for key := range envelope {
		if !validEnvelopeKey(key) {
			return false
		}
	}
	if envelope["schemaVersion"] != "fusion.ui/1" || envelope["catalogVersion"] != "fusion.console/1" {
		return false
	}
	if summary, ok := envelope["summary"]; ok {
		s, valid := summary.(string)
		if !valid || len(s) > 4096 {
			return false
		}
	}
	return true
}

func validEnvelopeKey(key string) bool {
	return key == "schemaVersion" || key == "catalogVersion" || key == "spec" || key == "summary"
}

func validPresentationNode(value any, depth int, count *int) bool {
	return validPresentationNodeWithKeys(value, depth, count, map[string]bool{})
}

func validPresentationNodeWithKeys(value any, depth int, count *int, siblings map[string]bool) bool {
	*count++
	if *count > 256 || depth > 12 {
		return false
	}
	if text, ok := value.(string); ok {
		return len(text) <= 32<<10
	}
	if list, ok := value.([]any); ok {
		for _, v := range list {
			if !validPresentationNodeWithKeys(v, depth, count, siblings) {
				return false
			}
		}
		return true
	}
	return validPresentationObject(value, depth, count, siblings)
}

func validPresentationObject(value any, depth int, count *int, siblings map[string]bool) bool {
	item, ok := value.(map[string]any)
	if !ok || !validPresentationItem(item) {
		return false
	}
	key := item["key"].(string)
	if siblings[key] {
		return false
	}
	siblings[key] = true
	if child, exists := item["children"]; exists {
		return validPresentationNode(child, depth+1, count)
	}
	return true
}

func validPresentationItem(item map[string]any) bool {
	for key := range item {
		if !validItemKey(key) {
			return false
		}
	}
	component, _ := item["component"].(string)
	allowed := map[string]map[string]bool{"Stack": {"direction": true, "gap": true}, "Row": {"gap": true}, "Summary": {"title": true, "text": true}, "Metric": {"label": true, "value": true, "unit": true, "tone": true}}
	fields, ok := allowed[component]
	if !ok {
		return false
	}
	props := map[string]any{}
	if v, exists := item["props"]; exists {
		props, ok = v.(map[string]any)
		if !ok {
			return false
		}
	}
	return validPresentationProps(component, props, fields) && validPresentationComponent(component, props) && validPresentationKey(item)
}

func validPresentationComponent(component string, props map[string]any) bool {
	if component == "Metric" {
		return validPresentationMetric(props)
	}
	if component == "Summary" {
		return validPresentationSummary(props)
	}
	return true
}

func validItemKey(key string) bool {
	return key == "component" || key == "key" || key == "props" || key == "children"
}

func validPresentationKey(item map[string]any) bool {
	s, ok := item["key"].(string)
	return ok && presentationKeyPattern.MatchString(s) && !presentationHashPattern.MatchString(s)
}

func validPresentationProps(component string, props map[string]any, fields map[string]bool) bool {
	for key, v := range props {
		if !fields[key] || !validPresentationProp(component, key, v) {
			return false
		}
	}
	return true
}

func validPresentationProp(component, key string, value any) bool {
	if component == "Metric" && key == "value" {
		if n, ok := value.(float64); ok {
			return n >= -1e15 && n <= 1e15
		}
	}
	s, ok := value.(string)
	return ok && len(s) <= 32<<10 && !strings.ContainsRune(s, 0) && validPresentationEnum(key, s)
}

func validPresentationEnum(key, value string) bool {
	if key == "direction" {
		return value == "row" || value == "column"
	}
	if key == "gap" {
		return value == "none" || value == "small" || value == "medium" || value == "large"
	}
	return true
}

func validPresentationMetric(props map[string]any) bool {
	label, ok := props["label"].(string)
	if !ok || label == "" || len(label) > 1024 || !validMetricValue(props["value"]) {
		return false
	}
	if unit, ok := props["unit"].(string); ok && len(unit) > 64 {
		return false
	}
	if tone, exists := props["tone"]; exists && !validMetricTone(tone) {
		return false
	}
	return true
}

func validMetricValue(value any) bool {
	switch value := value.(type) {
	case string:
		return value != "" && len(value) <= 2048
	case float64:
		return true
	default:
		return false
	}
}

func validMetricTone(tone any) bool {
	return tone == "neutral" || tone == "positive" || tone == "warning" || tone == "negative"
}

func validPresentationSummary(props map[string]any) bool {
	title, t := props["title"].(string)
	text, b := props["text"].(string)
	return t && b && title != "" && text != "" && len(title) <= 2048
}
