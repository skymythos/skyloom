package operation

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGeneratedCatalogCoversCurrentProductsAndRejectsProtocolRoutes(t *testing.T) {
	catalog, err := NewCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"personalInstructionsSave", "memoryDistillationSave", "chatProjectList", "taskList", "workspaceSettingsGet"} {
		raw, ok := catalog.Describe(id)
		if !ok || !strings.Contains(string(raw), `"operationId":"`+id+`"`) {
			t.Fatalf("missing %s: %s", id, raw)
		}
	}
	for _, id := range []string{"personalMemoryRecall", "knowledgeBaseSearch", "knowledgeBaseGraph", "marketplaceMcpPreview", "marketplaceMcpToolCatalog", "environmentConfigPreview", "capabilityResolve", "observabilityTaskContent", "observabilityTaskOverview", "observabilityTaskTrace", "observabilityTaskMetrics", "personalInstructionsGet"} {
		if !catalog.operations[id].definition.ReadOnly {
			t.Fatalf("verified read-only operation classified as mutation: %s", id)
		}
	}
	for _, id := range []string{"personalInstructionsSave", "memoryDistillationSave", "coworkWaitResolve", "employeeUpgradePreview", "marketplaceMcpToolPolicySave"} {
		if catalog.operations[id].definition.ReadOnly {
			t.Fatalf("write operation classified by name as read: %s", id)
		}
	}
	found := catalog.Search("memory-distillation", 5)
	if len(found) == 0 || len(found) > 5 {
		t.Fatalf("search=%#v", found)
	}
	if _, ok := catalog.Describe("http://169.254.169.254/latest/meta-data"); ok {
		t.Fatal("arbitrary URL accepted")
	}
	for _, definition := range catalog.operations {
		if strings.HasPrefix(definition.definition.Path, "/api/v1/voice") {
			t.Fatalf("retired voice operation remains discoverable: %s", definition.definition.OperationID)
		}
		if strings.Contains(definition.definition.Path, "callback") && definition.definition.Executable {
			t.Fatalf("Callback operation executable: %s", definition.definition.OperationID)
		}
	}
	_, _, _, err = catalog.Prepare("personalInstructionsSave", nil, json.RawMessage(`{"text":"x","enabled":true,"expectedRevision":0}`))
	if err != nil {
		t.Fatalf("real JSON request rejected: %v", err)
	}
	_, _, _, err = catalog.Prepare("personalInstructionsSave", nil, json.RawMessage(`{"text":"x","enabled":true,"expectedRevision":0,"userId":"other"}`))
	if err == nil {
		t.Fatal("unknown body field accepted")
	}
	_, _, _, err = catalog.Prepare("personalInstructionsGet", map[string]any{"headers": map[string]any{"Authorization": "other"}}, nil)
	if err == nil {
		t.Fatal("custom headers accepted")
	}
	_, _, _, err = catalog.Prepare("personalInstructionsGet", map[string]any{"url": "https://evil.test"}, nil)
	if err == nil {
		t.Fatal("URL override accepted")
	}
}

func TestCatalogSearchUsesCurrentProductNames(t *testing.T) {
	catalog, err := NewCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ query, prefix string }{
		{"Automations", "/api/v1/cowork"},
		{"SkyBot", "/api/v1/chat"},
		{"个人开发机", "/api/v1/development-environment"},
		{"Employees", "/api/v1/employees"},
		{"Knowledge", "/api/v1/knowledge"},
		{"Tasks", "/api/v1/task"},
	} {
		t.Run(test.query, func(t *testing.T) {
			results := catalog.Search(test.query, 20)
			found := false
			for _, result := range results {
				if strings.HasPrefix(result.Path, test.prefix) && result.Product != "" {
					found = true
				}
			}
			if !found {
				t.Fatalf("current product %q did not resolve to %s: %#v", test.query, test.prefix, results)
			}
		})
	}
}

func TestCatalogSearchFindsEmployeeMarketDefinitionLifecycle(t *testing.T) {
	catalog, err := NewCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"员工市场", "employee definition publish"} {
		t.Run(query, func(t *testing.T) {
			found := map[string]bool{}
			for _, result := range catalog.Search(query, 10) {
				found[result.OperationID] = true
			}
			for _, id := range []string{"marketplaceAssetList", "marketplaceAssetGet", "marketplaceAssetPublish"} {
				if !found[id] {
					t.Errorf("%q did not discover employee definition operation %s", query, id)
				}
			}
		})
	}
}
