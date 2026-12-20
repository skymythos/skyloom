package localimport

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxScannedSessions     = 30
	maxSessionMessages     = 80
	maxSessionMessageBytes = 16 << 10
	maxSessionTotalBytes   = 128 << 10
	maxSessionLineBytes    = 1 << 20
	maxSessionScanDepth    = 4
)

type SessionMessage struct {
	Role      string `json:"role"`
	Text      string `json:"text"`
	CreatedAt string `json:"createdAt,omitempty"`
}

type Session struct {
	SessionID    string           `json:"sessionId,omitempty"`
	Title        string           `json:"title,omitempty"`
	Cwd          string           `json:"cwd,omitempty"`
	UpdatedAt    string           `json:"updatedAt,omitempty"`
	MessageCount int              `json:"messageCount"`
	Truncated    bool             `json:"truncated,omitempty"`
	Messages     []SessionMessage `json:"messages"`
}

type scannedSession struct {
	item    Item
	sortAt  time.Time
	modTime time.Time
}

func scanSessions(opts ScanOptions, m *Manifest, add func(Item, []byte), stop func() bool) {
	if stop() {
		return
	}
	found := scanCodexSessions(opts, m, stop)
	if !stop() {
		found = append(found, scanClaudeSessions(opts, m, stop)...)
	}
	if len(found) == 0 {
		return
	}
	sortScannedSessions(found)
	if len(found) > maxScannedSessions {
		found = found[:maxScannedSessions]
	}
	for _, entry := range found {
		if stop() {
			return
		}
		if digest, err := sessionDigestBytes(entry.item); err == nil {
			add(entry.item, digest)
		}
	}
}

func sortScannedSessions(found []scannedSession) {
	sort.SliceStable(found, func(i, j int) bool {
		if !found[i].sortAt.Equal(found[j].sortAt) {
			return found[i].sortAt.After(found[j].sortAt)
		}
		if !found[i].modTime.Equal(found[j].modTime) {
			return found[i].modTime.After(found[j].modTime)
		}
		return found[i].item.ID < found[j].item.ID
	})
}

func sessionDigestBytes(item Item) ([]byte, error) {
	payload := struct {
		Source    string   `json:"source"`
		SessionID string   `json:"sessionId,omitempty"`
		Title     string   `json:"title,omitempty"`
		Cwd       string   `json:"cwd,omitempty"`
		Session   *Session `json:"session"`
	}{
		Source:    item.Source,
		SessionID: item.Session.SessionID,
		Title:     item.Session.Title,
		Cwd:       item.Session.Cwd,
		Session:   item.Session,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(encoded)
	return sum[:], nil
}

func collectSessionJSONLFiles(root string, depth, maxDepth int, allowNested bool, m *Manifest, out *[]string, stop func() bool) {
	if stop() || depth > maxDepth {
		return
	}
	entries, ok := readSafeSessionDir(root, m)
	if !ok {
		return
	}
	for _, entry := range entries {
		if stop() {
			return
		}
		visitSessionDirEntry(root, entry, depth, maxDepth, allowNested, m, out, stop)
	}
}

func visitSessionDirEntry(root string, entry os.DirEntry, depth, maxDepth int, allowNested bool, m *Manifest, out *[]string, stop func() bool) {
	if entry.Type()&os.ModeSymlink != 0 {
		return
	}
	full := filepath.Join(root, entry.Name())
	if entry.IsDir() {
		if allowNested || depth == 0 {
			collectSessionJSONLFiles(full, depth+1, maxDepth, allowNested, m, out, stop)
		}
		return
	}
	if strings.HasSuffix(strings.ToLower(entry.Name()), ".jsonl") {
		*out = append(*out, full)
	}
}

func readSafeSessionDir(root string, m *Manifest) ([]os.DirEntry, bool) {
	info, err := os.Lstat(root)
	if err != nil {
		if !os.IsNotExist(err) {
			m.Warnings = append(m.Warnings, "无法读取历史会话目录")
		}
		return nil, false
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, false
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		m.Warnings = append(m.Warnings, "无法读取历史会话目录")
		return nil, false
	}
	return entries, true
}

func closeReadHandle(c io.Closer) {
	if err := c.Close(); err != nil {
		slog.Debug("close localimport handle failed", "error", err)
	}
}

func readJSONLLines(path string, handle func([]byte)) (os.FileInfo, bool) {
	root, f, info, ok := openSafeSessionFile(path)
	if !ok {
		return nil, false
	}
	defer func() {
		closeReadHandle(f)
		closeReadHandle(root)
	}()
	scanSessionLines(f, handle)
	return info, true
}

func openSafeSessionFile(path string) (*os.Root, *os.File, os.FileInfo, bool) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, nil, nil, false
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, nil, nil, false
	}
	f, err := root.Open(filepath.Base(path))
	if err != nil {
		closeReadHandle(root)
		return nil, nil, nil, false
	}
	return root, f, info, true
}

