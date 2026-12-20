package chatcontent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	content "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

// ErrInvalidCheckpoint 表示不受支持或损坏的生产端正文检查点。
var ErrInvalidCheckpoint = errors.New("invalid chat content checkpoint")

// ComposerCheckpoint 保存生产端的可恢复状态，不作为客户端提交正文的写接口。
// TextCount 必须保留，否则删除工具 Part 后继续追加可能复用历史文字身份。
type ComposerCheckpoint struct {
	Version   int            `json:"version"`
	TextCount uint64         `json:"textCount"`
	Parts     []content.Part `json:"parts"`
}

// Checkpoint 返回独立的版本化状态；改变它不影响当前 Composer。
func (c *Composer) Checkpoint() ComposerCheckpoint {
	return ComposerCheckpoint{Version: 1, TextCount: c.textCount, Parts: c.Parts()}
}

// RestoreComposer 校验并恢复同一生产端的检查点，保留 Part 身份及工具修订。
// 未知版本、重复身份或非法 UI 返回 ErrInvalidCheckpoint，不能静默清空正文。
func RestoreComposer(state ComposerCheckpoint) (Composer, error) {
	if state.Version != 1 {
		return Composer{}, ErrInvalidCheckpoint
	}
	validator := checkpointValidator{ids: map[string]bool{}, tools: map[string]bool{}}
	for _, part := range state.Parts {
		if !validator.accept(part) {
			return Composer{}, ErrInvalidCheckpoint
		}
	}
	if validator.lastText != state.TextCount || len(validator.tools) > MaxUIParts {
		return Composer{}, ErrInvalidCheckpoint
	}
	return Composer{parts: Clone(state.Parts), textCount: state.TextCount}, nil
}

type checkpointValidator struct {
	ids, tools map[string]bool
	lastText   uint64
}

func (v *checkpointValidator) accept(part content.Part) bool {
	if part.ID == "" || v.ids[part.ID] {
		return false
	}
	v.ids[part.ID] = true
	if part.Type == content.TextPart {
		n, err := strconv.ParseUint(strings.TrimPrefix(part.ID, "text-"), 10, 64)
		if !validCheckpointText(part, n, v.lastText, err) {
			return false
		}
		v.lastText = n
		return true
	}
	if !validCheckpointUI(part) || v.tools[part.ToolCallID] {
		return false
	}
	v.tools[part.ToolCallID] = true
	return true
}

func validCheckpointText(part content.Part, count, previous uint64, err error) bool {
	return err == nil && count == previous+1 && part.ID == "text-"+strconv.FormatUint(count, 10) && part.Text != ""
}

func validCheckpointUI(part content.Part) bool {
	if part.Type != content.UIPart || part.Format != content.FusionUIFormat || part.Revision == 0 || strings.TrimSpace(part.ToolCallID) == "" || len(part.ToolCallID) > 128 {
		return false
	}
	id := sha256.Sum256([]byte(part.ToolCallID))
	document, ok := Document(part.Candidate)
	return ok && part.ID == "ui-"+hex.EncodeToString(id[:]) && bytes.Equal(document, part.Candidate)
}
