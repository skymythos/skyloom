package skillbundle

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"unicode/utf8"
)

type entryKind uint8

const (
	entryRegular entryKind = iota
	entryDirectory
)

type knownEntry struct {
	kind entryKind
	path string
}

func (compiler *Compiler) Compile(input []File) (Result, error) {
	files, report := compiler.validate(input, true)
	return archiveResult(files, report)
}

// archiveResult 把已校验的文件写成确定的 ZIP，摘要是 ZIP 的 SHA-256。
func archiveResult(files []File, report ValidationReport) (Result, error) {
	result := Result{Files: cloneFiles(files), Metadata: report.Metadata, Report: report}
	if !report.Valid {
		return result, ErrInvalidBundle
	}
	archive, err := writeZIP(files)
	if err != nil {
		result.Report.Valid = false
		result.Report.Errors = append(result.Report.Errors, ValidationIssue{Code: CodeInvalidArchive, Message: err.Error()})
		return result, fmt.Errorf("build deterministic Skill ZIP: %w", err)
	}
	digest := sha256.Sum256(archive)
	result.Archive = archive
	result.SHA256 = hex.EncodeToString(digest[:])
	result.Report.SHA256 = result.SHA256
	return result, nil
}

func (compiler *Compiler) validate(input []File, requireSkill bool) ([]File, ValidationReport) {
	report := ValidationReport{EntryCount: len(input), Errors: []ValidationIssue{}, Warnings: []ValidationIssue{}}
	totalExceeded := false
	if len(input) > compiler.limits.MaxEntries {
		report.add(CodeTooManyEntries, "", fmt.Sprintf("bundle has %d entries; maximum is %d", len(input), compiler.limits.MaxEntries))
		input = input[:compiler.limits.MaxEntries]
	}

	files := make([]File, 0, len(input))
	known := make(map[string]knownEntry, len(input))
	for _, source := range input {
		kind, normalizedPath, issue := normalizeFile(source)
		if issue != nil {
			report.Errors = append(report.Errors, *issue)
			continue
		}
		canonical := strings.TrimSuffix(normalizedPath, "/")
		if previous, exists := known[canonical]; exists {
			report.add(CodeDuplicatePath, normalizedPath, fmt.Sprintf("path duplicates %q", previous.path))
			continue
		}
		known[canonical] = knownEntry{kind: kind, path: normalizedPath}

		if kind == entryDirectory {
			files = append(files, File{Path: normalizedPath, Mode: fs.ModeDir | 0o755})
			continue
		}
		size := int64(len(source.Content))
		report.FileCount++
		validSize := true
		if size > compiler.limits.MaxFileBytes {
			report.add(CodeFileTooLarge, normalizedPath, fmt.Sprintf("file has %d bytes; maximum is %d", size, compiler.limits.MaxFileBytes))
			validSize = false
		}
		if size > compiler.limits.MaxTotalBytes-report.TotalBytes {
			if !totalExceeded {
				report.add(CodeBundleTooLarge, normalizedPath, fmt.Sprintf("bundle content exceeds %d bytes", compiler.limits.MaxTotalBytes))
				totalExceeded = true
			}
			report.TotalBytes = compiler.limits.MaxTotalBytes
			validSize = false
		} else {
			report.TotalBytes += size
		}
		if !validSize {
			continue
		}
		mode := fs.FileMode(0o644)
		if isScriptPath(normalizedPath) {
			mode = 0o755
		}
		files = append(files, File{Path: normalizedPath, Mode: mode, Content: append([]byte(nil), source.Content...)})
	}

	canonicalPaths := make([]string, 0, len(known))
	for canonical := range known {
		canonicalPaths = append(canonicalPaths, canonical)
	}
	sort.Strings(canonicalPaths)
	for _, canonical := range canonicalPaths {
		entry := known[canonical]
		for parent := path.Dir(canonical); parent != "."; parent = path.Dir(parent) {
			if ancestor, exists := known[parent]; exists && ancestor.kind == entryRegular {
				report.add(CodePathConflict, entry.path, fmt.Sprintf("parent path %q is a regular file", ancestor.path))
				break
			}
		}
	}

	sort.Slice(files, func(left, right int) bool { return files[left].Path < files[right].Path })
	if requireSkill {
		var skill *File
		for index := range files {
			if files[index].Path == "SKILL.md" && files[index].Mode.IsRegular() {
				skill = &files[index]
				break
			}
		}
		if skill == nil {
			report.add(CodeMissingSkill, "SKILL.md", "root SKILL.md is required and must be a regular file")
		} else {
			metadata, err := parseFrontmatter(skill.Content)
			if err != nil {
				report.add(CodeInvalidFrontmatter, "SKILL.md", err.Error())
			} else {
				report.Metadata = metadata
			}
		}
	}
	report.Valid = len(report.Errors) == 0
	return files, report
}

