package sessiontools

import (
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

const (
	// SkillReadToolName 是只读 Skill 文件工具的稳定协议名称。
	SkillReadToolName = "system_skill_read__v1"
	// SkillReadDescription 描述冻结 Skill 文件读取方式。
	SkillReadDescription = "读取本轮冻结的默认或显式选择 Skill 文件。省略 path 返回文件列表；文本按字符 offset 分页，每次最多16000字符。不会安装工具或执行文件。"
	// SkillReadInputSchema 是 Skill 文件读取工具的 JSON Schema。
	SkillReadInputSchema = `{"type":"object","required":["skillId"],"additionalProperties":false,"properties":{"skillId":{"type":"string"},"path":{"type":"string"},"offset":{"type":"integer","minimum":0}}}`
	// SkillReadOutputSchema 是 Skill 文件读取工具的输出 JSON Schema。
	SkillReadOutputSchema = `{"type":"object"}`
)

var (
	// ErrInvalid 表示 Skill 读取参数或已冻结文件内容不合法。
	ErrInvalid = errors.New("invalid skill read")
	// ErrNotFound 表示冻结 Skill 中不存在请求的路径。
	ErrNotFound = errors.New("frozen skill file not found")
)

// SkillRead 描述已通过 turn 授权检查的冻结 Skill 读取参数。
type SkillRead struct {
	SkillID string `json:"skillId"`
	Path    string `json:"path"`
	Offset  int    `json:"offset"`
}

// ReadFrozenSkillSource 仅从指定冻结来源读取文件，按 Unicode 字符分页并返回版本与摘要。
func ReadFrozenSkillSource(source api.InstructionSource, input SkillRead) (json.RawMessage, error) {
	if input.Offset < 0 {
		return nil, ErrInvalid
	}
	if len(source.Files) == 0 && source.Kind == "system_skill" && source.ID == systemskills.PlatformDocsSkillID {
		hydrated, err := hydrateEmbeddedPlatformDocs(source, input.Path)
		if err != nil {
			return nil, err
		}
		source = hydrated
	}
	if input.Path == "" {
		paths := make([]string, 0, len(source.Files))
		for _, file := range source.Files {
			paths = append(paths, file.Path)
		}
		return json.Marshal(map[string]any{"files": paths, "version": source.Version, "digest": source.Digest})
	}
	for _, file := range source.Files {
		if file.Path != input.Path {
			continue
		}
		if !utf8.Valid(file.Content) {
			return nil, fmt.Errorf("%w: file is not UTF-8 text", ErrInvalid)
		}
		content := []rune(string(file.Content))
		if input.Offset > len(content) {
			return nil, ErrInvalid
		}
		end := min(input.Offset+16000, len(content))
		return json.Marshal(map[string]any{"path": file.Path, "content": string(content[input.Offset:end]), "offset": input.Offset, "nextOffset": end, "complete": end == len(content), "version": source.Version, "digest": source.Digest, "executable": file.Executable})
	}
	return nil, ErrNotFound
}

func hydrateEmbeddedPlatformDocs(source api.InstructionSource, relPath string) (api.InstructionSource, error) {
	meta := systemskills.PlatformDocsMeta()
	hydrated := api.InstructionSource{
		Kind:    source.Kind,
		ID:      source.ID,
		Name:    source.Name,
		Version: source.Version,
		Digest:  source.Digest,
		Enabled: source.Enabled,
	}
	if hydrated.Version == "" {
		hydrated.Version = meta.Version
	}
	if hydrated.Digest == "" {
		hydrated.Digest = meta.Digest
	}
	if relPath == "" {
		for _, docPath := range systemskills.PlatformDocsPaths() {
			hydrated.Files = append(hydrated.Files, api.InstructionFile{Path: docPath})
		}
		return hydrated, nil
	}
	file, ok := systemskills.PlatformDocsFile(relPath)
	if !ok {
		return api.InstructionSource{}, ErrNotFound
	}
	hydrated.Files = []api.InstructionFile{{
		Path:       file.Path,
		Content:    file.Content,
		Executable: file.Executable,
	}}
	return hydrated, nil
}
