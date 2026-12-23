package skillbundle

import (
	"archive/zip"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCompileProducesDeterministicBundleAndExtractsIt(t *testing.T) {
	compiler := testCompiler(t, Limits{MaxEntries: 32, MaxFileBytes: 1 << 20, MaxTotalBytes: 2 << 20})
	png := []byte{0x89, 'P', 'N', 'G', 0x00, 0xff}
	files := []File{
		{Path: "references/", Mode: fs.ModeDir},
		{Path: "assets/logo.png", Content: png},
		{Path: "custom/empty", Mode: fs.ModeDir},
		{Path: "scripts/check.sh", Content: []byte("#!/bin/sh\nexit 0\n")},
		{Path: "manifest.yaml", Content: []byte("apiVersion: fusion.io/v1alpha1\nkind: Skill\n")},
		{Path: "fusion.yaml", Content: []byte("network: disabled\n")},
		{Path: "SKILL.md", Content: []byte("---\nname: release-auditor\ndescription: >-\n  Audit a release before\n  it reaches production.\nversion: 1.2.3\n---\n\n# Release auditor\n")},
	}

	first, err := compiler.Compile(files)
	if err != nil {
		t.Fatalf("Compile() error = %v, report = %+v", err, first.Report)
	}
	if !first.Report.Valid || first.Report.FileCount != 5 || first.Report.EntryCount != len(files) {
		t.Fatalf("report = %+v", first.Report)
	}
	if got, want := first.Metadata, (Metadata{Name: "release-auditor", Description: "Audit a release before it reaches production.", Version: "1.2.3"}); got != want {
		t.Fatalf("metadata = %#v, want %#v", got, want)
	}
	if len(first.Archive) == 0 || len(first.SHA256) != 64 || len(first.Files) != len(files) {
		t.Fatalf("result lacks immutable evidence: archive=%d sha=%q files=%d", len(first.Archive), first.SHA256, len(first.Files))
	}

	reversed := append([]File(nil), files...)
	for left, right := 0, len(reversed)-1; left < right; left, right = left+1, right-1 {
		reversed[left], reversed[right] = reversed[right], reversed[left]
	}
	second, err := compiler.Compile(reversed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Archive, second.Archive) || first.SHA256 != second.SHA256 {
		t.Fatal("Compile() is not deterministic across input order")
	}

	archiveFiles, err := compiler.FilesFromZIP(first.Archive)
	if err != nil {
		t.Fatal(err)
	}
	assertFile(t, archiveFiles, "assets/logo.png", 0o644, png)
	assertFile(t, archiveFiles, "scripts/check.sh", 0o755, []byte("#!/bin/sh\nexit 0\n"))
	assertDirectory(t, archiveFiles, "references/")
	assertDirectory(t, archiveFiles, "custom/empty/")

	destination := filepath.Join(t.TempDir(), "skill")
	report, err := compiler.Extract(first.Archive, destination)
	if err != nil {
		t.Fatalf("Extract() error = %v, report = %+v", err, report)
	}
	if !report.Valid || report.SHA256 != first.SHA256 || report.Metadata != first.Metadata {
		t.Fatalf("Extract() report = %+v", report)
	}
	if content, err := os.ReadFile(filepath.Join(destination, "assets", "logo.png")); err != nil || !bytes.Equal(content, png) {
		t.Fatalf("binary round trip = %x, %v", content, err)
	}
	if info, err := os.Stat(filepath.Join(destination, "scripts", "check.sh")); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("script mode = %v, %v", info, err)
	}
	if info, err := os.Stat(filepath.Join(destination, "SKILL.md")); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("SKILL.md mode = %v, %v", info, err)
	}
}

