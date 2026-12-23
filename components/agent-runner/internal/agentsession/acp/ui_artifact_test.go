package acpbot

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCompleteUIArtifact(t *testing.T) {
	text := `{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"text":"secret"}}`
	result := completeUIArtifact(text, []string{"secret"})
	if !json.Valid(result) || strings.Contains(string(result), "secret") || !strings.Contains(string(result), "catalogVersion") {
		t.Fatalf("invalid redacted artifact: %s", result)
	}
	for _, invalid := range []string{"```json\n" + text + "\n```", `{"schemaVersion":"other"}`, text + strings.Repeat(" ", toolDisplayLimit)} {
		if completeUIArtifact(invalid, nil) != nil {
			t.Fatal("accepted non-explicit or oversized artifact")
		}
	}
}
