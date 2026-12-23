package workspaceagent_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

func TestPresentationValidation(t *testing.T) {
	good := `{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","workspaceId":"trusted","spec":{"root":{"component":"Summary","key":"summary","props":{"title":"结果","text":"完成"}}}}`
	result, ok := sessiontools.ValidatePresentation(json.RawMessage(good))
	if !ok || strings.Contains(string(result), "workspaceId") {
		t.Fatalf("invalid canonical result: %s", result)
	}
	for _, bad := range []string{strings.Replace(good, "fusion.console/1", "unknown", 1), strings.Replace(good, "Summary", "script", 1), strings.Replace(good, `"title":`, `"onclick":`, 1), strings.Replace(good, `"spec":`, `"source":{},"spec":`, 1)} {
		if _, ok := sessiontools.ValidatePresentation(json.RawMessage(bad)); ok {
			t.Fatal("accepted invalid presentation")
		}
	}
}

func TestPresentationMetricMatchesCatalog(t *testing.T) {
	raw := json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Metric","key":"metric","props":{"label":"评分","value":79,"unit":"分","tone":"positive"}}}}`)
	if _, ok := sessiontools.ValidatePresentation(raw); !ok {
		t.Fatal("valid Metric rejected")
	}
}

func TestPresentationRejectsSerializedExpansion(t *testing.T) {
	raw := json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"summary","props":{"title":"结果","text":"` + strings.Repeat("<>&", 9000) + `"}}}}`)
	if len(raw) >= 64<<10 {
		t.Fatal("fixture must fit input limit")
	}
	if _, ok := sessiontools.ValidatePresentation(raw); ok {
		t.Fatal("accepted escaped output exceeding persistence budget")
	}
}