func TestCompileRejectsUnsafePathsDuplicatesAndFileTypes(t *testing.T) {
	compiler := testCompiler(t, DefaultLimits)
	base := validFiles()
	tests := []struct {
		name string
		file File
		code string
	}{
		{name: "traversal", file: File{Path: "../escape", Content: []byte("x")}, code: CodeUnsafePath},
		{name: "absolute", file: File{Path: "/escape", Content: []byte("x")}, code: CodeUnsafePath},
		{name: "backslash", file: File{Path: `references\escape`, Content: []byte("x")}, code: CodeUnsafePath},
		{name: "dot git", file: File{Path: ".git/config", Content: []byte("x")}, code: CodeUnsafePath},
		{name: "mac metadata directory", file: File{Path: "__MACOSX/._SKILL.md", Content: []byte("x")}, code: CodeUnsafePath},
		{name: "finder metadata", file: File{Path: ".DS_Store", Content: []byte("x")}, code: CodeUnsafePath},
		{name: "apple double", file: File{Path: "references/._topic.md", Content: []byte("x")}, code: CodeUnsafePath},
		{name: "symlink", file: File{Path: "link", Mode: fs.ModeSymlink, Content: []byte("SKILL.md")}, code: CodeForbiddenType},
		{name: "device", file: File{Path: "device", Mode: fs.ModeDevice, Content: []byte("x")}, code: CodeForbiddenType},
		{name: "named pipe", file: File{Path: "pipe", Mode: fs.ModeNamedPipe}, code: CodeForbiddenType},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := compiler.Compile(append(append([]File(nil), base...), test.file))
			if !errors.Is(err, ErrInvalidBundle) || !hasIssue(result.Report, test.code) {
				t.Fatalf("Compile() error = %v, report = %+v", err, result.Report)
			}
		})
	}

	t.Run("same path", func(t *testing.T) {
		result, err := compiler.Compile(append(validFiles(), File{Path: "SKILL.md", Content: []byte("other")}))
		if !errors.Is(err, ErrInvalidBundle) || !hasIssue(result.Report, CodeDuplicatePath) {
			t.Fatalf("Compile() error = %v, report = %+v", err, result.Report)
		}
	})
	t.Run("file directory collision", func(t *testing.T) {
		result, err := compiler.Compile(append(validFiles(), File{Path: "references", Content: []byte("file")}, File{Path: "references/", Mode: fs.ModeDir}))
		if !errors.Is(err, ErrInvalidBundle) || !hasIssue(result.Report, CodeDuplicatePath) {
			t.Fatalf("Compile() error = %v, report = %+v", err, result.Report)
		}
	})
	t.Run("file parent collision", func(t *testing.T) {
		result, err := compiler.Compile(append(validFiles(), File{Path: "references", Content: []byte("file")}, File{Path: "references/topic.md", Content: []byte("child")}))
		if !errors.Is(err, ErrInvalidBundle) || !hasIssue(result.Report, CodePathConflict) {
			t.Fatalf("Compile() error = %v, report = %+v", err, result.Report)
		}
	})
}

func TestCompileEnforcesEntryAndByteLimits(t *testing.T) {
	tests := []struct {
		name   string
		limits Limits
		files  []File
		code   string
	}{
		{name: "entries", limits: Limits{MaxEntries: 1, MaxFileBytes: 1000, MaxTotalBytes: 1000}, files: append(validFiles(), File{Path: "references/", Mode: fs.ModeDir}), code: CodeTooManyEntries},
		{name: "single file", limits: Limits{MaxEntries: 10, MaxFileBytes: 4, MaxTotalBytes: 1000}, files: validFiles(), code: CodeFileTooLarge},
		{name: "total", limits: Limits{MaxEntries: 10, MaxFileBytes: 60, MaxTotalBytes: 80}, files: append(validFiles(), File{Path: "references/topic.md", Content: bytes.Repeat([]byte{'x'}, 30)}), code: CodeBundleTooLarge},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			compiler := testCompiler(t, test.limits)
			result, err := compiler.Compile(test.files)
			if !errors.Is(err, ErrInvalidBundle) || !hasIssue(result.Report, test.code) {
				t.Fatalf("Compile() error = %v, report = %+v", err, result.Report)
			}
		})
	}
}

