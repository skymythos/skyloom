package agentsession

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// emitEvent 串行处理正文与事件边界，工具和权限不能越过此前的正文。
// 不等待未来 chunk：边界处将尚不能排除的凭据前缀保守脱敏。
func (at *activeTurn) emitEvent(event agentbotv1.Event) error {
	at.streamMu.Lock()
	defer at.streamMu.Unlock()
	if at.streamErr != nil {
		// 保留主会话为失败终态预留的输出机会，普通事件不能恢复。
		if event.Kind == "failed" {
			return at.emit(event)
		}
		return at.streamErr
	}
	if event.Kind == "message" {
		at.mu.Lock()
		if at.threadControlText != nil {
			at.threadControlText.WriteString(event.Text)
		}
		at.mu.Unlock()
		at.streamErr = at.emitMessage(at.redactMessageChunk(event.Text, false))
		return at.streamErr
	}
	if err := at.emitMessage(at.redactMessageChunk("", true)); err != nil {
		at.streamErr = err
		return err
	}
	if event.Kind == "tool" && event.ToolID != "" {
		at.mu.Lock()
		if at.toolStatuses == nil {
			at.toolStatuses = map[string]string{}
		}
		at.toolStatuses[event.ToolID] = event.Status
		at.collectToolContent(event)
		at.mu.Unlock()
	}
	if event.Kind == "completed" {
		at.mu.Lock()
		event.Text = at.message.String()
		at.mu.Unlock()
		if at.captureCompletedContent {
			var err error
			event, err = at.completedContent(event)
			if err != nil {
				return err
			}
		}
	}
	at.streamErr = at.emit(event)
	return at.streamErr
}

// 调用方持有 mu；主会话仅由 Runner 持久帧投影正文，Sidecar 才需要完整终态回执。
func (at *activeTurn) collectToolContent(event agentbotv1.Event) {
	if !at.captureCompletedContent {
		return
	}
	if event.Status == "failed" {
		at.content.RemoveUI(event.ToolID)
		return
	}
	if event.Status != "completed" {
		return
	}
	var data map[string]json.RawMessage
	if json.Unmarshal(sanitizeEvent(event, at.secrets).Data, &data) != nil {
		return
	}
	candidate, explicit := data["uiArtifact"]
	if !explicit {
		if data["content"] != nil || data["rawContent"] != nil || data["diffs"] != nil {
			at.content.RemoveUI(event.ToolID)
		}
		return
	}
	if !at.content.Present(event.ToolID, candidate) {
		at.content.RemoveUI(event.ToolID)
	}
}

func (at *activeTurn) completedContent(event agentbotv1.Event) (agentbotv1.Event, error) {
	at.mu.Lock()
	defer at.mu.Unlock()
	var data map[string]json.RawMessage
	if len(event.Data) == 0 || json.Unmarshal(event.Data, &data) != nil || data == nil {
		data = map[string]json.RawMessage{}
	}
	parts, err := json.Marshal(at.content.Parts())
	if err != nil {
		return event, err
	}
	data["content"] = parts
	event.Data, err = json.Marshal(data)
	return event, err
}

// 调用方持有 streamMu；只将成功发出的正文计入最终快照。
func (at *activeTurn) emitMessage(text string) error {
	if text == "" {
		return nil
	}
	if err := at.emit(agentbotv1.Event{Kind: "message", Text: text}); err != nil {
		return err
	}
	at.mu.Lock()
	at.message.WriteString(text)
	if at.captureCompletedContent {
		at.content.AppendText(text)
	}
	at.mu.Unlock()
	return nil
}

func streamSecretPatterns(secrets []string) []string {
	seen := make(map[string]bool)
	var patterns []string
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		encoded, _ := json.Marshal(secret)
		for _, value := range []string{secret, string(encoded[1 : len(encoded)-1])} {
			if !seen[value] {
				seen[value] = true
				patterns = append(patterns, value)
			}
		}
	}
	sort.Slice(patterns, func(i, j int) bool { return len(patterns[i]) > len(patterns[j]) })
	return patterns
}

func (at *activeTurn) redactMessageChunk(chunk string, boundary bool) string {
	at.mu.Lock()
	defer at.mu.Unlock()
	remaining := at.pendingMessage + chunk
	at.pendingMessage = ""
	if !at.streamPatternsReady {
		at.streamPatterns = streamSecretPatterns(at.secrets)
		at.streamPatternsReady = true
	}
	patterns := at.streamPatterns
	var out strings.Builder
	for remaining != "" {
		matched := false
		for _, pattern := range patterns {
			if strings.HasPrefix(remaining, pattern) {
				out.WriteString("[REDACTED]")
				remaining = remaining[len(pattern):]
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		for _, pattern := range patterns {
			if strings.HasPrefix(pattern, remaining) {
				if boundary {
					out.WriteString("[REDACTED]")
				} else {
					at.pendingMessage = remaining
				}
				return out.String()
			}
		}
		// ACP 文本为 UTF-8；保留不完整 rune，保证每个 JSON 事件独立有效。
		if !utf8.FullRuneInString(remaining) && !boundary {
			at.pendingMessage = remaining
			break
		}
		r, size := utf8.DecodeRuneInString(remaining)
		out.WriteRune(r)
		remaining = remaining[size:]
	}
	return out.String()
}
