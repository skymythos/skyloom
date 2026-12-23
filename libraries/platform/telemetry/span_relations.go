package observability

import (
	"encoding/json"
	"fmt"
	"strings"
)

// decodeSpanRelations 读取 Greptime 原生 JSON 列；缺列与已采集但为空分别返回 nil 和空数组。
// 列格式遵循 Greptime servers/src/otlp/trace/span.rs，正文和任意异常文本不进入查询 DTO。
func decodeSpanRelations(rawEvents, rawLinks string) (*[]SpanEvent, *[]SpanLink, error) {
	var events *[]SpanEvent
	var links *[]SpanLink
	if presentJSON(rawEvents) {
		var stored []struct {
			Name       string                     `json:"name"`
			Time       string                     `json:"time"`
			Attributes map[string]json.RawMessage `json:"attributes"`
		}
		if err := json.Unmarshal([]byte(rawEvents), &stored); err != nil {
			return nil, nil, fmt.Errorf("events: %w", err)
		}
		values := make([]SpanEvent, 0, len(stored))
		for _, value := range stored {
			event := SpanEvent{Name: value.Name, Attributes: relationAttributes(value.Attributes)}
			if value.Time != "" {
				at, err := parseStoredTime(value.Time)
				if err != nil {
					return nil, nil, fmt.Errorf("event timestamp: %w", err)
				}
				event.Timestamp = &at
			}
			values = append(values, event)
		}
		events = &values
	}
	if presentJSON(rawLinks) {
		var stored []struct {
			TraceID    string                     `json:"trace_id"`
			SpanID     string                     `json:"span_id"`
			Attributes map[string]json.RawMessage `json:"attributes"`
		}
		if err := json.Unmarshal([]byte(rawLinks), &stored); err != nil {
			return nil, nil, fmt.Errorf("links: %w", err)
		}
		values := make([]SpanLink, 0, len(stored))
		for _, value := range stored {
			values = append(values, SpanLink{TraceID: value.TraceID, SpanID: value.SpanID, Attributes: relationAttributes(value.Attributes)})
		}
		links = &values
	}
	return events, links, nil
}

func presentJSON(value string) bool {
	return strings.TrimSpace(value) != "" && strings.TrimSpace(value) != "null"
}

func relationAttributes(raw map[string]json.RawMessage) map[string]string {
	result := map[string]string{}
	for key, value := range raw {
		allowed := key == "exception.type" || key == "exception.escaped" || key == "fusion.retry.attempt" || key == "fusion.retry.delay_ms" || key == "fusion.event.type" || key == "fusion.event.sequence"
		for _, attributeKey := range selectedAttributes {
			if key == attributeKey {
				allowed = true
				break
			}
		}
		if allowed {
			result[key] = rawString(value)
		}
	}
	return result
}
