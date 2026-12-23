package application

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestMemoryCorrectionConfirmationIdentifiesRecordAndNewContent(t *testing.T) {
	t.Parallel()
	summary := assistantOperationSummary("", nil, json.RawMessage(`{"id":"memory-a","category":"preference","title":"汇报语言","content":"海榆项目改用德语","expectedRevision":7}`))
	for _, want := range []string{"memory-a", "海榆项目改用德语", "expectedRevision: 7"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("unreviewable correction: %s", summary)
		}
	}
	if assistantSummaryField("apiToken") || assistantSummaryField("password") {
		t.Fatal("secret fields became confirmation details")
	}
}

func TestConfirmationWithoutCatalogSummaryStillNamesOperation(t *testing.T) {
	t.Parallel()
	f := newNativeToolsFixture(t)
	prepared, err := f.operations.PrepareAssistantOperation(context.Background(), f.principal.SubjectID, "personalInstructionsSave", nil, json.RawMessage(`{"enabled":true,"text":"brief","expectedRevision":0}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prepared.Summary, "personalInstructionsSave") {
		t.Fatalf("unnamed confirmation: %q", prepared.Summary)
	}
}
