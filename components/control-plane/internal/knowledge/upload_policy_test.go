package knowledge_test

import (
	"testing"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

func TestKnowledgeUploadPolicyAllowsDocumentsAndImagesOnly(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		fileName    string
		contentType string
		want        bool
	}{
		{name: "pdf", fileName: "guide.pdf", contentType: "application/pdf", want: true},
		{name: "markdown", fileName: "runbook.MD", contentType: "text/markdown; charset=utf-8", want: true},
		{name: "image", fileName: "diagram.png", contentType: "image/png", want: true},
		{name: "unsupported spreadsheet", fileName: "sheet.xlsx", contentType: "application/octet-stream", want: false},
		{name: "webp image", fileName: "diagram.webp", contentType: "image/webp", want: true},
		{name: "infer mime from extension", fileName: "notes.txt", contentType: "", want: true},
		{name: "normalize generic mime", fileName: "notes.txt", contentType: "application/octet-stream", want: true},
		{name: "reject extension mime mismatch", fileName: "notes.txt", contentType: "image/png", want: false},
		{name: "audio extension", fileName: "meeting.mp3", contentType: "audio/mpeg", want: false},
		{name: "video extension", fileName: "demo.mp4", contentType: "video/mp4", want: false},
		{name: "spoofed audio mime", fileName: "meeting.txt", contentType: "audio/mpeg", want: false},
		{name: "unsupported archive", fileName: "documents.zip", contentType: "application/zip", want: false},
		{name: "malformed mime", fileName: "guide.pdf", contentType: "not a mime", want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := knowledge.KnowledgeUploadTypeAllowed(test.fileName, test.contentType); got != test.want {
				t.Fatalf("knowledge.KnowledgeUploadTypeAllowed(%q, %q) = %t, want %t", test.fileName, test.contentType, got, test.want)
			}
		})
	}
}

func TestNormalizeKnowledgeUploadTypeProducesLightRAGSupportedMIME(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		fileName, contentType, want string
	}{
		{fileName: "notes.txt", want: "text/plain"},
		{fileName: "runbook.md", contentType: "application/octet-stream", want: "text/markdown"},
		{fileName: "scan.JPG", contentType: "image/jpeg", want: "image/jpeg"},
		{fileName: "guide.pdf", contentType: "application/pdf; version=1.7", want: "application/pdf"},
	} {
		got, ok := knowledge.NormalizeKnowledgeUploadType(test.fileName, test.contentType)
		if !ok || got != test.want {
			t.Fatalf("knowledge.NormalizeKnowledgeUploadType(%q, %q) = %q, %t; want %q, true", test.fileName, test.contentType, got, ok, test.want)
		}
	}
}
