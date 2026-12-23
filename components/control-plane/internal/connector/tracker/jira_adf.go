package trackerconnector

import (
	"fmt"
	"net/url"
	"strings"
)

// 本文件把 Atlassian Document Format（ADF，Jira REST v3 的 description 格式）
// 转成可读 Markdown。目标是保留正文语义（标题、列表、代码、链接、mention），
// 不追求像素级还原；未知节点递归输出子节点，绝不因为新节点类型丢内容。

// adfToMarkdown 转换一个解码后的 ADF 文档。
//
// 输入：encoding/json 解码得到的 map[string]any / []any（Jira v3 description）。
// 输出：Markdown 文本；空文档返回空串；不会 panic，未知结构按子节点文本输出。
func adfToMarkdown(document any) string {
	var builder strings.Builder
	writeADFNode(&builder, document, 0)
	return normalizeMarkdown(builder.String())
}

// writeADFNode 按节点类型递归写出；非 map/array 的叶子直接忽略。
func writeADFNode(builder *strings.Builder, node any, depth int) {
	switch value := node.(type) {
	case map[string]any:
		writeADFBlock(builder, value, depth)
	case []any:
		for _, child := range value {
			writeADFNode(builder, child, depth)
		}
	}
}

// writeADFBlock 写出一个块级节点。行内节点（text/mention/hardBreak/inlineCard）
// 与未知节点在同一 switch 内处理，保证块内文本总会被输出。
func writeADFBlock(builder *strings.Builder, node map[string]any, depth int) {
	switch adfType(node) {
	case "doc", "listItem":
		writeADFChildren(builder, node, depth)
	case "paragraph":
		writeADFChildren(builder, node, depth)
		builder.WriteString("\n\n")
	case "heading":
		builder.WriteString(strings.Repeat("#", adfHeadingLevel(node)) + " ")
		writeADFChildren(builder, node, depth)
		builder.WriteString("\n\n")
	case "bulletList":
		writeADFList(builder, node, depth, false)
	case "orderedList":
		writeADFList(builder, node, depth, true)
	case "codeBlock":
		writeADFCodeBlock(builder, node)
	case "blockquote":
		writeADFQuote(builder, node, depth)
	case "rule":
		builder.WriteString("\n---\n\n")
	default:
		writeADFInline(builder, node, depth)
	}
}

// writeADFInline 写出行内节点（text/mention/hardBreak/link）；未知节点的子节点
// 仍被递归输出，保证 ADF 新增节点类型不丢正文。
func writeADFInline(builder *strings.Builder, node map[string]any, depth int) {
	switch adfType(node) {
	case "text":
		writeADFText(builder, node)
	case "hardBreak":
		builder.WriteString("\n")
	case "mention":
		writeADFMention(builder, node)
	case "inlineCard", "link":
		writeADFLink(builder, adfAttrString(node, "url"))
	default:
		writeADFChildren(builder, node, depth)
	}
}

// writeADFChildren 递归写出 content 子节点。
func writeADFChildren(builder *strings.Builder, node map[string]any, depth int) {
	for _, child := range adfContent(node) {
		writeADFNode(builder, child, depth)
	}
}

// writeADFList 写出有序/无序列表；每项先写缩进与标记，再写项内容。
func writeADFList(builder *strings.Builder, node map[string]any, depth int, ordered bool) {
	index := 1
	for _, child := range adfContent(node) {
		item, ok := child.(map[string]any)
		if !ok {
			continue
		}
		builder.WriteString(strings.Repeat("  ", depth))
		if ordered {
			fmt.Fprintf(builder, "%d. ", index)
			index++
		} else {
			builder.WriteString("- ")
		}
		writeADFListItem(builder, item, depth)
	}
	builder.WriteString("\n")
}

// writeADFListItem 写一个列表项：段落内容内联输出，嵌套列表缩进一层并另起一行。
func writeADFListItem(builder *strings.Builder, item map[string]any, depth int) {
	for _, child := range adfContent(item) {
		childMap, ok := child.(map[string]any)
		if !ok {
			continue
		}
		switch adfType(childMap) {
		case "bulletList", "orderedList":
			builder.WriteString("\n")
			writeADFList(builder, childMap, depth+1, adfType(childMap) == "orderedList")
		case "paragraph":
			writeADFChildren(builder, childMap, depth)
		default:
			writeADFBlock(builder, childMap, depth)
		}
	}
	builder.WriteString("\n")
}

// writeADFCodeBlock 用围栏代码块输出；language 取 attrs.language，缺失时不写。
func writeADFCodeBlock(builder *strings.Builder, node map[string]any) {
	builder.WriteString("```" + adfAttrString(node, "language") + "\n")
	var text strings.Builder
	writeADFPlainText(&text, node)
	builder.WriteString(strings.TrimRight(text.String(), "\n"))
	builder.WriteString("\n```\n\n")
}

