package mcpskills

import (
	"fmt"
	"path"
	"strings"
)

// ParsedURI 保存通过安全校验后的 Skill 资源地址。
type ParsedURI struct {
	SkillName    string
	RelativePath string
	Segments     []string
}

// ParseSkillURI 严格解析并校验 skill://<skillName>/<relative/path> 格式地址。
// 拒绝非 skill:// 协议、查询串、片段、反斜杠、控制字符以及空段/./.. 路径穿越。
func ParseSkillURI(raw string) (ParsedURI, error) {
	if !strings.HasPrefix(raw, "skill://") {
		return ParsedURI{}, fmt.Errorf("%w: must use skill:// scheme", ErrInvalidSkillURI)
	}
	if strings.ContainsAny(raw, "?#\\\x00\r\n") {
		return ParsedURI{}, fmt.Errorf("%w: forbidden URI character", ErrInvalidSkillURI)
	}
	rest := strings.TrimPrefix(raw, "skill://")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return ParsedURI{}, fmt.Errorf("%w: missing skill name or file path", ErrInvalidSkillURI)
	}
	for _, seg := range parts {
		if !isSafeSegment(seg) {
			return ParsedURI{}, fmt.Errorf("%w: unsafe path segment %q", ErrInvalidSkillURI, seg)
		}
	}
	rel := parts[1:]
	return ParsedURI{
		SkillName:    parts[0],
		RelativePath: path.Join(rel...),
		Segments:     rel,
	}, nil
}

func isSafeSegment(seg string) bool {
	if seg == "" || seg == "." || seg == ".." {
		return false
	}
	return strings.TrimSpace(seg) == seg
}

// IsScriptPath 判断相对路径段是否位于 scripts/ 子目录下。
func IsScriptPath(segments []string) bool {
	return len(segments) > 0 && segments[0] == "scripts"
}

// AuthorizeResource 按连接策略与 URI 安全规则核验对单个 Skill 资源的读取请求。
func AuthorizeResource(policy Policy, rawURI string) (ParsedURI, error) {
	if !policy.SkillsEnabled {
		return ParsedURI{}, ErrSkillsDisabled
	}
	parsed, err := ParseSkillURI(rawURI)
	if err != nil {
		return ParsedURI{}, err
	}
	if !policy.AllowScripts && IsScriptPath(parsed.Segments) {
		return ParsedURI{}, fmt.Errorf("%w: %s", ErrScriptBlocked, parsed.RelativePath)
	}
	return parsed, nil
}