func scanSessionLines(f *os.File, handle func([]byte)) {
	reader := bufio.NewReaderSize(io.LimitReader(f, maxRead), 64<<10)
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 && len(line) <= maxSessionLineBytes {
			if trimmed := strings.TrimSpace(string(line)); trimmed != "" {
				handle([]byte(trimmed))
			}
		}
		if readErr != nil {
			break
		}
	}
}

func finalizeScannedSession(
	source string,
	info os.FileInfo,
	opts ScanOptions,
	sessionID, cwd, preferredTitle, firstTimestamp, lastTimestamp string,
	rawMsgs []SessionMessage,
) (scannedSession, bool) {
	if !opts.IncludeGlobal && len(opts.ProjectDirs) > 0 && !sessionMatchesProjectDirs(cwd, opts.ProjectDirs) {
		return scannedSession{}, false
	}
	title := resolveSessionTitle(preferredTitle, sessionID, rawMsgs)
	if title == "" {
		return scannedSession{}, false
	}
	messages, truncated := boundSessionMessages(rawMsgs)
	updatedAtStr, sortAt := resolveSessionTime(lastTimestamp, firstTimestamp, info)
	cleanCwd, projectName := normalizeSessionCwd(cwd)
	item := Item{
		Kind: "session", Source: source, Name: title, Scope: ScopeGlobal,
		ProjectName: projectName, ProjectPath: cleanCwd,
		Session: &Session{
			SessionID: sessionID, Title: title, Cwd: cleanCwd, UpdatedAt: updatedAtStr,
			MessageCount: len(messages), Truncated: truncated, Messages: messages,
		},
	}
	return scannedSession{item: item, sortAt: sortAt, modTime: info.ModTime().UTC()}, true
}

func resolveSessionTitle(preferredTitle, sessionID string, rawMsgs []SessionMessage) string {
	firstUser := ""
	for _, msg := range rawMsgs {
		if msg.Role == "user" && strings.TrimSpace(msg.Text) != "" {
			firstUser = msg.Text
			break
		}
	}
	if firstUser == "" {
		return ""
	}
	if title := strings.TrimSpace(preferredTitle); title != "" {
		return title
	}
	if compact := compactSessionTitle(firstUser, 60); compact != "" {
		return compact
	}
	return sessionID
}

func normalizeSessionCwd(cwd string) (string, string) {
	if strings.TrimSpace(cwd) == "" {
		return "", ""
	}
	cleanCwd := filepath.Clean(cwd)
	if cleanCwd == "." || cleanCwd == string(filepath.Separator) {
		return cleanCwd, ""
	}
	return cleanCwd, filepath.Base(cleanCwd)
}

func normalizeEvalPath(p string) string {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return resolved
	}
	return clean
}

func sessionMatchesProjectDirs(cwd string, projectDirs []string) bool {
	if strings.TrimSpace(cwd) == "" {
		return false
	}
	cwdCandidates := []string{filepath.Clean(cwd), normalizeEvalPath(cwd)}
	for _, dir := range projectDirs {
		dirCandidates := []string{filepath.Clean(dir), normalizeEvalPath(dir)}
		if anyPathMatches(cwdCandidates, dirCandidates) {
			return true
		}
	}
	return false
}

func anyPathMatches(cwdCandidates, dirCandidates []string) bool {
	for _, c := range cwdCandidates {
		for _, d := range dirCandidates {
			if c == d {
				return true
			}
			rel, err := filepath.Rel(d, c)
			if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}

func boundSessionMessages(raw []SessionMessage) ([]SessionMessage, bool) {
	truncated := false
	normalized := make([]SessionMessage, 0, len(raw))
	for _, msg := range raw {
		text := strings.TrimSpace(msg.Text)
		if text == "" {
			continue
		}
		if len(text) > maxSessionMessageBytes {
			text = truncateUTF8Bytes(text, maxSessionMessageBytes)
			truncated = true
		}
		normalized = append(normalized, SessionMessage{Role: msg.Role, Text: text, CreatedAt: strings.TrimSpace(msg.CreatedAt)})
	}
	if len(normalized) > maxSessionMessages {
		normalized = normalized[len(normalized)-maxSessionMessages:]
		truncated = true
	}
	total, keepFrom := 0, len(normalized)
	for i, msg := range slices.Backward(normalized) {
		msgBytes := len(msg.Text) + len(msg.Role) + len(msg.CreatedAt)
		if total+msgBytes > maxSessionTotalBytes && i < len(normalized)-1 {
			truncated = true
			break
		}
		total += msgBytes
		keepFrom = i
	}
	return normalized[keepFrom:], truncated
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.ValidString(s[:cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}

func compactSessionTitle(text string, maxRunes int) string {
	joined := strings.Join(strings.Fields(text), " ")
	runes := []rune(joined)
	if len(runes) <= maxRunes {
		return joined
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

func resolveSessionTime(lastTS, firstTS string, info os.FileInfo) (string, time.Time) {
	for _, raw := range []string{lastTS, firstTS} {
		if t, ok := parseSessionTimestamp(raw); ok {
			return t.UTC().Format(time.RFC3339), t.UTC()
		}
	}
	mod := info.ModTime().UTC()
	return mod.Format(time.RFC3339), mod
}

func parseSessionTimestamp(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
