package connevent

import (
	"encoding/json"
	"testing"
	"time"
)

// providerCatalog 返回指定 provider 的目录；不存在时让测试失败。
func providerCatalog(t *testing.T, provider string) ProviderCatalog {
	t.Helper()
	for _, catalog := range Catalog() {
		if catalog.Provider == provider {
			return catalog
		}
	}
	t.Fatalf("catalog for provider %q is missing", provider)
	return ProviderCatalog{}
}

// catalogFieldIndex 把目录展开成 type → 字段名集合，便于断言 Normalize 的 data 键
// 都被目录描述。
func catalogFieldIndex(t *testing.T, catalog ProviderCatalog) map[string]map[string]bool {
	t.Helper()
	fields := make(map[string]map[string]bool, len(catalog.Events))
	for _, event := range catalog.Events {
		names := make(map[string]bool, len(event.Fields))
		for _, field := range event.Fields {
			names[field.Name] = true
		}
		fields[event.Type] = names
	}
	return fields
}

// mustJSON 把测试 fixture 编码成请求 body；失败直接终止测试。
func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	return body
}

// mustParseTime 解析 fixture 中的 RFC3339 时间；空值或非法值让测试失败。
func mustParseTime(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("parse fixture time %q: %v", value, err)
	}
	return parsed.UTC()
}

// assertFlatData 断言归一化 data 只包含 string/number/boolean 叶子：触发器参数映射
// 只能沿 map 下钻，数组或嵌套对象不得作为中间节点。
func assertFlatData(t *testing.T, data map[string]any) {
	t.Helper()
	for key, value := range data {
		switch value.(type) {
		case string, bool, int, int64, float64:
		default:
			t.Fatalf("data[%q] has non-leaf type %T", key, value)
		}
	}
}
