package localimport

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

type codexSessionParser struct {
	sessionID     string
	cwd           string
	metaTimestamp string
	lastTimestamp string
	responseMsgs  []SessionMessage
	eventMsgs     []SessionMessage
	simpleMsgs    []SessionMessage
}

type codexJSONLRow struct {
	Type      string          `json:"type"`
	Timestamp string          `json:"timestamp"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	Payload   json.RawMessage `json:"payload"`
}

func scanCodexSessions(opts ScanOptions, m *Manifest, stop func() bool) []scannedSession {
	if strings.TrimSpace(opts.Paths.Codex) == "" {
		return nil
	}
	var files []string
	collectSessionJSONLFiles(filepath.Join(opts.Paths.Codex, "sessions"), 0, maxSessionScanDepth, true, m, &files, stop)
	collectSessionJSONLFiles(filepath.Join(opts.Paths.Codex, "archived_sessions"), 0, 1, true, m, &files, stop)
	var out []scannedSession
	for _, path := range files {
		if stop() {
			break
		}
		if parsed, ok := parseCodexSessionFile(path, opts); ok {
			out = append(out, parsed)
		}
	}
	return out
}

func parseCodexSessionFile(path string, opts ScanOptions) (scannedSession, bool) {
	var p codexSessionParser
	info, ok := readJSONLLines(path, p.consumeLine)
	if !ok {
		return scannedSession{}, false
	}
	msgs := p.messages()
	sessionID := p.sessionID
	if sessionID == "" {
		sessionID = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	return finalizeScannedSession("codex", info, opts, sessionID, p.cwd, "", p.metaTimestamp, p.lastTimestamp, msgs)
}

func (p *codexSessionParser) consumeLine(line []byte) {
	var row codexJSONLRow
	if json.Unmarshal(line, &row) != nil {
		return
	}
	if row.Timestamp != "" {
		p.lastTimestamp = row.Timestamp
	}
	switch row.Type {
	case "session_meta":
		p.consumeMeta(row.Payload)
	case "response_item":
		p.consumeResponseItem(row.Timestamp, row.Payload)
	case "event_msg":
		p.consumeEventMsg(row.Timestamp, row.Payload)
	default:
		p.consumeSimpleRow(row)
	}
}

func (p *codexSessionParser) consumeMeta(payload json.RawMessage) {
	var meta struct {
		ID        string `json:"id"`
		Cwd       string `json:"cwd"`
		Timestamp string `json:"timestamp"`
	}
	if json.Unmarshal(payload, &meta) != nil {
		return
	}
	if meta.ID != "" {
		p.sessionID = meta.ID
	}
	if meta.Cwd != "" {
		p.cwd = meta.Cwd
	}
	if meta.Timestamp != "" {
		p.metaTimestamp = meta.Timestamp
	}
}

func (p *codexSessionParser) consumeResponseItem(timestamp string, payload json.RawMessage) {
	var item struct {
		Type    string          `json:"type"`
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(payload, &item) != nil || item.Type != "message" {
		return
	}
	if item.Role != "user" && item.Role != "assistant" {
		return
	}
	text := extractCodexContentText(item.Content)
	if text == "" || (item.Role == "user" && isCodexInjectedInstruction(text)) {
		return
	}
	p.responseMsgs = append(p.responseMsgs, SessionMessage{Role: item.Role, Text: text, CreatedAt: timestamp})
}

func (p *codexSessionParser) consumeEventMsg(timestamp string, payload json.RawMessage) {
	var ev struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if json.Unmarshal(payload, &ev) != nil {
		return
	}
	text := strings.TrimSpace(ev.Message)
	if text == "" {
		return
	}
	if ev.Type == "user_message" && !isCodexInjectedInstruction(text) {
		p.eventMsgs = append(p.eventMsgs, SessionMessage{Role: "user", Text: text, CreatedAt: timestamp})
	} else if ev.Type == "agent_message" {
		p.eventMsgs = append(p.eventMsgs, SessionMessage{Role: "assistant", Text: text, CreatedAt: timestamp})
	}
}

func (p *codexSessionParser) consumeSimpleRow(row codexJSONLRow) {
	if row.Role != "user" && row.Role != "assistant" {
		return
	}
	text := extractCodexContentText(row.Content)
	if text == "" || (row.Role == "user" && isCodexInjectedInstruction(text)) {
		return
	}
	p.simpleMsgs = append(p.simpleMsgs, SessionMessage{Role: row.Role, Text: text, CreatedAt: row.Timestamp})
}

func (p *codexSessionParser) messages() []SessionMessage {
	if len(p.responseMsgs) > 0 {
		return p.responseMsgs
	}
	if len(p.eventMsgs) > 0 {
		return p.eventMsgs
	}
	return p.simpleMsgs
}

func extractCodexContentText(raw json.RawMessage) string {
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return strings.TrimSpace(single)
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var chunks []string
	for _, p := range parts {
		if p.Type != "input_text" && p.Type != "output_text" && p.Type != "text" {
			continue
		}
		if trimmed := strings.TrimSpace(p.Text); trimmed != "" {
			chunks = append(chunks, trimmed)
		}
	}
	return strings.TrimSpace(strings.Join(chunks, "\n"))
}

func isCodexInjectedInstruction(text string) bool {
	trimmed := strings.TrimSpace(text)
	for _, prefix := range []string{
		"<environment_context>",
		"<AGENTS.md>",
		"<permissions instructions>",
		"# AGENTS.md instructions",
		"# Context from my IDE setup",
	} {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}
