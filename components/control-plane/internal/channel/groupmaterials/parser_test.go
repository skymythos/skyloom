package groupmaterials

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func officeFixture(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var body bytes.Buffer
	z := zip.NewWriter(&body)
	for name, text := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes()
}

func wordFixture(t *testing.T) []byte {
	return officeFixture(t, map[string]string{"word/document.xml": `<document><body><p><r><t>Plan A</t></r><r><tab/><t>1200 USD</t></r></p><p><r><t>Plan B</t><br/><t>1800 USD</t></r></p></body></document>`})
}
func excelFixture(t *testing.T) []byte {
	return officeFixture(t, map[string]string{
		"xl/workbook.xml":            `<workbook><sheets><sheet name="报价" id="s1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="s1" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       `<sst><si><r><t>Plan </t></r><r><t>A</t></r></si></sst>`,
		"xl/worksheets/sheet1.xml":   `<worksheet><sheetData><row><c r="A1" t="s"><v>0</v></c><c r="B1" s="1"><f>2*600</f><v>1200</v></c><c r="C1" t="inlineStr"><is><t>USD</t></is></c></row></sheetData></worksheet>`,
	})
}

func TestOfficeMaterialKeepsRealParagraphAndCellEvidence(t *testing.T) {
	for _, tc := range []struct {
		name             string
		body             []byte
		locations, texts []string
	}{{"plans.docx", wordFixture(t), []string{"Word 段落 1", "Word 段落 2"}, []string{"Plan A\t1200 USD", "Plan B\n1800 USD"}}, {"price.xlsx", excelFixture(t), []string{"报价!A1", "报价!B1", "报价!C1"}, []string{"Plan A", "缓存值=1200", "USD"}}} {
		t.Run(tc.name, func(t *testing.T) {
			m := Parser{}.Parse(t.Context(), gc.Material{Attachment: gc.Attachment{Name: tc.name, Kind: "file"}}, tc.body)
			if m.State != "ready" || len(m.Sections) != len(tc.locations) {
				t.Fatalf("%+v", m)
			}
			for i, part := range m.Sections {
				if part.Location != tc.locations[i] || !strings.Contains(part.Text, tc.texts[i]) {
					t.Fatalf("%+v", part)
				}
			}
		})
	}
}

func TestPDFAndImageUseActualParsers(t *testing.T) {
	for _, tool := range []string{"pdfinfo", "pdftotext", "pdftoppm", "tesseract"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("parser dependency missing: " + tool)
		}
	}
	for _, tc := range []struct{ name, kind, state, text string }{{"plans.pdf", "file", "ready", "Plan A costs 1200 USD"}, {"invoice.png", "image", "partial", "1200"}, {"invoice.jpg", "file", "partial", "1200"}, {"invoice.webp", "image", "partial", "1200"}, {"scan.pdf", "file", "partial", "1200"}} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := os.ReadFile("testdata/" + tc.name)
			if err != nil {
				t.Fatal(err)
			}
			m := Parser{OCRLanguages: "eng"}.Parse(t.Context(), gc.Material{Attachment: gc.Attachment{Name: tc.name, Kind: tc.kind}}, body)
			if m.State != tc.state || len(m.Sections) == 0 || !strings.Contains(m.Sections[0].Text, tc.text) {
				t.Fatalf("%+v", m)
			}
			if tc.name == "plans.pdf" && (len(m.Sections) != 2 || m.Sections[1].Location != "PDF 第 2 页") {
				t.Fatalf("%+v", m)
			}
		})
	}
}

func TestParserLimitsAndUnavailableNeverInventContent(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		body       []byte
		code       string
	}{{"large.pdf", "file", make([]byte, MaxFileBytes+1), "size_limit"}, {"bad.docx", "file", []byte("bad"), "unsupported_or_invalid_file"}, {"bad.xlsx", "file", []byte("bad"), "unsupported_or_invalid_file"}, {"picture.png", "image", []byte("not-image"), "parse_limit"}, {"archive.zip", "file", []byte("PK"), "unsupported_or_invalid_file"}, {"empty.docx", "file", officeFixture(t, map[string]string{"word/document.xml": "<document/>"}), "no_readable_content"}} {
		m := Parser{}.Parse(t.Context(), gc.Material{Attachment: gc.Attachment{Name: tc.name, Kind: tc.kind}}, tc.body)
		if m.State != "failed" || m.FailureCode != tc.code || len(m.Sections) != 0 {
			t.Fatalf("%s: %+v", tc.name, m)
		}
	}
	t.Setenv("PATH", t.TempDir())
	m := Parser{}.Parse(t.Context(), gc.Material{Attachment: gc.Attachment{Name: "doc.pdf", Kind: "file"}}, []byte("%PDF-1.4"))
	if m.FailureCode != "parser_unavailable" {
		t.Fatalf("%+v", m)
	}
}

func TestOfficeExpansionExternalRelationsAndMissingCachedValue(t *testing.T) {
	_, _, err := word(officeFixture(t, map[string]string{"word/document.xml": strings.Repeat("x", 9<<20)}))
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("%v", err)
	}
	parts, partial, err := word(officeFixture(t, map[string]string{"word/document.xml": "<document><p><t>text</t></p></document>", "word/media/image.png": "image"}))
	if err != nil || !partial || len(parts) != 1 {
		t.Fatalf("%v %v %v", parts, partial, err)
	}
	_, _, err = excel(officeFixture(t, map[string]string{"xl/workbook.xml": `<workbook><sheets><sheet name="s" id="s1"/></sheets></workbook>`, "xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="s1" Target="https://private.invalid" TargetMode="External"/></Relationships>`}))
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("%v", err)
	}
	text, err := cellText(sheetCell{Formula: "external()"}, nil)
	if err != nil || !strings.Contains(text, "缓存值=（未重算）") {
		t.Fatalf("%q %v", text, err)
	}
	if _, err = cellText(sheetCell{Type: "s", Value: "5"}, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, _, err = wordParagraphs([]byte("<document><p>")); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, _, err = readCells([]byte("<worksheet><c>"), "sheet", nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestOutputAndCommandBudgets(t *testing.T) {
	parts, partial, err := boundedSections([]gc.MaterialSection{{Location: "1", Text: "ok"}, {Location: "2", Text: strings.Repeat("x", MaxTextBytes)}})
	if err != nil || !partial || len(parts) != 1 {
		t.Fatalf("%+v %v %v", parts, partial, err)
	}
	var b boundedOutput
	if _, err = b.Write(make([]byte, 1<<20+1)); !errors.Is(err, ErrLimit) {
		t.Fatal(err)
	}
	if _, err = command(t.Context(), "sh", "/tmp/input"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err = parserCommand(t.Context(), "pdfinfo", ""); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = pdfPages("Pages: 41\n"); !errors.Is(err, ErrLimit) {
		t.Fatal(err)
	}
	if _, err = pdfPages("Encrypted: yes\n"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = command(ctx, "pdfinfo", "/tmp/missing"); err == nil {
		t.Fatal("cancelled command succeeded")
	}
}

func TestFailureLabelsAndWebPBoundary(t *testing.T) {
	if FailureLabel("source_unavailable") != "原消息附件无权限或已不可用" || FailureLabel("unknown") == "" {
		t.Fatal("missing user explanation")
	}
	if _, err := webpForOCR([]byte("bad")); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if runtimePath("input", gc.Material{Attachment: gc.Attachment{ID: "id", Name: "unsafe.exe"}}) != "inputs/group-materials/input/id.bin" {
		t.Fatal("unexpected runtime extension")
	}
}

func TestMissingLegacyToolsAndScanBudgetAreExplicitGaps(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, name := range []string{"old.doc", "old.xls"} {
		m := Parser{}.Parse(t.Context(), gc.Material{Attachment: gc.Attachment{Name: name, Kind: "file"}}, []byte("legacy-file"))
		if m.State != "failed" || m.FailureCode != "parser_unavailable" || len(m.Sections) != 0 {
			t.Fatalf("invented legacy analysis: %+v", m)
		}
	}
	// 6 页的前 5 页有真实文本，第 6 页扫描内容超出本期 OCR 范围。
	parts, partial, err := Parser{}.pdfTextPages(t.Context(), "/tmp/input", []string{"one", "two", "three", "four", "five", ""}, 6)
	if err != nil || !partial || len(parts) != 5 {
		t.Fatalf("%v %v %v", parts, partial, err)
	}
	if _, partial, err = (Parser{}).pdfTextPages(t.Context(), "/tmp/input", []string{""}, 1); err != nil || !partial {
		t.Fatal("missing OCR dependency hidden", err)
	}
}

func TestCancelledValidPDFRemainsRetryable(t *testing.T) {
	body, err := os.ReadFile("testdata/plans.pdf")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	m, err := (Parser{}).ParseResult(ctx, gc.Material{Attachment: gc.Attachment{Name: "plans.pdf", Kind: "file"}}, body)
	if !errors.Is(err, context.Canceled) || m.FailureCode == "unsupported_or_invalid_file" {
		t.Fatalf("cancellation treated as corrupt file: %+v %v", m, err)
	}
}
