package store

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

const (
	// CoreMaxBytes 限制注入 System Prompt 的 L0 渲染体积上限。
	CoreMaxBytes = 2048
	// CoreCollapseThreshold 定义 L1 活跃文档数触发二级目录折叠的阈值。
	CoreCollapseThreshold = 50
	// CoreSectionPinnedHeader 标识 L0 人工铁律段落标题。
	CoreSectionPinnedHeader = "## 1. 人工铁律 (Pinned / User-Owned)"
	// CoreSectionConsensusHeader 标识 L0 系统沉淀共识段落标题。
	CoreSectionConsensusHeader = "## 2. 系统沉淀共识 (Auto-Distilled Core)"
	// CoreSectionIndexHeader 标识 L0 动态目录段落标题。
	CoreSectionIndexHeader = "## 3. 专题与方法目录 (Dynamic Read-Time Index)"
)

// CoreSections 表示持久化存储在 MEMORY.md 中的段 1（人工铁律）与段 2（系统共识）。
type CoreSections struct {
	Pinned    string `json:"pinned"`
	Consensus string `json:"consensus"`
}

// ValidateVirtualPath 校验并规范化记忆文档的虚拟路径与层级匹配关系。
func ValidateVirtualPath(level Level, raw string) (string, error) {
	clean := strings.TrimPrefix(path.Clean(strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))), "/")
	if !isSafeMarkdownRelPath(clean) {
		return "", ErrInvalid
	}
	switch level {
	case LevelCore:
		if clean != "MEMORY.md" {
			return "", ErrInvalid
		}
	case LevelTopic:
		if clean == "MEMORY.md" || strings.HasPrefix(clean, "episodes/") || strings.HasSuffix(clean, "/index.md") {
			return "", ErrInvalid
		}
	case LevelEpisode:
		if !strings.HasPrefix(clean, "episodes/") {
			return "", ErrInvalid
		}
	default:
		return "", ErrInvalid
	}
	return clean, nil
}

func isSafeMarkdownRelPath(clean string) bool {
	if clean == "" || clean == "." || !strings.HasSuffix(clean, ".md") {
		return false
	}
	return !strings.HasPrefix(clean, "../") && !strings.Contains(clean, "/../")
}

// ParseCoreSections 从 MEMORY.md 正文解析人工铁律与系统沉淀共识两段内容。
func ParseCoreSections(body string) CoreSections {
	var out CoreSections
	if strings.TrimSpace(body) == "" {
		return out
	}
	lines := strings.Split(body, "\n")
	section := 0
	var pinnedLines, consensusLines []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "## 1."):
			section = 1
		case strings.HasPrefix(trimmed, "## 2."):
			section = 2
		case strings.HasPrefix(trimmed, "## 3."):
			section = 3
		case section == 1:
			pinnedLines = append(pinnedLines, line)
		case section == 2:
			consensusLines = append(consensusLines, line)
		}
	}
	if section == 0 {
		out.Pinned = strings.TrimSpace(body)
		return out
	}
	out.Pinned = strings.TrimSpace(strings.Join(pinnedLines, "\n"))
	out.Consensus = strings.TrimSpace(strings.Join(consensusLines, "\n"))
	return out
}

// RenderCorePersisted 仅渲染需要持久化到数据库的 L0 段 1 与段 2 正文。
func RenderCorePersisted(sections CoreSections) string {
	var b strings.Builder
	b.WriteString("# MEMORY.md\n\n")
	b.WriteString(CoreSectionPinnedHeader + "\n")
	if p := strings.TrimSpace(sections.Pinned); p != "" {
		b.WriteString(p + "\n")
	}
	b.WriteString("\n" + CoreSectionConsensusHeader + "\n")
	if c := strings.TrimSpace(sections.Consensus); c != "" {
		b.WriteString(c + "\n")
	}
	return b.String()
}

// RenderCoreWithIndex 在读路径实时装配完整的三段式 MEMORY.md（超阈值自动折叠二级目录并严控 <= 2KB）。
func RenderCoreWithIndex(sections CoreSections, docs []Document) (string, map[string]string) {
	base := RenderCorePersisted(sections) + "\n" + CoreSectionIndexHeader + "\n"
	sorted := make([]Document, len(docs))
	copy(sorted, docs)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].VirtualPath < sorted[j].VirtualPath })

	subIndexes := map[string]string{}
	if len(sorted) <= CoreCollapseThreshold {
		return fitLinesWithinBudget(base, formatFlatIndexLines(sorted), CoreMaxBytes), subIndexes
	}
	grouped := map[string][]Document{}
	var rootDocs []Document
	for _, doc := range sorted {
		dir, _, ok := strings.Cut(doc.VirtualPath, "/")
		if !ok {
			rootDocs = append(rootDocs, doc)
			continue
		}
		grouped[dir] = append(grouped[dir], doc)
	}
	lines := formatFlatIndexLines(rootDocs)
	dirs := make([]string, 0, len(grouped))
	for d := range grouped {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		items := grouped[dir]
		indexPath := dir + "/index.md"
		subIndexes[indexPath] = fmt.Sprintf("# %s\n\n%s\n", indexPath, strings.Join(formatFlatIndexLines(items), "\n"))
		lines = append(lines, fmt.Sprintf("- `%s`: 目录索引（共 %d 篇）", indexPath, len(items)))
	}
	return fitLinesWithinBudget(base, lines, CoreMaxBytes), subIndexes
}

