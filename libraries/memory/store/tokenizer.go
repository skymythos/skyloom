package store

import (
	"strings"
	"unicode"
)

// BuildTokens 为纯 Go 词法索引生成 CJK Bigram 与代码标识符切词结果。
func BuildTokens(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	var out []string
	var hanRun []rune
	var asciiRun []rune
	flushHan := func() {
		if len(hanRun) == 0 {
			return
		}
		if len(hanRun) == 1 {
			out = append(out, string(hanRun))
		} else {
			for i := 0; i < len(hanRun)-1; i++ {
				out = append(out, string(hanRun[i:i+2]))
			}
		}
		hanRun = hanRun[:0]
	}
	flushASCII := func() {
		if len(asciiRun) == 0 {
			return
		}
		token := strings.ToLower(string(asciiRun))
		out = append(out, token)
		out = appendSubTokens(out, token)
		asciiRun = asciiRun[:0]
	}
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			flushASCII()
			hanRun = append(hanRun, r)
		case isASCIIIdent(r):
			flushHan()
			asciiRun = append(asciiRun, r)
		default:
			flushHan()
			flushASCII()
		}
	}
	flushHan()
	flushASCII()
	return strings.Join(out, " ")
}

func isASCIIIdent(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	default:
		return strings.ContainsRune("_-./:", r)
	}
}

func appendSubTokens(out []string, token string) []string {
	parts := strings.FieldsFunc(token, func(r rune) bool {
		return r == '_' || r == '-' || r == '.' || r == '/' || r == ':'
	})
	if len(parts) <= 1 {
		return out
	}
	for _, p := range parts {
		if p != "" && p != token {
			out = append(out, p)
		}
	}
	return out
}

// TokenizeQuery 将用户查询切分为空格分隔的标准化查询词元及唯一词元切片。
func TokenizeQuery(query string) (string, []string) {
	raw := BuildTokens(query)
	if raw == "" {
		return "", nil
	}
	fields := strings.Fields(raw)
	seen := make(map[string]struct{}, len(fields))
	terms := make([]string, 0, len(fields))
	for _, f := range fields {
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		terms = append(terms, f)
	}
	return strings.Join(terms, " "), terms
}

// SingleHanQuery 判断查询是否仅由单个汉字组成，用于极短中文兜底匹配。
func SingleHanQuery(query string) (string, bool) {
	trimmed := strings.TrimSpace(query)
	runes := []rune(trimmed)
	if len(runes) == 1 && unicode.Is(unicode.Han, runes[0]) {
		return trimmed, true
	}
	return "", false
}
