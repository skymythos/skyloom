package codemode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// FileTools 只允许读取可信诊断目录内的有界正文；逐级打开路径，不跟随符号链接。
// 调用方仍须在返回查询结果前脱敏已知凭据。例如 ../config 和目录内链接均拒绝。
func FileTools(directory string) (Tools, func(), error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, nil, err
	}
	dir, err := root.Open(".")
	_ = root.Close()
	if err != nil {
		return nil, nil, err
	}
	files := &fileQueries{root: dir}
	return Tools{"readFile": files.readFile, "listFiles": files.listFiles}, func() { _ = dir.Close() }, nil
}

type fileQueries struct{ root *os.File }
type fileInput struct {
	Path  string `json:"path"`
	Limit int    `json:"limit,omitempty"`
}

func decodeFileInput(raw json.RawMessage, listing bool) (fileInput, error) {
	var input fileInput
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return input, err
	}
	if listing && input.Path == "" {
		input.Path = "."
	}
	if !validReadPath(input.Path) || input.Limit < 0 || input.Limit > 16384 {
		return input, errors.New("invalid diagnostic file query")
	}
	if input.Limit == 0 {
		input.Limit = 4096
	}
	return input, nil
}

func validReadPath(name string) bool {
	if name == "." {
		return true
	}
	if len(name) == 0 || len(name) > 1024 || path.IsAbs(name) || path.Clean(name) != name || strings.ContainsAny(name, "\\\x00") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if !allowedFileName(part) {
			return false
		}
	}
	return true
}

func allowedFileName(name string) bool {
	value := strings.ToLower(name)
	if strings.HasPrefix(value, ".") || strings.HasPrefix(value, "id_rsa") || strings.HasPrefix(value, "id_ed25519") {
		return false
	}
	for _, word := range []string{"credential", "secret", "token", "auth.json"} {
		if strings.Contains(value, word) {
			return false
		}
	}
	for _, suffix := range []string{".pem", ".key", ".p12", ".pfx", ".keystore"} {
		if strings.HasSuffix(value, suffix) {
			return false
		}
	}
	return true
}

func (f *fileQueries) open(name string, directory bool) (*os.File, error) {
	current, err := unix.Dup(int(f.root.Fd()))
	if err != nil {
		return nil, err
	}
	parts := strings.Split(name, "/")
	for index, part := range parts {
		flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
		if index < len(parts)-1 || directory {
			flags |= unix.O_DIRECTORY
		}
		next, openErr := unix.Openat(current, part, flags, 0)
		_ = unix.Close(current)
		if openErr != nil {
			return nil, openErr
		}
		current = next
	}
	return os.NewFile(uintptr(current), "diagnostic-evidence"), nil
}

func (f *fileQueries) readFile(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	input, err := decodeFileInput(raw, false)
	if err != nil {
		return nil, err
	}
	file, err := f.open(input.Path, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	text, truncated, err := readText(file, input.Limit)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Path      string `json:"path"`
		Text      string `json:"text"`
		Truncated bool   `json:"truncated"`
	}{input.Path, text, truncated})
}

func readText(file *os.File, limit int) (string, bool, error) {
	info, err := file.Stat()
	if err != nil {
		return "", false, err
	}
	if !info.Mode().IsRegular() {
		return "", false, errors.New("diagnostic file is not regular")
	}
	rawText, err := io.ReadAll(io.LimitReader(file, int64(limit+1)))
	if err != nil {
		return "", false, err
	}
	truncated := len(rawText) > limit
	if truncated {
		rawText = rawText[:limit]
		rawText = trimPartialRune(rawText)
	}
	if bytes.IndexByte(rawText, 0) >= 0 || !utf8.Valid(rawText) {
		return "", false, errors.New("diagnostic file is not UTF-8 text")
	}
	return string(rawText), truncated, nil
}

func trimPartialRune(raw []byte) []byte {
	for count := 0; count < utf8.UTFMax && len(raw) > 0; count++ {
		if utf8.Valid(raw) {
			return raw
		}
		raw = raw[:len(raw)-1]
	}
	return raw
}

func (f *fileQueries) listFiles(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	input, err := decodeFileInput(raw, true)
	if err != nil {
		return nil, err
	}
	dir, err := f.open(input.Path, true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	entries, err := dir.ReadDir(101)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	names := visibleFiles(entries)
	truncated := len(entries) > 100
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Path      string   `json:"path"`
		Entries   []string `json:"entries"`
		Truncated bool     `json:"truncated"`
	}{input.Path, names, truncated})
}

func visibleFiles(entries []os.DirEntry) []string {
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !allowedFileName(entry.Name()) || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := entry.Name()
		if entry.IsDir() {
			name += "/"
		}
		names = append(names, name)
	}
	if len(names) > 100 {
		names = names[:100]
	}
	sort.Strings(names)
	return names
}
