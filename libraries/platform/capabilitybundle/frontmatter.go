package skillbundle

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxFrontmatterBytes = 64 << 10

// frontmatterKeys 是 manifest 中读取的顶层键。其他键保留给 Agent，不在这里解释。
var frontmatterKeys = map[string]bool{"name": true, "description": true, "version": true, "platform": true}

var (
	skillNamePattern      = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	semverPattern         = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)
	requiredSecretPattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,127}$`)
)

func parseFrontmatter(content []byte) (Metadata, error) {
	values, err := frontmatterValues(content, "SKILL.md")
	if err != nil {
		return Metadata{}, err
	}
	if _, err := parseRequiredSecretsFrontmatter(content); err != nil {
		return Metadata{}, err
	}
	metadata := Metadata{
		Name:        strings.TrimSpace(values["name"]),
		Description: strings.TrimSpace(values["description"]),
		Version:     strings.TrimSpace(values["version"]),
	}
	if err = checkCommonMetadata(metadata); err != nil {
		return Metadata{}, err
	}
	if metadata.Version != "" && !semverPattern.MatchString(metadata.Version) {
		return Metadata{}, errors.New("frontmatter version must be SemVer when present")
	}
	return metadata, nil
}

func ExtractRequiredSecrets(content []byte) ([]string, error) {
	return parseRequiredSecretsFrontmatter(content)
}

func parseRequiredSecretsFrontmatter(content []byte) ([]string, error) {
	lines := frontmatterLines(content)
	if len(lines) == 0 {
		return nil, nil
	}
	collected, err := collectRequiredSecretsFromLines(lines)
	if err != nil || len(collected) == 0 {
		return nil, err
	}
	for _, s := range collected {
		if !requiredSecretPattern.MatchString(s) {
			return nil, fmt.Errorf("requiredSecrets entry %q must match ^[A-Z_][A-Z0-9_]{0,127}$", s)
		}
	}
	sort.Strings(collected)
	return slices.Compact(collected), nil
}

func frontmatterLines(content []byte) []string {
	content = bytes.TrimPrefix(content, []byte{0xef, 0xbb, 0xbf})
	text := strings.ReplaceAll(strings.ReplaceAll(string(content), "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "---" {
		return nil
	}
	closing := closingDelimiter(lines)
	if closing == -1 {
		return nil
	}
	return lines[1:closing]
}

func collectRequiredSecretsFromLines(lines []string) ([]string, error) {
	var collected []string
	inList := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if startsIndented(line) {
			next, err := appendIndentedSecretItem(collected, trimmed, inList)
			if err != nil {
				return nil, err
			}
			collected = next
			continue
		}
		next, listMode, err := appendTopLevelSecretLine(collected, line)
		if err != nil {
			return nil, err
		}
		collected = next
		inList = listMode
	}
	return collected, nil
}

func appendIndentedSecretItem(collected []string, trimmed string, inList bool) ([]string, error) {
	if !inList || !strings.HasPrefix(trimmed, "-") {
		return collected, nil
	}
	return appendScalarSecret(collected, strings.TrimSpace(strings.TrimPrefix(trimmed, "-")))
}

func appendTopLevelSecretLine(collected []string, line string) ([]string, bool, error) {
	key, val, ok := strings.Cut(line, ":")
	key = strings.TrimSpace(key)
	if !ok || (key != "requiredSecrets" && key != "required_secrets") {
		return collected, false, nil
	}
	val = strings.TrimSpace(val)
	if val == "" {
		return collected, true, nil
	}
	if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
		next, err := appendInlineSecretList(collected, strings.TrimSpace(val[1:len(val)-1]))
		return next, false, err
	}
	next, err := appendScalarSecret(collected, val)
	return next, false, err
}

func appendInlineSecretList(collected []string, inner string) ([]string, error) {
	if inner == "" {
		return collected, nil
	}
	var err error
	for part := range strings.SplitSeq(inner, ",") {
		collected, err = appendScalarSecret(collected, strings.TrimSpace(part))
		if err != nil {
			return nil, err
		}
	}
	return collected, nil
}

func appendScalarSecret(collected []string, raw string) ([]string, error) {
	item, err := parseYAMLScalar(raw)
	if err != nil {
		return nil, fmt.Errorf("requiredSecrets: %w", err)
	}
	if item != "" {
		return append(collected, item), nil
	}
	return collected, nil
}

// checkCommonMetadata 检查 Skill 和 CLI 共有的 name 与 description。
func checkCommonMetadata(metadata Metadata) error {
	if !skillNamePattern.MatchString(metadata.Name) {
		return errors.New("frontmatter name must start with a lowercase letter and contain only lowercase letters, digits, or hyphens")
	}
	if metadata.Description == "" || utf8.RuneCountInString(metadata.Description) > 1024 {
		return errors.New("frontmatter description is required and must not exceed 1024 characters")
	}
	return nil
}

// frontmatterValues 读取 manifest 文件开头 YAML frontmatter 中的顶层键值。
func frontmatterValues(content []byte, manifest string) (map[string]string, error) {
	if !utf8.Valid(content) {
		return nil, errors.New(manifest + " must be UTF-8 text")
	}
	content = bytes.TrimPrefix(content, []byte{0xef, 0xbb, 0xbf})
	missing := errors.New(manifest + " must start with a YAML frontmatter delimiter")
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "---" {
		return nil, missing
	}
	closing := closingDelimiter(lines)
	if closing == -1 {
		return nil, errors.New(manifest + " frontmatter closing delimiter is missing or too large")
	}
	return parseTopLevelYAML(strings.Join(lines[1:closing], "\n"))
}

// closingDelimiter 返回 frontmatter 结束行的下标；超过大小上限或没有结束行时返回 -1。
func closingDelimiter(lines []string) int {
	frontmatterBytes := len(lines[0]) + 1
	for index := 1; index < len(lines); index++ {
		frontmatterBytes += len(lines[index]) + 1
		if frontmatterBytes > maxFrontmatterBytes {
			return -1
		}
		if strings.TrimSpace(lines[index]) == "---" {
			return index
		}
	}
	return -1
}

func parseTopLevelYAML(raw string) (map[string]string, error) {
	lines := strings.Split(raw, "\n")
	values := make(map[string]string)
	allowIndentedChildren := false
	for index := 0; index < len(lines); index++ {
		line := lines[index]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if startsIndented(line) {
			if allowIndentedChildren {
				continue
			}
			return nil, fmt.Errorf("unexpected indentation on frontmatter line %d", index+1)
		}
		if allowIndentedChildren && (trimmed == "-" || strings.HasPrefix(trimmed, "- ")) {
			continue
		}
		key, value, found := strings.Cut(line, ":")
		if !found {
			return nil, fmt.Errorf("invalid frontmatter line %d", index+1)
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if !frontmatterKeys[key] {
			allowIndentedChildren = value == "" || isBlockMarker(value)
			continue
		}
		allowIndentedChildren = false
		if _, duplicate := values[key]; duplicate {
			return nil, fmt.Errorf("frontmatter key %q is duplicated", key)
		}
		if key == "description" && isBlockMarker(value) {
			block, next := readYAMLBlock(lines, index+1, strings.HasPrefix(value, ">"))
			values[key] = block
			index = next - 1
			continue
		}
		parsed, err := parseYAMLScalar(value)
		if err != nil {
			return nil, fmt.Errorf("frontmatter key %q: %w", key, err)
		}
		values[key] = parsed
	}
	return values, nil
}

func readYAMLBlock(lines []string, start int, folded bool) (string, int) {
	collected := make([]string, 0)
	index := start
	for ; index < len(lines); index++ {
		line := lines[index]
		if strings.TrimSpace(line) != "" && !startsIndented(line) {
			break
		}
		collected = append(collected, strings.TrimSpace(line))
	}
	if folded {
		return strings.Join(strings.Fields(strings.Join(collected, " ")), " "), index
	}
	return strings.TrimRight(strings.Join(collected, "\n"), "\n"), index
}

func startsIndented(line string) bool {
	return strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
}

func isBlockMarker(value string) bool {
	return value == "|" || value == "|-" || value == "|+" || value == ">" || value == ">-" || value == ">+"
}

func parseYAMLScalar(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if strings.HasPrefix(value, `"`) {
		parsed, err := strconv.Unquote(value)
		if err != nil {
			return "", errors.New("invalid double-quoted scalar")
		}
		return parsed, nil
	}
	if strings.HasPrefix(value, "'") {
		if len(value) < 2 || !strings.HasSuffix(value, "'") {
			return "", errors.New("invalid single-quoted scalar")
		}
		return strings.ReplaceAll(value[1:len(value)-1], "''", "'"), nil
	}
	if comment := strings.Index(value, " #"); comment >= 0 {
		value = value[:comment]
	}
	return strings.TrimSpace(value), nil
}
