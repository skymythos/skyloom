package trackerconnector_test

import (
	"encoding/json"
	"testing"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
)

// adfDocument 把 JSON 字符串解码为 trackerconnector.ADFToMarkdown 的输入形态。
func adfDocument(t *testing.T, raw string) any {
	t.Helper()
	var document any
	if err := json.Unmarshal([]byte(raw), &document); err != nil {
		t.Fatal(err)
	}
	return document
}

// TestADFToMarkdownBlocks 覆盖块级结构：段落、标题、列表、代码块、引用与分隔线。
func TestADFToMarkdownBlocks(t *testing.T) {
	cases := map[string]struct{ document, want string }{
		"paragraph":    {`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hello world"}]}]}`, "Hello world"},
		"heading":      {`{"type":"doc","content":[{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Title"}]}]}`, "## Title"},
		"bullet list":  {`{"type":"doc","content":[{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"one"}]}]},{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"two"}]}]}]}]}`, "- one\n- two"},
		"ordered list": {`{"type":"doc","content":[{"type":"orderedList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"one"}]}]},{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"two"}]}]}]}]}`, "1. one\n2. two"},
		"nested list":  {`{"type":"doc","content":[{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"parent"}]},{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"child"}]}]}]}]}]}]}`, "- parent\n  - child"},
		"code block":   {`{"type":"doc","content":[{"type":"codeBlock","attrs":{"language":"go"},"content":[{"type":"text","text":"fmt.Println()"}]}]}`, "```go\nfmt.Println()\n```"},
		"blockquote":   {`{"type":"doc","content":[{"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","text":"quoted"}]}]}]}`, "> quoted"},
		"rule":         {`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"a"}]},{"type":"rule"},{"type":"paragraph","content":[{"type":"text","text":"b"}]}]}`, "a\n\n---\n\nb"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := trackerconnector.ADFToMarkdown(adfDocument(t, tc.document)); got != tc.want {
				t.Fatalf("trackerconnector.ADFToMarkdown() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestADFToMarkdownMarksAndUnknownNodes 覆盖行内 marks、链接、mention、硬换行与
// 未知节点递归：未知结构不能丢文本，危险链接被降级为纯文本。
func TestADFToMarkdownMarksAndUnknownNodes(t *testing.T) {
	cases := map[string]struct{ document, want string }{
		"bold":             {`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"bold","marks":[{"type":"strong"}]}]}]}`, "**bold**"},
		"italic":           {`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"em","marks":[{"type":"em"}]}]}]}`, "*em*"},
		"code":             {`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"code"}]}]}]}`, "`x`"},
		"link":             {`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"site","marks":[{"type":"link","attrs":{"href":"https://example.com"}}]}]}]}`, "[site](https://example.com)"},
		"unsafe link":      {`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"click","marks":[{"type":"link","attrs":{"href":"javascript:alert(1)"}},{"type":"strong"}]}]}]}`, "**click**"},
		"mention":          {`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"mention","attrs":{"id":"acc-1","text":"@Alice"}}]}]}`, "@Alice"},
		"mention fallback": {`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"mention","attrs":{"id":"acc-1"}}]}]}`, "@acc-1"},
		"hard break":       {`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"a"},{"type":"hardBreak"},{"type":"text","text":"b"}]}]}`, "a\nb"},
		"unknown node":     {`{"type":"doc","content":[{"type":"extension","content":[{"type":"paragraph","content":[{"type":"text","text":"kept"}]}]}]}`, "kept"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := trackerconnector.ADFToMarkdown(adfDocument(t, tc.document)); got != tc.want {
				t.Fatalf("trackerconnector.ADFToMarkdown() = %q, want %q", got, tc.want)
			}
		})
	}
	if trackerconnector.ADFToMarkdown(nil) != "" {
		t.Fatalf("nil document = %q", trackerconnector.ADFToMarkdown(nil))
	}
}
