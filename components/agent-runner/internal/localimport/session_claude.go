package localimport

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

type claudeSessionParser struct {
	sessionID     string
	cwd           string
	customTitle   string
	summaryTitle  string
	firstTime     string
	lastTimestamp string
	msgs          []SessionMessage
}

type claudeJSONLRow struct {
	Type        string          `json:"type"`
	SessionID   string          `json:"sessionId"`
	Cwd         string          `json:"cwd"`
	Timestamp   string          `json:"timestamp"`
	IsMeta      bool            `json:"isMeta"`
	IsSidechain bool            `json:"isSidechain"`
	CustomTitle string          `json:"customTitle"`
	Summary     string          `json:"summary"`
	Message     json.RawMessage `json:"message"`
}

func scanClaudeSessions(opts ScanOptions, m *Manifest, stop func() bool) []scannedSession {
	if strings.TrimSpace(opts.Paths.Claude) == "" {
		return nil
	}
	var files []string
	collectSessionJSONLFiles(filepath.Join(opts.Paths.Claude, "projects"), 0, 2, false, m, &files, stop)
	var out []scannedSession
	for _, path := range files {
		if stop() {
			break
		}
		if strings.HasPrefix(filepath.Base(path), "agent-") {
			continue
		}
		if parsed, ok := parseClaudeSessionFile(path, opts); ok {
			out = append(out, parsed)
		}
	}
	return out
}

func parseClaudeSessionFile(path string, opts ScanOptions) (scannedSession, bool) {
	var p claudeSessionParser
	info, ok := readJSONLLines(path, p.consumeLine)
	if !ok {
		return scannedSession{}, false
	}
	sessionID := p.sessionID
	if sessionID == "" {
		sessionID = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	title := p.customTitle
	if title == "" {
		title = p.summaryTitle
	}
	return finalizeScannedSession("claude", info, opts, sessionID, p.cwd, title, p.firstTime, p.lastTimestamp, p.msgs)
}

func (p *claudeSessionParser) consumeLine(line []byte) {
	var row claudeJSONLRow
	if json.Unmarshal(line, &row) != nil || row.IsMeta || row.IsSidechain {
		return
	}
	p.recordRowMeta(row)
	switch row.Type {
	case "custom-title":
		if t := strings.TrimSpace(row.CustomTitle); t != "" {
			p.customTitle = t
		}
	case "summary":
		if s := strings.TrimSpace(row.Summary); s != "" {
			p.summaryTitle = s
		}
	case "user", "assistant":
		p.consumeMessageRow(row)
	}
}

func (p *claudeSessionParser) recordRowMeta(row claudeJSONLRow) {
	if row.SessionID != "" && p.sessionID == "" {
		p.sessionID = row.SessionID
	}
	if row.Cwd != "" && p.cwd == "" {
		p.cwd = row.Cwd
	}
	if row.Timestamp == "" {
		return
	}
	if p.firstTime == "" {
		p.firstTime = row.Timestamp
	}
	p.lastTimestamp = row.Timestamp
}

func (p *claudeSessionParser) consumeMessageRow(row claudeJSONLRow) {
	var msg struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(row.Message, &msg) != nil {
		return
	}
	role := msg.Role
	if role == "" {
		role = row.Type
	}
	if role != "user" && role != "assistant" {
		return
	}
	text := extractClaudeContentText(msg.Content)
	if text == "" || isClaudeInternalTagOnly(text) {
		return
	}
	p.msgs = append(p.msgs, SessionMessage{Role: role, Text: text, CreatedAt: row.Timestamp})
}

func extractClaudeContentText(raw json.RawMessage) string {
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return strings.TrimSpace(single)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var chunks []string
	for _, b := range blocks {
		if b.Type != "text" {
			continue
		}
		if trimmed := strings.TrimSpace(b.Text); trimmed != "" {
			chunks = append(chunks, trimmed)
		}
	}
	return strings.TrimSpace(strings.Join(chunks, "\n"))
}

func isClaudeInternalTagOnly(text string) bool {
	trimmed := strings.TrimSpace(text)
	for _, prefix := range []string{"<command-name>", "<local-command-stdout>", "<local-command-caveat>"} {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}
