package agentbotv1

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestContextUsageKeepsIndependentBreakdownSnapshot(t *testing.T) {
	meta := map[string]any{"fusion/context": map[string]any{
		"schemaVersion": 1, "status": "stale", "reason": "timeout", "estimated": true,
		"usageObservedAt": "2026-10-10T16:01:00Z", "observedAt": "2026-10-10T16:00:00Z", "usedTokens": 100,
		"segments": []ContextUsageSegment{{Category: "skills", Tokens: 30}, {Category: "mcp_tools", Tokens: 70}},
	}}
	usage := ContextUsageFromMeta(120, 200000, meta, time.Now())
	if !ValidContextUsage(usage) || usage.BreakdownStatus != "stale" || usage.BreakdownUsedTokens != 100 || !usage.BreakdownEstimated {
		t.Fatalf("旧分类被清除或重算：%+v", usage)
	}
	if usage.ObservedAt != "2026-10-10T16:01:00Z" || usage.BreakdownObservedAt != "2026-10-10T16:00:00Z" || usage.BreakdownReason != "timeout" {
		t.Fatalf("时点/失败原因丢失：%+v", usage)
	}
}

func TestContextUsageSerializationPreservesExactDetailFlag(t *testing.T) {
	usage := ContextUsageFromMeta(100, 1000, map[string]any{"fusion/context": map[string]any{
		"schemaVersion": 1, "estimated": false,
		"segments": []ContextUsageSegment{{Category: "skills", Tokens: 100}},
	}}, time.Now())
	encoded, err := json.Marshal(usage)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	if exact, present := fields["breakdownEstimated"]; !present || exact != false {
		t.Fatalf("exact flag omitted from API: %s", encoded)
	}
}

func TestContextUsageReadingPreservesLegacyAndExplicitEstimateFlags(t *testing.T) {
	for _, scenario := range []struct {
		flag string
		want bool
	}{
		{"", true}, {`,"breakdownEstimated":true`, true}, {`,"breakdownEstimated":false`, false},
	} {
		var usage ContextUsage
		data := `{"usedTokens":100,"capacityTokens":1000,"breakdown":[{"category":"skills","tokens":100}]` + scenario.flag + `}`
		if err := json.Unmarshal([]byte(data), &usage); err != nil {
			t.Fatal(err)
		}
		if usage.UsedTokens != 100 || usage.BreakdownEstimated != scenario.want || !ValidContextUsage(&usage) {
			t.Fatalf("estimate flag changed while reading: %+v", usage)
		}
	}
	var usage ContextUsage
	if err := json.Unmarshal([]byte(`{"usedTokens":100}`), &usage); err != nil || usage.BreakdownEstimated {
		t.Fatalf("absent details became estimated: %+v, %v", usage, err)
	}
	if err := json.Unmarshal([]byte(`{"breakdownEstimated":"invalid"}`), &usage); err == nil {
		t.Fatal("invalid estimate flag accepted")
	}
}

func TestContextUsageFromMetaPreservesTotalsOnMissingOrInvalidDetails(t *testing.T) {
	valid := []ContextUsageSegment{{Category: "other", Tokens: 100}}
	for _, scenario := range []struct {
		name           string
		meta           map[string]any
		status, reason string
	}{
		{"missing", nil, "unavailable", "not_reported"},
		{"unmarshalable", map[string]any{"fusion/context": make(chan int)}, "unavailable", "invalid"},
		{"wrong schema", contextMeta(2, valid), "unavailable", "invalid"},
		{"bad value", map[string]any{"fusion/context": "broken"}, "unavailable", "invalid"},
		{"empty", contextMeta(1, nil), "unavailable", "empty"},
		{"wrong sum", contextMeta(1, []ContextUsageSegment{{Category: "skills", Tokens: 99}}), "unavailable", "invalid"},
		{"legacy", contextMeta(1, valid), "available", ""},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			at := time.Date(2026, 10, 10, 16, 0, 0, 0, time.UTC)
			usage := ContextUsageFromMeta(100, 1000, scenario.meta, at)
			if usage.UsedTokens != 100 || usage.CapacityTokens != 1000 || usage.ObservedAt != at.Format(time.RFC3339Nano) || usage.BreakdownStatus != scenario.status || usage.BreakdownReason != scenario.reason {
				t.Fatalf("投影不一致：%+v", usage)
			}
			if scenario.status == "available" && (!reflect.DeepEqual(usage.Breakdown, valid) || !usage.BreakdownEstimated) {
				t.Fatalf("旧协议明细未标记估算：%+v", usage)
			}
		})
	}
}

func contextMeta(version int, segments []ContextUsageSegment) map[string]any {
	return map[string]any{"fusion/context": map[string]any{"schemaVersion": version, "segments": segments}}
}

func TestValidContextUsageRejectsInvalidStatesAndSegments(t *testing.T) {
	for _, usage := range []*ContextUsage{
		nil, {UsedTokens: -1}, {CapacityTokens: -1}, {UsedTokens: 100, BreakdownStatus: "unknown"},
		{UsedTokens: 100, BreakdownStatus: "available"}, {UsedTokens: 100, BreakdownStatus: "stale"},
		{UsedTokens: 100, BreakdownStatus: "available", BreakdownUsedTokens: 99, Breakdown: []ContextUsageSegment{{Category: "skills", Tokens: 99}}},
		{UsedTokens: 100, BreakdownStatus: "unavailable", Breakdown: []ContextUsageSegment{{Category: "skills", Tokens: 100}}},
		{UsedTokens: 100, Breakdown: []ContextUsageSegment{{Category: "unknown", Tokens: 100}}},
		{UsedTokens: 100, Breakdown: []ContextUsageSegment{{Category: "skills", Tokens: 50}, {Category: "skills", Tokens: 50}}},
		{UsedTokens: 100, Breakdown: []ContextUsageSegment{{Category: "skills", Tokens: 0}}},
		{UsedTokens: 100, Breakdown: []ContextUsageSegment{{Category: "skills", Tokens: 101}}},
		{UsedTokens: 100, Breakdown: make([]ContextUsageSegment, len(ContextUsageCategories)+1)},
	} {
		if ValidContextUsage(usage) {
			t.Fatalf("非法快照被接受：%+v", usage)
		}
	}
}

func TestContextMetadataNormalizesTimeAndDoesNotLeakUnknownReasons(t *testing.T) {
	meta := contextMeta(1, []ContextUsageSegment{{Category: "skills", Tokens: 100}})
	detail := meta["fusion/context"].(map[string]any)
	detail["reason"], detail["estimated"], detail["observedAt"] = "secret", false, "invalid"
	detail["usageObservedAt"] = "2026-10-11T00:00:00+08:00"
	at := time.Date(2026, 10, 10, 15, 0, 0, 0, time.UTC)
	usage := ContextUsageFromMeta(100, 1000, meta, at)
	if usage.BreakdownReason != "" || usage.BreakdownEstimated || usage.BreakdownObservedAt != at.Format(time.RFC3339Nano) || usage.ObservedAt != "2026-10-10T16:00:00Z" {
		t.Fatalf("元数据未归一：%+v", usage)
	}
}
