package taskworkspace

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Reference 固定选区字节和来源版本。inputs 属 Task；code/artifacts 属 Target 的 stage。
// Target 同时冻结这次聊天的执行绑定，后续文件变化不能替换 Content。
type Reference struct {
	Target      Scope  `json:"target"`
	Area        string `json:"area"`
	Path        string `json:"path"`
	Revision    string `json:"revision"`
	Content     string `json:"content"`
	SHA256      string `json:"sha256"`
	StartLine   int    `json:"startLine,omitempty"`
	EndLine     int    `json:"endLine,omitempty"`
	UseSnapshot bool   `json:"useSnapshot,omitempty"`
	Unsaved     bool   `json:"unsaved,omitempty"`
}

func (r Reference) Valid() bool {
	if !r.Target.Valid() || !validReferenceArea(r.Area) || !validReferencePath(r.Path) || !validReferenceContent(r) || !validReferenceLines(r.StartLine, r.EndLine) {
		return false
	}
	digest := sha256.Sum256([]byte(r.Content))
	return r.SHA256 == hex.EncodeToString(digest[:])
}
func validReferenceArea(area string) bool {
	return area == "inputs" || area == "code" || area == "artifacts"
}
func validReferencePath(value string) bool {
	return value != "" && len(value) <= 4096 && filepath.IsLocal(value) && path.Clean(value) == value && !strings.ContainsAny(value, "\\\x00")
}
func validReferenceContent(r Reference) bool {
	if len(r.Revision) != 64 || len(r.Content) > 24<<10 || !utf8.ValidString(r.Content) || strings.ContainsRune(r.Content, 0) {
		return false
	}
	_, err := hex.DecodeString(r.Revision)
	return err == nil
}
func validReferenceLines(start, end int) bool {
	return start >= 0 && end >= start && (start == 0) == (end == 0)
}

// ValidateReferences 限制总材料预算，并拒绝将旧 stage 的选区静默发送给当前 stage。
func ValidateReferences(references []Reference, target Scope) bool {
	if len(references) > 8 {
		return false
	}
	bytes := 0
	for _, reference := range references {
		if !reference.Valid() || reference.Target != target {
			return false
		}
		bytes += len(reference.Content)
	}
	return bytes <= 64<<10
}