func TestCompileRequiresRootSkillWithValidFrontmatter(t *testing.T) {
	compiler := testCompiler(t, DefaultLimits)
	tests := []struct {
		name  string
		files []File
		code  string
	}{
		{name: "missing", files: []File{{Path: "references/readme.md", Content: []byte("x")}}, code: CodeMissingSkill},
		{name: "nested only", files: []File{{Path: "nested/SKILL.md", Content: validSkill()}}, code: CodeMissingSkill},
		{name: "opening delimiter only", files: []File{{Path: "SKILL.md", Content: []byte("---")}}, code: CodeInvalidFrontmatter},
		{name: "no frontmatter", files: []File{{Path: "SKILL.md", Content: []byte("# Skill\n")}}, code: CodeInvalidFrontmatter},
		{name: "missing description", files: []File{{Path: "SKILL.md", Content: []byte("---\nname: test-skill\n---\n")}}, code: CodeInvalidFrontmatter},
		{name: "bad name", files: []File{{Path: "SKILL.md", Content: []byte("---\nname: Bad Name\ndescription: bad\n---\n")}}, code: CodeInvalidFrontmatter},
		{name: "bad version", files: []File{{Path: "SKILL.md", Content: []byte("---\nname: test-skill\ndescription: bad\nversion: latest\n---\n")}}, code: CodeInvalidFrontmatter},
		{name: "directory", files: []File{{Path: "SKILL.md", Mode: fs.ModeDir}}, code: CodeMissingSkill},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := compiler.Compile(test.files)
			if !errors.Is(err, ErrInvalidBundle) || !hasIssue(result.Report, test.code) {
				t.Fatalf("Compile() error = %v, report = %+v", err, result.Report)
			}
		})
	}
}

func TestFilesFromZIPAndExtractRejectMalformedArchiveBeforeWriting(t *testing.T) {
	compiler := testCompiler(t, DefaultLimits)
	archive := makeZIP(t, []zipTestFile{
		{path: "SKILL.md", body: validSkill()},
		{path: "references/safe.md", body: []byte("safe")},
		{path: "../escape", body: []byte("unsafe")},
	})
	if _, err := compiler.FilesFromZIP(archive); !errors.Is(err, ErrInvalidBundle) {
		t.Fatalf("FilesFromZIP() error = %v", err)
	}
	destination := filepath.Join(t.TempDir(), "skill")
	report, err := compiler.Extract(archive, destination)
	if !errors.Is(err, ErrInvalidBundle) || !hasIssue(report, CodeUnsafePath) {
		t.Fatalf("Extract() error = %v, report = %+v", err, report)
	}
	if _, statErr := os.Stat(destination); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("Extract() wrote destination before full validation: %v", statErr)
	}
}

func TestFilesFromZIPRejectsDuplicateAndSpecialEntries(t *testing.T) {
	compiler := testCompiler(t, DefaultLimits)
	for _, test := range []struct {
		name    string
		entries []zipTestFile
		code    string
	}{
		{name: "duplicate", entries: []zipTestFile{{path: "SKILL.md", body: validSkill()}, {path: "SKILL.md", body: validSkill()}}, code: CodeDuplicatePath},
		{name: "symlink", entries: []zipTestFile{{path: "SKILL.md", body: validSkill()}, {path: "link", body: []byte("target"), mode: fs.ModeSymlink}}, code: CodeForbiddenType},
		{name: "finder metadata", entries: []zipTestFile{{path: "SKILL.md", body: validSkill()}, {path: "__MACOSX/._SKILL.md", body: []byte("metadata")}}, code: CodeUnsafePath},
		{name: "wrapped skill root", entries: []zipTestFile{{path: "codegraph-navigator/SKILL.md", body: validSkill()}, {path: "codegraph-navigator/references/topic.md", body: []byte("topic")}}, code: CodeWrappedSkillRoot},
	} {
		t.Run(test.name, func(t *testing.T) {
			archive := makeZIP(t, test.entries)
			if _, err := compiler.FilesFromZIP(archive); !errors.Is(err, ErrInvalidBundle) {
				t.Fatalf("FilesFromZIP() error = %v", err)
			}
			if _, report := compiler.filesFromZIP(archive, false); report.Valid || !hasIssue(report, test.code) {
				t.Fatalf("filesFromZIP() report = %+v, want %s", report, test.code)
			}
		})
	}
}

