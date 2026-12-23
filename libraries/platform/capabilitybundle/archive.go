package skillbundle

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"time"
)

var deterministicZIPTime = time.Date(1980, time.January, 1, 0, 0, 0, 0, time.UTC)

// FilesFromZIP is the upload Adapter using the production default limits. It
// validates archive safety but leaves required-file/frontmatter validation to
// Compile, allowing a safe uploaded tree to become an editable Draft.
func FilesFromZIP(archive []byte) ([]File, error) {
	compiler, err := New(Limits{MaxEntries: DefaultMaxEntries, MaxFileBytes: DefaultMaxFileBytes, MaxTotalBytes: DefaultMaxTotalBytes})
	if err != nil {
		return nil, err
	}
	return compiler.FilesFromZIP(archive)
}

func (compiler *Compiler) FilesFromZIP(archive []byte) ([]File, error) {
	files, report := compiler.filesFromZIP(archive, false)
	if !report.Valid {
		return nil, ErrInvalidBundle
	}
	return cloneFiles(files), nil
}

// ReadZIP 与 FilesFromZIP 相同，但返回校验报告，调用方可以把具体问题告诉用户。
func (compiler *Compiler) ReadZIP(archive []byte) ([]File, ValidationReport) {
	files, report := compiler.filesFromZIP(archive, false)
	return cloneFiles(files), report
}

// ReadImportZIP 以用户友好方式读取上传的 Skill ZIP：自动忽略 macOS/Windows 系统元数据文件，
// 并在整个归档仅被一层目录包裹时自动剥离该唯一顶层目录；其余安全与大小限制与 ReadZIP 保持一致。
func (compiler *Compiler) ReadImportZIP(archive []byte) ([]File, ValidationReport) {
	return compiler.filesFromZIPWithOptions(archive, false, true)
}

func (compiler *Compiler) filesFromZIP(archive []byte, requireSkill bool) ([]File, ValidationReport) {
	return compiler.filesFromZIPWithOptions(archive, requireSkill, false)
}

func (compiler *Compiler) filesFromZIPWithOptions(archive []byte, requireSkill bool, normalizeImport bool) ([]File, ValidationReport) {
	reader, earlyReport := compiler.openZIPReader(archive)
	if earlyReport != nil {
		return nil, *earlyReport
	}
	input, readReport := compiler.readZIPEntries(reader, normalizeImport)
	if readReport != nil {
		return nil, *readReport
	}
	if normalizeImport {
		input = unwrapSingleRootDir(input)
	}
	files, report := compiler.validate(input, requireSkill)
	if !requireSkill && report.Valid {
		checkWrappedSkillRoot(files, &report)
	}
	return files, report
}

func (compiler *Compiler) openZIPReader(archive []byte) (*zip.Reader, *ValidationReport) {
	maxArchiveBytes := compiler.limits.MaxTotalBytes + int64(compiler.limits.MaxEntries)*512
	if int64(len(archive)) > maxArchiveBytes {
		return nil, &ValidationReport{Errors: []ValidationIssue{{Code: CodeBundleTooLarge, Message: fmt.Sprintf("ZIP has %d bytes; maximum is %d", len(archive), maxArchiveBytes)}}, Warnings: []ValidationIssue{}}
	}
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, &ValidationReport{Errors: []ValidationIssue{{Code: CodeInvalidArchive, Message: "open ZIP: " + err.Error()}}, Warnings: []ValidationIssue{}}
	}
	if len(reader.File) > compiler.limits.MaxEntries {
		return nil, &ValidationReport{EntryCount: len(reader.File), Errors: []ValidationIssue{{Code: CodeTooManyEntries, Message: fmt.Sprintf("ZIP has %d entries; maximum is %d", len(reader.File), compiler.limits.MaxEntries)}}, Warnings: []ValidationIssue{}}
	}
	return reader, nil
}

func (compiler *Compiler) readZIPEntries(reader *zip.Reader, normalizeImport bool) ([]File, *ValidationReport) {
	input := make([]File, 0, len(reader.File))
	var declaredTotal uint64
	for _, entry := range reader.File {
		if entry.Mode().IsDir() && isDotDirEntry(entry.Name) {
			continue
		}
		if normalizeImport && hasPlatformMetadataSegment(entry.Name) {
			continue
		}
		file, nextTotal, issueReport := compiler.readSingleZIPEntry(entry, len(reader.File), declaredTotal)
		if issueReport != nil {
			return nil, issueReport
		}
		declaredTotal = nextTotal
		input = append(input, file)
	}
	return input, nil
}

func (compiler *Compiler) readSingleZIPEntry(entry *zip.File, entryCount int, declaredTotal uint64) (File, uint64, *ValidationReport) {
	mode := entry.Mode()
	file := File{Path: stripLeadingDotSlash(entry.Name), Mode: mode}
	if mode.IsDir() || mode.Type() != 0 {
		return file, declaredTotal, nil
	}
	nextTotal, sizeErr := compiler.reserveZIPBudget(entry, entryCount, declaredTotal)
	if sizeErr != nil {
		return File{}, declaredTotal, sizeErr
	}
	content, readReport := readZIPEntryBytes(entry, entryCount, compiler.limits.MaxFileBytes)
	if readReport != nil {
		return File{}, nextTotal, readReport
	}
	file.Content = content
	return file, nextTotal, nil
}

func zipIssueReport(entryCount int, code, path, message string) *ValidationReport {
	return &ValidationReport{
		EntryCount: entryCount,
		Errors:     []ValidationIssue{{Code: code, Path: path, Message: message}},
		Warnings:   []ValidationIssue{},
	}
}

