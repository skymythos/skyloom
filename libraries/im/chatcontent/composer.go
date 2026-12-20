// Package chatcontent composes ordered message bodies at producer boundaries.
// It does not choose an author, conversation, input interval or display host.
package chatcontent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	content "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

const (
	MaxUIBytes = 64 << 10
	MaxUIParts = 8
)

// Composer 将生产端已确定归属的文字与展示结果合为正式正文。
// AppendText("说明"), Present("call", ui), AppendText("结论") 保持三部分原序；
// 重复 Present 原位更新同一 Part，非法候选返回 false，不改变已有正文。
// 单个 Composer 由调用它的串行消息生命周期拥有，不在会话之间共享。
type Composer struct {
	parts     []content.Part
	textCount uint64
}

func (c *Composer) AppendText(text string) {
	if text == "" {
		return
	}
	if n := len(c.parts); n > 0 && c.parts[n-1].Type == content.TextPart {
		c.parts[n-1].Text += text
		return
	}
	c.textCount++
	c.parts = append(c.parts, content.Part{Type: content.TextPart, ID: "text-" + strconv.FormatUint(c.textCount, 10), Text: text})
}

func (c *Composer) Present(toolID string, candidate json.RawMessage) bool {
	if strings.TrimSpace(toolID) == "" || len(toolID) > 128 {
		return false
	}
	document, ok := Document(candidate)
	if !ok {
		return false
	}
	count := 0
	for i := range c.parts {
		part := &c.parts[i]
		if part.Type != content.UIPart {
			continue
		}
		count++
		if part.ToolCallID != toolID {
			continue
		}
		if !bytes.Equal(part.Candidate, document) {
			part.Candidate = document
			part.Revision++
		}
		return true
	}
	if count >= MaxUIParts {
		return false
	}
	identity := sha256.Sum256([]byte(toolID))
	c.parts = append(c.parts, content.Part{Type: content.UIPart, ID: "ui-" + hex.EncodeToString(identity[:]), Format: content.FusionUIFormat, Candidate: document, ToolCallID: toolID, Revision: 1})
	return true
}

func (c *Composer) RemoveUI(toolID string) {
	kept := c.parts[:0]
	for _, part := range c.parts {
		if part.Type != content.UIPart || part.ToolCallID != toolID {
			kept = append(kept, part)
		}
	}
	c.parts = kept
}

// Parts 返回独立快照，调用方修改切片或 JSON 都不会改变后续消息版本。
func (c *Composer) Parts() []content.Part { return Clone(c.parts) }

func Clone(parts []content.Part) []content.Part {
	if parts == nil {
		return nil
	}
	result := append([]content.Part{}, parts...)
	for i := range result {
		result[i].Candidate = append(json.RawMessage(nil), result[i].Candidate...)
	}
	return result
}

// Text 只提取真实文字 Part，用于兼容 text 字段、复制、搜索与模型上下文。
func Text(parts []content.Part) string {
	var result strings.Builder
	for _, part := range parts {
		if part.Type == content.TextPart {
			result.WriteString(part.Text)
		}
	}
	return result.String()
}

// FromResult 用于只具有最终文字与旧工具结果列表的生产入口。
// 工具产物发生在最终回复之前；已知交错顺序的入口直接使用 Composer。
func FromResult(text string, artifacts []content.Artifact) []content.Part {
	var result Composer
	for _, artifact := range artifacts {
		result.Present(artifact.ToolCallID, artifact.Candidate)
	}
	result.AppendText(text)
	return result.Parts()
}

func Artifacts(parts []content.Part) []content.Artifact {
	var result []content.Artifact
	for _, part := range parts {
		if part.Type == content.UIPart && part.Format == content.FusionUIFormat {
			result = append(result, content.Artifact{ToolCallID: part.ToolCallID, Candidate: append(json.RawMessage(nil), part.Candidate...)})
		}
	}
	return result
}