func stripLeadingDotSlash(raw string) string {
	for strings.HasPrefix(raw, "./") {
		raw = strings.TrimPrefix(raw, "./")
	}
	return raw
}

func isDotDirEntry(raw string) bool {
	trimmed := stripLeadingDotSlash(raw)
	return trimmed == "" || trimmed == "."
}

func normalizeFile(file File) (entryKind, string, *ValidationIssue) {
	normalizedInput := stripLeadingDotSlash(file.Path)
	if normalizedInput == "" || !utf8.ValidString(normalizedInput) || strings.ContainsRune(normalizedInput, '\x00') || strings.Contains(normalizedInput, "\\") || strings.HasPrefix(normalizedInput, "/") {
		return 0, "", issue(CodeUnsafePath, file.Path, "path must be a valid relative slash-separated path")
	}
	typeBits := file.Mode.Type()
	kind := entryRegular
	switch {
	case typeBits == 0:
		if strings.HasSuffix(normalizedInput, "/") {
			return 0, "", issue(CodeUnsafePath, file.Path, "regular file path must not end with a slash")
		}
	case typeBits == fs.ModeDir:
		kind = entryDirectory
		if len(file.Content) != 0 {
			return 0, "", issue(CodeForbiddenType, file.Path, "directory entry must not contain data")
		}
	default:
		return 0, "", issue(CodeForbiddenType, file.Path, fmt.Sprintf("file mode %s is not regular or directory", file.Mode))
	}

	withoutSlash := strings.TrimSuffix(normalizedInput, "/")
	clean := path.Clean(withoutSlash)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || clean != withoutSlash {
		return 0, "", issue(CodeUnsafePath, file.Path, "path is not clean and relative")
	}
	for _, segment := range strings.Split(clean, "/") {
		if segment == ".git" {
			return 0, "", issue(CodeUnsafePath, file.Path, ".git content is forbidden")
		}
		if isPlatformMetadataSegment(segment) {
			return 0, "", issue(CodeUnsafePath, file.Path, "platform filesystem metadata is forbidden")
		}
	}
	if kind == entryDirectory {
		clean += "/"
	}
	return kind, clean, nil
}

func isPlatformMetadataSegment(segment string) bool {
	lower := strings.ToLower(segment)
	return lower == "__macosx" || lower == ".ds_store" || strings.HasPrefix(segment, "._") || lower == "thumbs.db" || lower == "desktop.ini"
}

func isScriptPath(value string) bool {
	return strings.HasPrefix(value, "scripts/") && !strings.HasSuffix(value, "/")
}

func issue(code, pathValue, message string) *ValidationIssue {
	return &ValidationIssue{Code: code, Path: pathValue, Message: message}
}

func (report *ValidationReport) add(code, pathValue, message string) {
	report.Errors = append(report.Errors, ValidationIssue{Code: code, Path: pathValue, Message: message})
}

func cloneFiles(files []File) []File {
	cloned := make([]File, len(files))
	for index, file := range files {
		cloned[index] = File{Path: file.Path, Mode: file.Mode, Content: append([]byte(nil), file.Content...)}
	}
	return cloned
}
