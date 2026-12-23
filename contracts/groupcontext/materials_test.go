package groupcontext

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestMaterialSummaryKeepsCoverageAndRemovesPrivateExecutionData(t *testing.T) {
	v := MaterialInput{ID: "input", Digest: "digest", Materials: []Material{
		{Attachment: Attachment{ID: "pdf", MessageID: "om-pdf", Name: "方案.pdf", ResourceKey: "private-resource"}, State: "ready", RuntimePath: "inputs/private.pdf"},
		{Attachment: Attachment{ID: "image", MessageID: "om-image", Name: "截图.png"}, State: "partial", FailureCode: "content_partially_extracted"},
		{Attachment: Attachment{ID: "invalid", MessageID: "om-invalid", Name: "报价.xlsx"}, State: "failed", FailureCode: "source_unavailable"},
	}}
	for i := range 100 {
		v.Materials[0].Sections = append(v.Materials[0].Sections, MaterialSection{Location: fmt.Sprintf("PDF 第 %d 页", i+1), Text: "private text"})
	}
	s := v.Summary()
	if s.Total != 3 || s.Ready != 1 || s.Partial != 1 || s.Failed != 1 || s.Sources[0].SectionCount != 100 || len(s.Sources[0].Locations) != 64 {
		t.Fatalf("%+v", s)
	}
	raw, _ := json.Marshal(s)
	for _, value := range []string{"private-resource", "private text", "inputs/private.pdf", "resourceKey", "runtimePath"} {
		if strings.Contains(string(raw), value) {
			t.Fatalf("leaked %s", value)
		}
	}
}

func TestSnapshotDigestIncludesAttachmentIdentityWithoutChangingLegacyJSON(t *testing.T) {
	s := Snapshot{SnapshotID: "s", GroupChatID: "g", Messages: []Event{{MessageID: "message", Text: "text"}}}
	before := SnapshotDigest(s)
	raw, _ := json.Marshal(s)
	if strings.Contains(string(raw), "attachments") {
		t.Fatal("legacy JSON changed")
	}
	s.Messages[0].Attachments = []Attachment{{ID: "attachment", MessageID: "om-original", ResourceKey: "file-key", Name: "plan.docx", Kind: "file"}}
	if before == SnapshotDigest(s) {
		t.Fatal("attachment excluded from admitted input")
	}
	prior := SnapshotDigest(s)
	s.Messages[0].Attachments[0].ResourceKey = "other"
	if prior == SnapshotDigest(s) {
		t.Fatal("resource identity could change after ACK")
	}
}
