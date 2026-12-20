package acpbot

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	acp "github.com/coder/acp-go-sdk"
)

const toolDisplayLimit = 64 << 10

type toolDiff struct {
	Path    string `json:"path"`
	OldText string `json:"oldText,omitempty"`
	NewText string `json:"newText"`
}

type toolDisplay struct {
	UIArtifact  json.RawMessage     `json:"uiArtifact,omitempty"`
	Kind        string              `json:"kind,omitempty"`
	Input       string              `json:"input"`
	Content     string              `json:"content"`
	Diffs       []toolDiff          `json:"diffs"`
	TerminalIDs []string            `json:"terminalIds"`
	Locations   []map[string]string `json:"locations"`
	Truncated   bool                `json:"truncated"`
}

type toolTruncation struct{ Input, Output, Locations bool }

func (d *toolDisplay) ensureSlices() {
	if d.Diffs == nil {
		d.Diffs = []toolDiff{}
	}
	if d.TerminalIDs == nil {
		d.TerminalIDs = []string{}
	}
	if d.Locations == nil {
		d.Locations = []map[string]string{}
	}
}

type toolBudget struct {
	remaining int
	nodes     int
	truncated bool
	secrets   []string
}

// take 先对完整字段脱敏，再按 UTF-8 边界截断，避免泄露被截断凭据的前缀。
func (b *toolBudget) take(value string) string {
	value = redact(value, b.secrets)
	if len(value) <= b.remaining {
		b.remaining -= len(value)
		return value
	}
	end := b.remaining
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	b.truncated = true
	b.remaining -= end
	return value[:end]
}

// mergeToolData 将 ACP 的稀疏更新合并为有界展示快照；raw 仅作标准内容的补充。
func mergeToolData(previous json.RawMessage, truncation toolTruncation, kind acp.ToolKind, content []acp.ToolCallContent, locations []acp.ToolCallLocation, input, output any, secrets []string) (json.RawMessage, toolTruncation) {
	var data toolDisplay
	_ = json.Unmarshal(previous, &data)
	if kind != "" {
		data.Kind = string(kind)
	}
	if input != nil {
		data.Input, truncation.Input = rawDisplayText(input, secrets)
	}
	if content != nil {
		data.UIArtifact = nil
		for _, item := range content {
			if item.Content != nil && item.Content.Content.Text != nil {
				data.UIArtifact = completeUIArtifact(item.Content.Content.Text.Text, secrets)
				if data.UIArtifact != nil {
					break
				}
			}
		}
		data.Truncated = false
		data.applyContent(content)
		truncation.Output = data.Truncated
	}
	if output != nil && !displayableToolContent(content) {
		data.UIArtifact = completeUIArtifact(rawToolText(output), secrets)
		data.Content, truncation.Output = rawDisplayText(output, secrets)
		data.Diffs = nil
		data.TerminalIDs = nil
	}
	if locations != nil {
		data.Truncated = false
		data.setLocations(locations)
		truncation.Locations = data.Truncated
	}
	truncation = data.bound(secrets, truncation)
	data.ensureSlices()
	encoded, _ := json.Marshal(data)
	return encoded, truncation
}

func (d *toolDisplay) setLocations(locations []acp.ToolCallLocation) {
	d.Locations = nil
	if len(locations) > 100 {
		locations = locations[:100]
		d.Truncated = true
	}
	for _, location := range locations {
		if location.Path != "" {
			d.Locations = append(d.Locations, map[string]string{"path": location.Path})
		}
	}
}

func (d *toolDisplay) applyContent(content []acp.ToolCallContent) {
	var text []string
	d.Diffs, d.TerminalIDs = nil, nil
	for index, item := range content {
		if index >= 1024 {
			d.Truncated = true
			break
		}
		if item.Content != nil && item.Content.Content.Text != nil {
			text = append(text, item.Content.Content.Text.Text)
		}
		d.addDiff(item.Diff)
		d.addTerminal(item.Terminal)
	}
	d.Content = strings.Join(text, "\n")
}

func (d *toolDisplay) addDiff(item *acp.ToolCallContentDiff) {
	if item == nil {
		return
	}
	if len(d.Diffs) >= 100 {
		d.Truncated = true
		return
	}
	diff := toolDiff{Path: item.Path, NewText: item.NewText}
	if item.OldText != nil {
		diff.OldText = *item.OldText
	}
	d.Diffs = append(d.Diffs, diff)
}

func (d *toolDisplay) addTerminal(item *acp.ToolCallContentTerminal) {
	if item == nil {
		return
	}
	if len(d.TerminalIDs) >= 32 {
		d.Truncated = true
		return
	}
	d.TerminalIDs = append(d.TerminalIDs, item.TerminalId)
}