func TestExtractRefusesNonEmptyDestination(t *testing.T) {
	compiler := testCompiler(t, DefaultLimits)
	result, err := compiler.Compile(validFiles())
	if err != nil {
		t.Fatal(err)
	}
	destination := t.TempDir()
	if err := os.WriteFile(filepath.Join(destination, "owned"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = compiler.Extract(result.Archive, destination)
	if !errors.Is(err, ErrDestinationNotEmpty) {
		t.Fatalf("Extract() error = %v", err)
	}
	if content, err := os.ReadFile(filepath.Join(destination, "owned")); err != nil || string(content) != "keep" {
		t.Fatalf("existing destination changed: %q, %v", content, err)
	}
}

func testCompiler(t *testing.T, limits Limits) *Compiler {
	t.Helper()
	compiler, err := New(limits)
	if err != nil {
		t.Fatal(err)
	}
	return compiler
}

func validFiles() []File {
	return []File{{Path: "SKILL.md", Content: validSkill()}}
}

func validSkill() []byte {
	return []byte("---\nname: test-skill\ndescription: A test skill\n---\n\n# Test\n")
}

func hasIssue(report ValidationReport, code string) bool {
	for _, issue := range report.Errors {
		if issue.Code == code {
			return true
		}
	}
	return false
}

func assertFile(t *testing.T, files []File, path string, mode fs.FileMode, content []byte) {
	t.Helper()
	for _, file := range files {
		if file.Path == path {
			if file.Mode.Perm() != mode || !bytes.Equal(file.Content, content) {
				t.Fatalf("file %s = mode %o content %x", path, file.Mode.Perm(), file.Content)
			}
			return
		}
	}
	t.Fatalf("file %s not found in %v", path, files)
}

func assertDirectory(t *testing.T, files []File, path string) {
	t.Helper()
	for _, file := range files {
		if file.Path == path {
			if !file.Mode.IsDir() {
				t.Fatalf("file %s is not a directory: %s", path, file.Mode)
			}
			return
		}
	}
	t.Fatalf("directory %s not found", path)
}

type zipTestFile struct {
	path string
	body []byte
	mode fs.FileMode
}

func makeZIP(t *testing.T, files []zipTestFile) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, file := range files {
		header := &zip.FileHeader{Name: file.path, Method: zip.Deflate}
		if file.mode != 0 {
			header.SetMode(file.mode)
		}
		entry, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(file.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestResultFilesAreDefensiveCopies(t *testing.T) {
	compiler := testCompiler(t, DefaultLimits)
	input := validFiles()
	result, err := compiler.Compile(input)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]byte(nil), result.Files[0].Content...)
	input[0].Content[0] = 'x'
	result.Files[0].Content[0] = 'y'
	reloaded, err := compiler.FilesFromZIP(result.Archive)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reloaded[0].Content, want) {
		t.Fatalf("archive changed through returned/input file aliases: %q", reloaded[0].Content)
	}
}

func TestNewRejectsInvalidLimits(t *testing.T) {
	for _, limits := range []Limits{
		{},
		{MaxEntries: -1, MaxFileBytes: 1, MaxTotalBytes: 1},
		{MaxEntries: 1, MaxFileBytes: 0, MaxTotalBytes: 1},
		{MaxEntries: 1, MaxFileBytes: 2, MaxTotalBytes: 1},
	} {
		if _, err := New(limits); err == nil {
			t.Fatalf("New(%+v) succeeded", limits)
		}
	}
}

func TestPackageFilesFromZIPUsesDefaultLimits(t *testing.T) {
	archive := makeZIP(t, []zipTestFile{{path: "SKILL.md", body: validSkill()}})
	files, err := FilesFromZIP(archive)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Path != "SKILL.md" || !strings.Contains(string(files[0].Content), "test-skill") {
		t.Fatalf("FilesFromZIP() = %#v", files)
	}
}

// writeEntries 不覆盖已有文件，不穿过普通文件建立目录，目标目录不存在时失败。
func TestWriteEntriesReportsFilesystemConflicts(t *testing.T) {
	if err := writeEntries(filepath.Join(t.TempDir(), "missing"), nil); err == nil {
		t.Fatal("missing destination accepted")
	}
	destination := t.TempDir()
	if err := os.WriteFile(filepath.Join(destination, "taken"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, file := range []File{
		{Path: "taken", Mode: 0o644, Content: []byte("new")},
		{Path: "taken/child", Mode: 0o644, Content: []byte("new")},
		{Path: "taken/dir/", Mode: fs.ModeDir | 0o755},
	} {
		if err := writeEntries(destination, []File{file}); err == nil {
			t.Fatalf("%s written over an existing file", file.Path)
		}
	}
	if content, err := os.ReadFile(filepath.Join(destination, "taken")); err != nil || string(content) != "keep" {
		t.Fatalf("existing file changed: %q, %v", content, err)
	}
}

// CLI 包的根目录没有 SKILL.md。ExtractPackage 解压它，Extract 仍然拒绝它。
func TestExtractPackageAcceptsArchiveWithoutSkill(t *testing.T) {
	compiler := testCompiler(t, DefaultLimits)
	archive := makeZIP(t, []zipTestFile{{path: "CLI.md", body: []byte("# tool\n")}, {path: "bin/tool", body: []byte("#!/bin/sh\n")}})
	if _, err := compiler.Extract(archive, filepath.Join(t.TempDir(), "skill")); !errors.Is(err, ErrInvalidBundle) {
		t.Fatalf("Extract() error = %v", err)
	}
	destination := filepath.Join(t.TempDir(), "cli")
	report, err := compiler.ExtractPackage(archive, destination)
	if err != nil || !report.Valid || len(report.SHA256) != 64 {
		t.Fatalf("ExtractPackage() = %+v, %v", report, err)
	}
	if content, err := os.ReadFile(filepath.Join(destination, "bin", "tool")); err != nil || string(content) != "#!/bin/sh\n" {
		t.Fatalf("bin/tool = %q, %v", content, err)
	}
}

func TestReadImportZIPAcceptsMacMetadataAndWrappedRootWhileKeepingSecurity(t *testing.T) {
	compiler := testCompiler(t, DefaultLimits)
	wrapped := makeZIP(t, []zipTestFile{
		{path: "grafana-readonly/", mode: fs.ModeDir | 0o755},
		{path: "grafana-readonly/SKILL.md", body: validSkill()},
		{path: "grafana-readonly/agents/openai.yaml", body: []byte("display_name: Grafana")},
		{path: "grafana-readonly/references/query.md", body: []byte("# Query")},
		{path: "grafana-readonly/scripts/run.sh", body: []byte("#!/bin/sh\n")},
		{path: "grafana-readonly/tests/basic.txt", body: []byte("ok")},
		{path: "grafana-readonly/requirements.txt", body: []byte("httpx>=0.27\n")},
		{path: "__MACOSX/._SKILL.md", body: []byte("finder-resource")},
		{path: "grafana-readonly/.DS_Store", body: []byte("finder-ds")},
	})
	files, report := compiler.ReadImportZIP(wrapped)
	if !report.Valid || len(report.Errors) != 0 {
		t.Fatalf("ReadImportZIP() report = %+v", report)
	}
	if _, err := compiler.Compile(files); err != nil {
		t.Fatalf("Compile(ReadImportZIP) error = %v", err)
	}
	for _, file := range files {
		if strings.Contains(file.Path, "__MACOSX") || strings.Contains(file.Path, ".DS_Store") || strings.HasPrefix(file.Path, "grafana-readonly/") {
			t.Fatalf("ReadImportZIP() retained unstripped/metadata path %q", file.Path)
		}
	}

	unsafe := makeZIP(t, []zipTestFile{
		{path: "grafana-readonly/SKILL.md", body: validSkill()},
		{path: "grafana-readonly/.git/config", body: []byte("[core]")},
	})
	if _, unsafeReport := compiler.ReadImportZIP(unsafe); unsafeReport.Valid || !hasIssue(unsafeReport, CodeUnsafePath) {
		t.Fatalf("ReadImportZIP() unsafe report = %+v, want CodeUnsafePath", unsafeReport)
	}
}

func TestReadImportZIPAndCompileStripLeadingDotSlashWhileRejectingTraversal(t *testing.T) {
	compiler := testCompiler(t, DefaultLimits)
	dotSlashZIP := makeZIP(t, []zipTestFile{
		{path: "./", mode: fs.ModeDir | 0o755},
		{path: "./SKILL.md", body: validSkill()},
		{path: "./scripts/", mode: fs.ModeDir | 0o755},
		{path: "./scripts/run.sh", body: []byte("#!/bin/sh\necho ok\n")},
		{path: "./references/guide.md", body: []byte("# Guide\n")},
	})

	for name, read := range map[string]func([]byte) ([]File, ValidationReport){
		"ReadImportZIP": compiler.ReadImportZIP,
		"ReadZIP":       compiler.ReadZIP,
	} {
		t.Run(name, func(t *testing.T) {
			files, report := read(dotSlashZIP)
			if !report.Valid || len(report.Errors) != 0 {
				t.Fatalf("%s() report = %+v", name, report)
			}
			assertFile(t, files, "SKILL.md", 0o644, validSkill())
			assertFile(t, files, "scripts/run.sh", 0o755, []byte("#!/bin/sh\necho ok\n"))
			assertFile(t, files, "references/guide.md", 0o644, []byte("# Guide\n"))
			if _, err := compiler.Compile(files); err != nil {
				t.Fatalf("Compile(%s) error = %v", name, err)
			}
		})
	}

	compiled, err := compiler.Compile([]File{
		{Path: "./SKILL.md", Content: validSkill()},
		{Path: "./scripts/run.sh", Content: []byte("#!/bin/sh\n")},
	})
	if err != nil {
		t.Fatalf("Compile(./paths) error = %v, report = %+v", err, compiled.Report)
	}
	assertFile(t, compiled.Files, "SKILL.md", 0o644, validSkill())
	assertFile(t, compiled.Files, "scripts/run.sh", 0o755, []byte("#!/bin/sh\n"))

	for _, bad := range []string{"./../escape", "../escape", "/escape", ".//escape"} {
		t.Run("reject_"+bad, func(t *testing.T) {
			archive := makeZIP(t, []zipTestFile{
				{path: "./SKILL.md", body: validSkill()},
				{path: bad, body: []byte("unsafe")},
			})
			if _, report := compiler.ReadImportZIP(archive); report.Valid || !hasIssue(report, CodeUnsafePath) {
				t.Fatalf("ReadImportZIP(%q) report = %+v, want CodeUnsafePath", bad, report)
			}
			if _, err := compiler.Compile([]File{{Path: "SKILL.md", Content: validSkill()}, {Path: bad, Content: []byte("unsafe")}}); !errors.Is(err, ErrInvalidBundle) {
				t.Fatalf("Compile(%q) error = %v, want ErrInvalidBundle", bad, err)
			}
		})
	}
}

func TestFrontmatterSupportsUTF8BOMTrailingDelimiterWhitespaceAndUnicodeDescription(t *testing.T) {
	compiler := testCompiler(t, DefaultLimits)
	longChinese := strings.Repeat("中文描述", 200) // 800 runes, 2400 bytes (> 1024 bytes, <= 1024 runes)
	skillWithBOMAndSpaces := append(
		[]byte{0xef, 0xbb, 0xbf},
		[]byte("---  \nname: codex-skill\ndescription: "+longChinese+"\n---   \n\n# Body\n")...,
	)

	result, err := compiler.Compile([]File{{Path: "SKILL.md", Content: skillWithBOMAndSpaces}})
	if err != nil {
		t.Fatalf("Compile() error = %v, report = %+v", err, result.Report)
	}
	if result.Metadata.Name != "codex-skill" || result.Metadata.Description != longChinese {
		t.Fatalf("metadata = %#v", result.Metadata)
	}

	tooManyRunes := strings.Repeat("字", 1025)
	overLimit := []byte("---\nname: codex-skill\ndescription: " + tooManyRunes + "\n---\n")
	if res, err := compiler.Compile([]File{{Path: "SKILL.md", Content: overLimit}}); !errors.Is(err, ErrInvalidBundle) || !hasIssue(res.Report, CodeInvalidFrontmatter) {
		t.Fatalf("Compile(1025 runes) error = %v, report = %+v", err, res.Report)
	}
}

func TestFrontmatterIndentationDiagnostics(t *testing.T) {
	compiler := testCompiler(t, DefaultLimits)
	badIndent := []byte("---\n  name: test-skill\ndescription: demo\n---\n")
	res, err := compiler.Compile([]File{{Path: "SKILL.md", Content: badIndent}})
	if !errors.Is(err, ErrInvalidBundle) || !hasIssue(res.Report, CodeInvalidFrontmatter) {
		t.Fatalf("Compile(badIndent) error = %v, report = %+v", err, res.Report)
	}

	allowedChildren := []byte("---\nname: test-skill\ndescription: demo\nallowed-tools:\n  - Read\n---\n")
	okRes, okErr := compiler.Compile([]File{{Path: "SKILL.md", Content: allowedChildren}})
	if okErr != nil {
		t.Fatalf("Compile(allowedChildren) error = %v, report = %+v", okErr, okRes.Report)
	}
	if okRes.Metadata.Name != "test-skill" {
		t.Fatalf("metadata = %#v", okRes.Metadata)
	}
}
