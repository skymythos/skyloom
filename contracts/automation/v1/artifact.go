package automation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// ResultField 和 FilesField 是未声明输出的 WorkNode 的隐式输出字段。
const (
	ResultField = "result"
	FilesField  = "files"
)

// ResultLimit 是 {"result": ...} 序列化后的字节上限。
// 它比 ValidateValues 的 64 KiB 上限小，为 files 留出空间。
const ResultLimit = 48 << 10

// ArtifactRef 指向一个已上传的产物文件。字段名与 console 一致。
type ArtifactRef struct {
	URI       string `json:"uri"`
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	SizeBytes int64  `json:"sizeBytes"`
	SHA256    string `json:"sha256"`
}

var artifactDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidArtifactRef 检查 URI、文件名、摘要和大小。
func ValidArtifactRef(ref ArtifactRef) error {
	if !strings.HasPrefix(ref.URI, "s3://") {
		return fmt.Errorf("artifact uri must start with s3://")
	}
	if ref.Name == "" || ref.Name == "." || ref.Name == ".." || strings.ContainsAny(ref.Name, `/\`) {
		return fmt.Errorf("artifact name must be a plain file name")
	}
	if !artifactDigest.MatchString(ref.SHA256) {
		return fmt.Errorf("artifact sha256 must be 64 lowercase hex characters")
	}
	if ref.SizeBytes < 0 {
		return fmt.Errorf("artifact size must not be negative")
	}
	return nil
}

// EffectiveOutputs 返回节点实际生效的输出字段。
// 节点没有声明输出时，返回隐式的 result 和 files。
func EffectiveOutputs(node Node) []Field {
	if len(node.Outputs) > 0 {
		return node.Outputs
	}
	return []Field{
		{Name: ResultField, Type: "string", Required: true},
		{Name: FilesField, Type: FileType},
	}
}

// FileType 是文件字段的类型。
const FileType = "file[]"

// NodeDeclaresFiles 报告节点是否显式声明了文件：有 file[] 输入，或者声明的输出中有 file[] 字段。
// 这样的节点需要产物存储。没有声明输出的节点有隐式的 files 输出：它是可选的，不算声明。
func NodeDeclaresFiles(node Node) bool {
	for _, field := range node.Inputs {
		if field.Type == FileType {
			return true
		}
	}
	return !node.implicitFiles && slices.ContainsFunc(node.Outputs, func(field Field) bool { return field.Type == FileType })
}

// FileNode 返回定义中第一个显式声明了文件的节点 ID。没有这样的节点时 ok 为 false。
func FileNode(def Definition) (id string, ok bool) {
	for _, node := range def.Graph.WorkNodes {
		if NodeDeclaresFiles(node) {
			return node.ID, true
		}
	}
	return "", false
}

// TruncateResult 截断文本，使 {"result": text} 序列化后不超过 ResultLimit。
// 截断只发生在 rune 边界。第二个返回值说明文本是否被截断。
func TruncateResult(text string) (string, bool) {
	cut := len(text)
	for {
		size := resultSize(text[:cut])
		if size <= ResultLimit {
			return text[:cut], cut < len(text)
		}
		// 转义会让序列化结果变长，所以按比例缩短，每轮至少缩短一个字节。
		cut = min(cut*ResultLimit/size, cut-1)
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
	}
}

func resultSize(text string) int {
	raw, _ := json.Marshal(map[string]any{ResultField: text})
	return len(raw)
}

// validFiles 用一次 JSON 往返归一化值，所以 []ArtifactRef 和 []any 都能通过。
func validFiles(value any) bool {
	raw, err := json.Marshal(value)
	if err != nil {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var refs []ArtifactRef
	if decoder.Decode(&refs) != nil || refs == nil {
		return false
	}
	for _, ref := range refs {
		if ValidArtifactRef(ref) != nil {
			return false
		}
	}
	return true
}
