package projectide

import "strings"

// css 只改写 URL token，注释和普通字符串原样保留，避免把 content: "url(...)" 当资源。
func (p previewContent) css(source string) string {
	var out strings.Builder
	for index := 0; index < len(source); {
		token, next := p.cssToken(source, index)
		out.WriteString(token)
		index = next
	}
	return out.String()
}

func (p previewContent) cssToken(source string, index int) (string, int) {
	if strings.HasPrefix(source[index:], "/*") {
		end := strings.Index(source[index+2:], "*/")
		if end < 0 {
			return source[index:], len(source)
		}
		end += index + 4
		return source[index:end], end
	}
	if hasCSSPrefix(source[index:], "url(") {
		if mapped, end, ok := p.cssURL(source, index); ok {
			return mapped, end
		}
	}
	if hasCSSPrefix(source[index:], "@import") {
		if mapped, end, ok := p.cssImport(source, index); ok {
			return mapped, end
		}
	}
	if source[index] == '\'' || source[index] == '"' {
		end := cssQuoteEnd(source, index)
		return source[index:end], end
	}
	return source[index : index+1], index + 1
}

func (p previewContent) cssImport(source string, index int) (string, int, bool) {
	end := cssSpace(source, index+7)
	if end <= index+7 || end >= len(source) || source[end] != '\'' && source[end] != '"' {
		return "", 0, false
	}
	mapped, next := p.cssQuoted(source, end)
	return source[index:end] + mapped, next, true
}

func hasCSSPrefix(value, prefix string) bool {
	return len(value) >= len(prefix) && strings.EqualFold(value[:len(prefix)], prefix)
}

func cssSpace(source string, index int) int {
	for index < len(source) && strings.ContainsRune(" \t\r\n\f", rune(source[index])) {
		index++
	}
	return index
}

func cssQuoteEnd(source string, start int) int {
	for index := start + 1; index < len(source); index++ {
		if source[index] == '\\' {
			index++
			continue
		}
		if source[index] == source[start] {
			return index + 1
		}
	}
	return len(source)
}

func (p previewContent) cssQuoted(source string, start int) (string, int) {
	end := cssQuoteEnd(source, start)
	if end <= start+1 || source[end-1] != source[start] {
		return source[start:end], end
	}
	return source[start:start+1] + p.address(source[start+1:end-1]) + source[end-1:end], end
}

func (p previewContent) cssURL(source string, start int) (string, int, bool) {
	valueStart := cssSpace(source, start+4)
	if valueStart == len(source) {
		return "", 0, false
	}
	var mapped string
	var end int
	if source[valueStart] == '\'' || source[valueStart] == '"' {
		mapped, end = p.cssQuoted(source, valueStart)
	} else {
		length := strings.IndexByte(source[valueStart:], ')')
		if length < 0 {
			return "", 0, false
		}
		end = valueStart + length
		mapped = p.address(strings.TrimSpace(source[valueStart:end]))
	}
	close := cssSpace(source, end)
	if close >= len(source) || source[close] != ')' {
		return "", 0, false
	}
	return source[start:valueStart] + mapped + source[end:close+1], close + 1, true
}