func formatFlatIndexLines(docs []Document) []string {
	lines := make([]string, 0, len(docs))
	for _, d := range docs {
		summary := strings.TrimSpace(d.Summary)
		if summary == "" {
			summary = strings.TrimSpace(d.Title)
		}
		if summary == "" {
			summary = firstNonEmptyLine(d.BodyMarkdown)
		}
		lines = append(lines, fmt.Sprintf("- `%s`: %s", d.VirtualPath, truncateRunes(summary, 96)))
	}
	return lines
}

func fitLinesWithinBudget(prefix string, lines []string, budget int) string {
	if len(prefix) >= budget {
		return truncateUTF8(prefix, budget)
	}
	var b strings.Builder
	b.WriteString(prefix)
	omitted := 0
	for i, line := range lines {
		entry := line + "\n"
		reserve := 48
		if i == len(lines)-1 {
			reserve = 0
		}
		if b.Len()+len(entry)+reserve > budget {
			omitted = len(lines) - i
			break
		}
		b.WriteString(entry)
	}
	if omitted > 0 {
		note := fmt.Sprintf("- ...(其余 %d 篇请使用 memory ls 查看)\n", omitted)
		if b.Len()+len(note) <= budget {
			b.WriteString(note)
		}
	}
	return b.String()
}

// ValidateCoreMutation 校验 L0 变更是否越权修改了段 1 人工铁律。
func ValidateCoreMutation(oldBody, newBody string, isAutomated bool) error {
	if !isAutomated || strings.TrimSpace(oldBody) == "" {
		return nil
	}
	oldSec := ParseCoreSections(oldBody)
	newSec := ParseCoreSections(newBody)
	if oldSec.Pinned != newSec.Pinned {
		return ErrForbidden
	}
	return nil
}

// DeriveMethodPayload 从 Markdown 方法文档的标准小节确定性派生结构化载荷。
func DeriveMethodPayload(bodyMarkdown string) map[string]any {
	sections := map[string]string{}
	current := ""
	var buf []string
	flush := func() {
		if current != "" {
			val := strings.TrimSpace(strings.Join(buf, "\n"))
			if val != "" {
				sections[current] = val
			}
		}
		buf = buf[:0]
	}
	for line := range strings.SplitSeq(bodyMarkdown, "\n") {
		trimmed := strings.TrimSpace(line)
		if key := matchMethodHeading(trimmed); key != "" {
			flush()
			current = key
			continue
		}
		if strings.HasPrefix(trimmed, "#") && current != "" {
			flush()
			current = ""
			continue
		}
		if current != "" {
			buf = append(buf, line)
		}
	}
	flush()
	if len(sections) == 0 {
		return nil
	}
	out := make(map[string]any, len(sections))
	for k, v := range sections {
		out[k] = v
	}
	return out
}

func matchMethodHeading(line string) string {
	lower := strings.ToLower(strings.TrimSpace(strings.TrimLeft(line, "#")))
	switch lower {
	case "when", "适用条件", "trigger":
		return "when"
	case "how", "步骤", "procedure", "操作步骤":
		return "how"
	case "verify", "校验", "verification", "校验方式":
		return "verify"
	case "pitfall", "避坑", "anti_pattern", "注意事项":
		return "pitfall"
	default:
		return ""
	}
}

// ExtractMatchedSection 当 L1 文档超过预算时抽取最匹配查询词的 H2/H3 完整小节。
func ExtractMatchedSection(bodyMarkdown, query string, maxBytes int) string {
	if maxBytes <= 0 || len(bodyMarkdown) <= maxBytes {
		return bodyMarkdown
	}
	_, terms := TokenizeQuery(query)
	sections := splitMarkdownSections(bodyMarkdown)
	bestIdx, bestScore := 0, -1
	for i, sec := range sections {
		secTokens := BuildTokens(sec)
		score := 0
		for _, term := range terms {
			if strings.Contains(secTokens, term) {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	chosen := sections[bestIdx]
	if len(chosen) > maxBytes {
		return truncateUTF8(chosen, maxBytes)
	}
	return chosen
}

func splitMarkdownSections(body string) []string {
	var sections []string
	var cur []string
	for line := range strings.SplitSeq(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if (strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "### ")) && len(cur) > 0 {
			sections = append(sections, strings.TrimSpace(strings.Join(cur, "\n")))
			cur = cur[:0]
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		sections = append(sections, strings.TrimSpace(strings.Join(cur, "\n")))
	}
	if len(sections) == 0 {
		return []string{body}
	}
	return sections
}

func firstNonEmptyLine(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		t := strings.TrimSpace(strings.TrimLeft(line, "#-* "))
		if t != "" {
			return t
		}
	}
	return ""
}

func truncateRunes(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit]) + "..."
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && (s[maxBytes]&0xc0) == 0x80 {
		maxBytes--
	}
	return s[:maxBytes]
}
