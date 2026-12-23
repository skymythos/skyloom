package connevent

import (
	"strings"
	"testing"
)

// TestCatalogDescribesProviderEvents 校验静态事件目录的结构不变量：三个 provider
// 都在、type 唯一且带命名空间前缀、每条事件都有描述与非空字段。
func TestCatalogDescribesProviderEvents(t *testing.T) {
	catalog := Catalog()
	wantProviders := []string{githubName, linearName, jiraName}
	if len(catalog) != len(wantProviders) {
		t.Fatalf("catalog providers = %d, want %d", len(catalog), len(wantProviders))
	}
	for index, provider := range wantProviders {
		if catalog[index].Provider != provider {
			t.Fatalf("provider[%d] = %q, want %q", index, catalog[index].Provider, provider)
		}
		assertProviderCatalog(t, catalog[index])
	}
	assertGitHubEventFamilies(t, catalog[0])
}

// assertGitHubEventFamilies 断言 GitHub 的每个 family 至少有一个精确 type。
func assertGitHubEventFamilies(t *testing.T, catalog ProviderCatalog) {
	t.Helper()
	seen := make(map[string]bool, len(catalog.Events))
	for _, event := range catalog.Events {
		seen[event.Type] = true
	}
	for _, family := range githubEventFamilies {
		prefix := githubName + "." + family.event
		found := false
		for eventType := range seen {
			if eventType == prefix || strings.HasPrefix(eventType, prefix+".") {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("event family %q is missing from the catalog", family.event)
		}
	}
}

// assertProviderCatalog 校验单个 provider 的目录：类型唯一、type/字段形状合法。
func assertProviderCatalog(t *testing.T, catalog ProviderCatalog) {
	t.Helper()
	if len(catalog.Events) == 0 {
		t.Fatalf("%s catalog is empty", catalog.Provider)
	}
	seen := make(map[string]bool, len(catalog.Events))
	for _, event := range catalog.Events {
		if seen[event.Type] {
			t.Fatalf("duplicate event type %q", event.Type)
		}
		seen[event.Type] = true
		if len(event.Type) > MaxTypeBytes || !strings.HasPrefix(event.Type, catalog.Provider+".") {
			t.Fatalf("invalid event type %q", event.Type)
		}
		if event.Description == "" || len(event.Fields) == 0 {
			t.Fatalf("event %q lacks description or fields", event.Type)
		}
		names := map[string]bool{}
		for _, field := range event.Fields {
			if field.Name == "" || field.Description == "" || names[field.Name] {
				t.Fatalf("event %q has invalid field %#v", event.Type, field)
			}
			names[field.Name] = true
			switch field.Type {
			case "string", "number", "boolean":
			default:
				t.Fatalf("field %q has unknown type %q", field.Name, field.Type)
			}
		}
	}
}

// TestCatalogMatchesNormalizedData 断言事件目录与实际归一化结果一致：每个 fixture
// 归一化出的 type 必须可选，且 data 的每个键都能在目录字段里找到。反向不要求全部
// 字段出现，因为部分字段依赖 payload 内容（如 labels、assignee）。
func TestCatalogMatchesNormalizedData(t *testing.T) {
	assertGitHubCatalogData(t)
	assertLinearCatalogData(t)
	assertJiraCatalogData(t)
}

func assertGitHubCatalogData(t *testing.T) {
	t.Helper()
	fields := catalogFieldIndex(t, providerCatalog(t, githubName))
	provider := githubProvider{}
	for event, payload := range githubFixtures {
		body := []byte(payload)
		normalized, err := provider.Normalize(githubHeaders(event, "delivery-"+event, body), body)
		if err != nil {
			t.Fatalf("github %s: %v", event, err)
		}
		assertDataDescribed(t, fields, normalized)
	}
}

func assertLinearCatalogData(t *testing.T) {
	t.Helper()
	fields := catalogFieldIndex(t, providerCatalog(t, linearName))
	now := mustParseTime(t, "2026-10-27T00:00:00Z")
	fixServerNow(t, now)
	for wantType, fixture := range linearFixtures {
		body := mustJSON(t, fixture.payload)
		normalized, err := (linearProvider{}).Normalize(linearHeaders(fixture.resource, "delivery-"+wantType, now, linearTestSecret, body), body)
		if err != nil {
			t.Fatalf("linear %s: %v", wantType, err)
		}
		assertDataDescribed(t, fields, normalized)
	}
}

func assertJiraCatalogData(t *testing.T) {
	t.Helper()
	fields := catalogFieldIndex(t, providerCatalog(t, jiraName))
	now := mustParseTime(t, "2026-10-27T00:00:00Z")
	fixServerNow(t, now)
	for wantType, fixture := range jiraFixtures {
		body := mustJSON(t, fixture.payload)
		normalized, err := (jiraProvider{}).Normalize(jiraHeaders(wantType, jiraTestSecret, body), body)
		if err != nil {
			t.Fatalf("jira %s: %v", wantType, err)
		}
		assertDataDescribed(t, fields, normalized)
	}
}

// assertDataDescribed 校验归一化 type 在目录中，且 data 的键都被目录字段覆盖。
func assertDataDescribed(t *testing.T, fields map[string]map[string]bool, normalized Normalized) {
	t.Helper()
	names, ok := fields[normalized.Type]
	if !ok {
		t.Fatalf("normalized type %q is not in the catalog", normalized.Type)
	}
	assertFlatData(t, normalized.Data)
	for key := range normalized.Data {
		if !names[key] {
			t.Fatalf("data field %q is not described by the catalog for %q", key, normalized.Type)
		}
	}
}
