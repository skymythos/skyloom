package sandboxdiagnostics

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func TestSandboxDiagnosticReceiptBudgetIncludesJSONEscaping(t *testing.T) {
	t.Parallel()
	report := sandboxdiagnostic.Report{Text: strings.Repeat("\x00", 16000)}
	for range 24 {
		report.Evidence = append(report.Evidence, sandboxdiagnostic.Evidence{Source: strings.Repeat("\x00", 100), Text: strings.Repeat("\x01", 4000)})
	}
	for range 10 {
		report.Limitations = append(report.Limitations, strings.Repeat("\x02", 500))
	}
	report = BoundReport(report)
	receipt := struct {
		sandboxdiagnostic.Report
		Question string `json:"question"`
	}{report, strings.Repeat("\x03", 8000)}
	raw, err := json.Marshal(receipt)
	if err != nil || len(raw) > 120<<10 {
		t.Fatalf("receipt size=%d err=%v", len(raw), err)
	}
	joined := strings.Join(report.Limitations, " ")
	if !strings.Contains(joined, "裁剪") {
		t.Fatalf("missing truncation notice: %q", joined)
	}
	empty := PersistedReport(sandboxdiagnostic.Request{}, nil)
	if !strings.Contains(strings.Join(empty.Limitations, " "), "没有可用") {
		t.Fatal("missing evidence gap")
	}
}
