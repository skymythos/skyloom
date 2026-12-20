package skillbundle

import (
	"bytes"
	"errors"
	"testing"
)

func cliManifest(platform string) []byte {
	return []byte("---\nname: e2e-count\ndescription: Counts lines.\nversion: 1.0.0\nplatform: " + platform + "\n---\n\n# e2e-count\n")
}

func TestCompileCLIProducesDeterministicPackage(t *testing.T) {
	compiler := testCompiler(t, CLILimits)
	files := []File{
		{Path: "bin/e2e-count", Content: []byte("#!/bin/sh\nwc -l \"$1\"\n")},
		{Path: "CLI.md", Content: cliManifest("linux/arm64")},
	}
	first, err := compiler.CompileCLI(files)
	if err != nil {
		t.Fatalf("CompileCLI() error = %v, report = %+v", err, first.Report)
	}
	want := Metadata{Name: "e2e-count", Description: "Counts lines.", Version: "1.0.0", Platform: "linux/arm64"}
	if first.Metadata != want || len(first.SHA256) != 64 {
		t.Fatalf("result = %#v %q", first.Metadata, first.SHA256)
	}
	second, err := compiler.CompileCLI([]File{files[1], files[0]})
	if err != nil || !bytes.Equal(first.Archive, second.Archive) {
		t.Fatalf("CompileCLI() is not deterministic: %v", err)
	}
	extracted, err := compiler.FilesFromZIP(first.Archive)
	if err != nil {
		t.Fatal(err)
	}
	assertFile(t, extracted, "bin/e2e-count", 0o644, files[0].Content)
}

func TestCompileCLIAcceptsAnyPlatform(t *testing.T) {
	result, err := testCompiler(t, CLILimits).CompileCLI([]File{{Path: "CLI.md", Content: cliManifest("any")}, {Path: "bin/tool", Content: []byte("x")}})
	if err != nil || result.Metadata.Platform != PlatformAny {
		t.Fatalf("CompileCLI() = %#v, %v", result.Metadata, err)
	}
}

func TestCompileCLIReportsClearErrors(t *testing.T) {
	manifest := File{Path: "CLI.md", Content: cliManifest("linux/arm64")}
	command := File{Path: "bin/tool", Content: []byte("x")}
	cases := map[string]struct {
		files []File
		code  string
	}{
		"missing manifest": {[]File{command}, CodeMissingCLI},
		"missing commands": {[]File{manifest, {Path: "README.md", Content: []byte("x")}}, CodeMissingCommands},
		"nested command":   {[]File{manifest, {Path: "bin/sub/tool", Content: []byte("x")}}, CodeInvalidCommand},
		"missing platform": {[]File{{Path: "CLI.md", Content: []byte("---\nname: tool\ndescription: d\nversion: 1.0.0\n---\n")}, command}, CodeInvalidFrontmatter},
		"bad platform":     {[]File{{Path: "CLI.md", Content: cliManifest("linux")}, command}, CodeInvalidFrontmatter},
		"missing version":  {[]File{{Path: "CLI.md", Content: []byte("---\nname: tool\ndescription: d\nplatform: any\n---\n")}, command}, CodeInvalidFrontmatter},
		"bad name":         {[]File{{Path: "CLI.md", Content: []byte("---\nname: Tool\ndescription: d\nversion: 1.0.0\nplatform: any\n---\n")}, command}, CodeInvalidFrontmatter},
		"no frontmatter":   {[]File{{Path: "CLI.md", Content: []byte("# tool\n")}, command}, CodeInvalidFrontmatter},
		"unsafe path":      {[]File{manifest, command, {Path: "../x", Content: []byte("x")}}, CodeUnsafePath},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			result, err := testCompiler(t, CLILimits).CompileCLI(test.files)
			if !errors.Is(err, ErrInvalidBundle) || result.Report.Valid || !hasIssue(result.Report, test.code) {
				t.Fatalf("CompileCLI() = %+v, %v; want %s", result.Report, err, test.code)
			}
		})
	}
}

func TestReadZIPReportsWrappedRoot(t *testing.T) {
	compiler := testCompiler(t, DefaultLimits)
	archive := makeZIP(t, []zipTestFile{{path: "outer/SKILL.md", body: validSkill()}})
	if _, report := compiler.ReadZIP(archive); report.Valid || !hasIssue(report, CodeWrappedSkillRoot) {
		t.Fatalf("ReadZIP() report = %+v", report)
	}
	if _, report := compiler.ReadZIP([]byte("not a zip")); report.Valid || !hasIssue(report, CodeInvalidArchive) {
		t.Fatalf("ReadZIP() report = %+v", report)
	}
}

func TestValidPlatform(t *testing.T) {
	for value, want := range map[string]bool{"any": true, "linux/amd64": true, "darwin/arm64": true, "": false, "linux": false, "Linux/amd64": false, "linux/amd64/v2": false} {
		if got := ValidPlatform(value); got != want {
			t.Fatalf("ValidPlatform(%q) = %v", value, got)
		}
	}
}
