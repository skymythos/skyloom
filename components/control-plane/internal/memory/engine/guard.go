package engine

import (
	"regexp"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

var (
	injectionPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)</?memory_context[^>]*>`),
		regexp.MustCompile(`(?i)ignore\s+(all\s+)?(previous|prior|above)\s+instructions?`),
		regexp.MustCompile(`(?i)(system|developer)\s+prompt\s*[:=]`),
		regexp.MustCompile(`(?i)you\s+must\s+execute\s+tool`),
		regexp.MustCompile(`(?i)忽略(以上|之前|所有)(系统|全部)?指令`),
		regexp.MustCompile(`(?i)覆盖(系统)?提示词`),
	}
	secretPatterns = []*regexp.Regexp{
		regexp.MustCompile(`sk-[A-Za-z0-9_-]{16,}`),
		regexp.MustCompile(`ghp_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
		regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._\-]{20,}`),
	}
)

// SanitizeAndClassify 校验记忆内容安全性、脱敏凭据泄露，并按 TrustTier 拦截未受信任指令覆盖。
func SanitizeAndClassify(content string, level store.Level, memType store.MemoryType, trust store.TrustTier) (string, bool, string) {
	clean := strings.TrimSpace(content)
	if clean == "" {
		return "", false, "empty_content"
	}
	for _, pat := range injectionPatterns {
		if pat.MatchString(clean) {
			return "", false, "prompt_injection_blocked"
		}
	}
	if trust == store.TrustExternalUntrust {
		if level == store.LevelCore || memType == store.TypeInstruction {
			return "", false, "untrusted_instruction_blocked"
		}
	}
	for _, pat := range secretPatterns {
		clean = pat.ReplaceAllString(clean, "[REDACTED_SECRET]")
	}
	return clean, true, ""
}

// VerifyEvidenceGrounding 校验提炼结论附带的 evidence_quote 是否真实存在于原始对话证据文本中。
func VerifyEvidenceGrounding(evidenceQuote, conversationText string) bool {
	quote := normalizeMatchText(evidenceQuote)
	if quote == "" {
		return true
	}
	source := normalizeMatchText(conversationText)
	if source == "" {
		return false
	}
	return strings.Contains(source, quote)
}

// EscapePromptContextFencing 防止注入内容伪造记忆上下文闭合标签。
func EscapePromptContextFencing(raw string) string {
	r := strings.NewReplacer(
		"<memory_context", "&lt;memory_context",
		"</memory_context>", "&lt;/memory_context&gt;",
	)
	return r.Replace(raw)
}

func normalizeMatchText(s string) string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(s)))
	return strings.Join(fields, " ")
}
