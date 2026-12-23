package nativereport

import (
	"fmt"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"regexp"
	"strings"
)

var citationMarker = regexp.MustCompile(`\[\[([a-zA-Z0-9_-]{1,64})\]\]`)
var citationID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// RenderCitations 只接受固定输入里的实际位置；将正文占位引用变为原消息入口。
// [[C1]] + 不存在的页码 → 拒绝发布，不能靠附录掩盖正文的虚构引用。
func RenderCitations(markdown string, refs []gc.MaterialCitation, input gc.MaterialInput) (string, error) {
	if len(refs) > 200 {
		return "", ErrInvalid
	}
	links, appendix, err := citationLinks(markdown, refs, input)
	if err != nil {
		return "", err
	}
	matches := citationMarker.FindAllStringSubmatch(markdown, -1)
	for _, match := range matches {
		if links[match[1]] == "" {
			return "", ErrInvalid
		}
	}
	if len(matches) == 0 && readableMaterials(input) {
		return "", ErrInvalid
	}
	rendered := citationMarker.ReplaceAllStringFunc(markdown, func(marker string) string { id := marker[2 : len(marker)-2]; return "[" + id + "](" + links[id] + ")" })
	if strings.Contains(rendered, "[[") {
		return "", ErrInvalid
	}
	if len(refs) > 0 {
		rendered += "\n\n## 结论引用定位\n" + appendix
	}
	return rendered, nil
}

func citationLinks(markdown string, refs []gc.MaterialCitation, input gc.MaterialInput) (map[string]string, string, error) {
	sources := map[string]gc.Material{}
	for _, m := range input.Materials {
		sources[m.ID] = m
	}
	links := map[string]string{}
	var appendix strings.Builder
	for _, ref := range refs {
		if !citationID.MatchString(ref.ID) || links[ref.ID] != "" {
			return nil, "", ErrInvalid
		}
		m, ok := sources[ref.MaterialID]
		if !ok || m.State == "failed" || !hasLocation(m, ref.Location) {
			return nil, "", ErrInvalid
		}
		if !strings.Contains(markdown, "[["+ref.ID+"]]") {
			return nil, "", ErrInvalid
		}
		if m.SourceURL == "" {
			return nil, "", ErrPermission
		}
		links[ref.ID] = m.SourceURL
		fmt.Fprintf(&appendix, "\n- [%s](%s)：%s；材料 %s；%s\n", ref.ID, m.SourceURL, quotedSource(m.Name), m.ID, quotedSource(ref.Location))
	}
	return links, appendix.String(), nil
}

func hasLocation(m gc.Material, location string) bool {
	for _, s := range m.Sections {
		if s.Location == location {
			return true
		}
	}
	return false
}
func readableMaterials(v gc.MaterialInput) bool {
	for _, m := range v.Materials {
		if (m.State == "ready" || m.State == "partial") && len(m.Sections) > 0 {
			return true
		}
	}
	return false
}
func quotedSource(v string) string {
	return strings.NewReplacer("\\", "\\\\", "[", "\\[", "]", "\\]", "\n", " ", "\r", " ", "`", "\\`").Replace(v)
}