// writeADFPlainText 只取叶子文本，忽略标记与块结构，供代码块使用。
func writeADFPlainText(builder *strings.Builder, node map[string]any) {
	for _, child := range adfContent(node) {
		switch value := child.(type) {
		case map[string]any:
			if adfType(value) == "text" {
				text, _ := value["text"].(string)
				builder.WriteString(text)
				continue
			}
			writeADFPlainText(builder, value)
		}
	}
}

// writeADFQuote 把子节点渲染成 Markdown 引用块，逐行加 "> " 前缀。
func writeADFQuote(builder *strings.Builder, node map[string]any, depth int) {
	var inner strings.Builder
	writeADFChildren(&inner, node, depth)
	for line := range strings.SplitSeq(strings.TrimRight(inner.String(), "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			builder.WriteString(">\n")
			continue
		}
		builder.WriteString("> " + strings.TrimRight(line, " ") + "\n")
	}
	builder.WriteString("\n")
}

// writeADFText 输出带 marks 的文本：strong/em/code 用 Markdown 标记，link 用
// [text](url)；url 不是 http(s) 绝对地址时只输出文本，避免危险链接。
func writeADFText(builder *strings.Builder, node map[string]any) {
	text, _ := node["text"].(string)
	if text == "" {
		return
	}
	prefix, suffix := adfLineMarks(node)
	builder.WriteString(prefix + text + suffix)
}

// adfLineMarks 把 text 节点的 marks 折叠成前缀/后缀。
func adfLineMarks(node map[string]any) (string, string) {
	strong, emphasis, code, link := adfMarks(node)
	prefix, suffix := "", ""
	if strong {
		prefix += "**"
		suffix = "**" + suffix
	}
	if emphasis {
		prefix += "*"
		suffix = "*" + suffix
	}
	if code {
		prefix += "`"
		suffix = "`" + suffix
	}
	if validMarkdownLink(link) {
		prefix = "[" + prefix
		suffix = suffix + "](" + link + ")"
	}
	return prefix, suffix
}

// adfMarks 汇总 text 节点的 marks：strong/em/code 与第一个 link href。
func adfMarks(node map[string]any) (bool, bool, bool, string) {
	strong, emphasis, code := false, false, false
	link := ""
	marks, _ := node["marks"].([]any)
	for _, raw := range marks {
		mark, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		switch adfType(mark) {
		case "strong":
			strong = true
		case "em":
			emphasis = true
		case "code":
			code = true
		case "link":
			link = adfAttrString(mark, "href")
		}
	}
	return strong, emphasis, code, link
}

// writeADFMention 输出 mention 的展示文本；缺失时降级为 @accountId。
func writeADFMention(builder *strings.Builder, node map[string]any) {
	if text := adfAttrString(node, "text"); text != "" {
		builder.WriteString(text)
		return
	}
	if id := adfAttrString(node, "id"); id != "" {
		builder.WriteString("@" + id)
	}
}

// writeADFLink 输出一个裸链接；URL 不安全时静默忽略。
func writeADFLink(builder *strings.Builder, href string) {
	if validMarkdownLink(href) {
		builder.WriteString("[" + href + "](" + href + ")")
	}
}

// adfHeadingLevel 取 attrs.level 并限制在 1–6。
func adfHeadingLevel(node map[string]any) int {
	attributes, _ := node["attrs"].(map[string]any)
	level, ok := attributes["level"].(float64)
	if !ok || level < 1 || level > 6 {
		return 1
	}
	return int(level)
}

// adfType 返回节点 type，缺失时为空串。
func adfType(node map[string]any) string {
	value, _ := node["type"].(string)
	return value
}

// adfContent 返回节点 content；缺失时为空。
func adfContent(node map[string]any) []any {
	value, _ := node["content"].([]any)
	return value
}

// adfAttrString 读取 attrs 中的字符串字段并 trim。
func adfAttrString(node map[string]any, name string) string {
	attributes, _ := node["attrs"].(map[string]any)
	value, _ := attributes[name].(string)
	return strings.TrimSpace(value)
}

// validMarkdownLink 只接受 http(s) 绝对地址，防止 javascript:/data: 等链接。
func validMarkdownLink(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return false
	}
	return parsed.Scheme == "https" || parsed.Scheme == "http"
}

// normalizeMarkdown 统一换行、去掉行尾空格并把连续空行压到最多一个空行。
func normalizeMarkdown(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	for strings.Contains(value, "\n\n\n") {
		value = strings.ReplaceAll(value, "\n\n\n", "\n\n")
	}
	lines := strings.Split(value, "\n")
	for index := range lines {
		lines[index] = strings.TrimRight(lines[index], " ")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