func (compiler *Compiler) reserveZIPBudget(entry *zip.File, entryCount int, declaredTotal uint64) (uint64, *ValidationReport) {
	maxFileBytes := nonNegativeLimitUint64(compiler.limits.MaxFileBytes)
	if entry.UncompressedSize64 > maxFileBytes {
		return declaredTotal, zipIssueReport(entryCount, CodeFileTooLarge, entry.Name, fmt.Sprintf("ZIP entry declares %d bytes; maximum is %d", entry.UncompressedSize64, compiler.limits.MaxFileBytes))
	}
	maxTotalBytes := nonNegativeLimitUint64(compiler.limits.MaxTotalBytes)
	if declaredTotal > maxTotalBytes || entry.UncompressedSize64 > maxTotalBytes-declaredTotal {
		return declaredTotal, zipIssueReport(entryCount, CodeBundleTooLarge, entry.Name, fmt.Sprintf("ZIP content exceeds %d bytes", compiler.limits.MaxTotalBytes))
	}
	return declaredTotal + entry.UncompressedSize64, nil
}

func readZIPEntryBytes(entry *zip.File, entryCount int, maxFileBytes int64) ([]byte, *ValidationReport) {
	opened, openErr := entry.Open()
	if openErr != nil {
		return nil, zipIssueReport(entryCount, CodeInvalidArchive, entry.Name, openErr.Error())
	}
	content, readErr := io.ReadAll(io.LimitReader(opened, maxFileBytes+1))
	closeErr := opened.Close()
	if failure := errors.Join(readErr, closeErr); failure != nil {
		return nil, zipIssueReport(entryCount, CodeInvalidArchive, entry.Name, failure.Error())
	}
	if int64(len(content)) > maxFileBytes || uint64(len(content)) != entry.UncompressedSize64 {
		return nil, zipIssueReport(entryCount, CodeFileTooLarge, entry.Name, "ZIP entry expanded beyond its declared or configured size")
	}
	return content, nil
}

func checkWrappedSkillRoot(files []File, report *ValidationReport) {
	rootSkill, nestedSkill := false, false
	for _, file := range files {
		if !file.Mode.IsRegular() {
			continue
		}
		if file.Path == "SKILL.md" {
			rootSkill = true
		} else if strings.HasSuffix(file.Path, "/SKILL.md") {
			nestedSkill = true
		}
	}
	if !rootSkill && nestedSkill {
		report.add(CodeWrappedSkillRoot, "SKILL.md", "Skill ZIP must contain SKILL.md at the archive root; remove the outer directory")
		report.Valid = false
	}
}

func nonNegativeLimitUint64(limit int64) uint64 {
	if limit <= 0 {
		return 0
	}
	return uint64(limit)
}

func hasPlatformMetadataSegment(rawPath string) bool {
	cleaned := strings.ReplaceAll(strings.TrimSuffix(rawPath, "/"), "\\", "/")
	for segment := range strings.SplitSeq(cleaned, "/") {
		if segment != "" && isPlatformMetadataSegment(segment) {
			return true
		}
	}
	return false
}

func isValidRelativeZIPPath(trimmed string) bool {
	return trimmed != "" && !strings.HasPrefix(trimmed, "/") && !strings.Contains(trimmed, "\\")
}

func isValidRootSegment(root string) bool {
	return root != "" && root != "." && root != ".."
}

func extractWrappedRoot(file File) (string, bool, bool) {
	trimmed := strings.TrimSuffix(file.Path, "/")
	if !isValidRelativeZIPPath(trimmed) {
		return "", false, false
	}
	root, rest, hasSlash := strings.Cut(trimmed, "/")
	if (!hasSlash && !file.Mode.IsDir()) || !isValidRootSegment(root) {
		return "", false, false
	}
	return root, hasSlash && !file.Mode.IsDir() && rest == "SKILL.md", true
}

func detectSingleRootPrefix(input []File) (string, bool) {
	topPrefix := ""
	hasWrappedSkill := false
	for _, file := range input {
		root, isRootSkill, ok := extractWrappedRoot(file)
		if !ok {
			return "", false
		}
		if topPrefix == "" {
			topPrefix = root
		} else if topPrefix != root {
			return "", false
		}
		if isRootSkill {
			hasWrappedSkill = true
		}
	}
	return topPrefix, topPrefix != "" && hasWrappedSkill
}

func unwrapSingleRootDir(input []File) []File {
	topPrefix, ok := detectSingleRootPrefix(input)
	if !ok {
		return input
	}
	prefix := topPrefix + "/"
	unwrapped := make([]File, 0, len(input))
	for _, file := range input {
		if strings.TrimSuffix(file.Path, "/") == topPrefix {
			continue
		}
		if stripped, hasPrefix := strings.CutPrefix(file.Path, prefix); hasPrefix {
			if stripped == "" {
				continue
			}
			file.Path = stripped
		}
		unwrapped = append(unwrapped, file)
	}
	return unwrapped
}

func writeZIP(files []File) ([]byte, error) {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, file := range files {
		header := &zip.FileHeader{Name: file.Path, Method: zip.Deflate}
		header.SetModTime(deterministicZIPTime)
		if file.Mode.IsDir() {
			header.Method = zip.Store
			header.SetMode(fs.ModeDir | 0o755)
		} else {
			header.SetMode(file.Mode.Perm())
		}
		entry, err := writer.CreateHeader(header)
		if err != nil {
			_ = writer.Close()
			return nil, err
		}
		if !file.Mode.IsDir() {
			if _, err := entry.Write(file.Content); err != nil {
				_ = writer.Close()
				return nil, err
			}
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}