func displayableToolContent(content []acp.ToolCallContent) bool {
	for _, item := range content {
		if item.Diff != nil || item.Terminal != nil {
			return true
		}
		if item.Content != nil && item.Content.Content.Text != nil && item.Content.Content.Text.Text != "" {
			return true
		}
	}
	return false
}

func (d *toolDisplay) bound(secrets []string, truncation toolTruncation) toolTruncation {
	b := &toolBudget{remaining: 16 << 10, secrets: secrets}
	d.Input = b.take(d.Input)
	truncation.Input = truncation.Input || b.truncated
	b.truncated = false
	b.remaining = toolDisplayLimit - len(d.Input)
	d.Kind = b.take(d.Kind)
	d.Content = b.take(d.Content)
	for i := range d.Diffs {
		diff := &d.Diffs[i]
		diff.Path, diff.OldText, diff.NewText = b.take(diff.Path), b.take(diff.OldText), b.take(diff.NewText)
	}
	for i := range d.TerminalIDs {
		d.TerminalIDs[i] = b.take(d.TerminalIDs[i])
	}
	truncation.Output = truncation.Output || b.truncated
	b.truncated = false
	for _, location := range d.Locations {
		location["path"] = b.take(location["path"])
	}
	truncation.Locations = truncation.Locations || b.truncated
	d.Truncated = truncation.Input || truncation.Output || truncation.Locations
	return truncation
}

// rawDisplayText 在 JSON 格式化前限制结构大小并清除媒体载荷，避免复制巨大的原生结果。
func rawDisplayText(raw any, secrets []string) (string, bool) {
	b := &toolBudget{remaining: toolDisplayLimit, nodes: 1024, secrets: secrets}
	normalized := boundedToolRaw(rawDisplaySource(raw), b, 0)
	return rawToolText(normalized), b.truncated
}

// rawDisplaySource 先选择展示内容，避免无关 details 或元数据抢占错误正文的预算。
func rawDisplaySource(raw any) any {
	value, ok := raw.(map[string]any)
	if !ok {
		return raw
	}
	if content, ok := value["content"].([]any); ok && len(content) > 0 {
		return content
	}
	if value["error"] != nil {
		return value["error"]
	}
	if result, ok := value["result"].(map[string]any); ok {
		return rawDisplaySource(result)
	}
	return raw
}

// rawToolText 兼容 Pi/Claude 内容块与 Codex MCP result；媒体块只保留类型提示。
func rawToolText(raw any) string {
	switch value := raw.(type) {
	case string:
		return value
	case []any:
		if len(value) > 0 {
			return rawToolBlocks(value)
		}
	case map[string]any:
		if content, ok := value["content"].([]any); ok && len(content) > 0 {
			return rawToolBlocks(content)
		}
		if result, ok := value["result"].(map[string]any); ok && value["error"] == nil {
			return rawToolText(result)
		}
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return fmt.Sprintf("[unavailable tool data: %T]", raw)
	}
	return string(encoded)
}

func rawToolBlocks(blocks []any) string {
	text := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if value, ok := block.(map[string]any); ok && value["type"] == "text" {
			if part, ok := value["text"].(string); ok {
				text = append(text, part)
				continue
			}
		}
		encoded, _ := json.Marshal(block)
		text = append(text, string(encoded))
	}
	return strings.Join(text, "\n")
}

func (b *toolBudget) exhausted() bool { return b.remaining <= 0 || b.nodes <= 0 }

func boundedToolRaw(raw any, b *toolBudget, depth int) any {
	if depth > 20 || b.exhausted() {
		b.truncated = true
		return "[omitted]"
	}
	b.nodes--
	switch value := raw.(type) {
	case string:
		return b.take(value)
	case map[string]any:
		return boundedToolMap(value, b, depth)
	case []any:
		result := make([]any, 0, min(len(value), 100))
		for i, item := range value {
			if i >= 100 || b.exhausted() {
				b.truncated = true
				break
			}
			result = append(result, boundedToolRaw(item, b, depth+1))
		}
		return result
	default:
		return raw
	}
}

func boundedToolMap(value map[string]any, b *toolBudget, depth int) any {
	if kind, _ := value["type"].(string); kind == "image" || kind == "audio" {
		b.truncated = true
		return "[" + kind + " omitted]"
	}
	result := make(map[string]any, min(len(value), 100))
	keys := make([]string, 0, len(value))
	for key := range value {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		item := value[key]
		if len(result) >= 100 || b.exhausted() {
			b.truncated = true
			break
		}
		result[b.take(key)] = boundedToolRaw(item, b, depth+1)
	}
	return result
}

func redact(value string, secrets []string) string {
	for _, secret := range secrets {
		value = strings.ReplaceAll(value, secret, "[REDACTED]")
		if encoded, err := json.Marshal(secret); err == nil && len(encoded) >= 2 {
			value = strings.ReplaceAll(value, string(encoded[1:len(encoded)-1]), "[REDACTED]")
		}
	}
	return value
}
