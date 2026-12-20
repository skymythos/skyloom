package convtitle

import (
	"context"
	"database/sql"
	"regexp"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

var capabilityLinkPattern = regexp.MustCompile(`\[((?:\\.|[^\]])+)\]\(fusion-capability://(?:skill|mcp)/[^)\s]+\)`)

func stripCapabilityReferenceLinks(value string) string {
	if !strings.Contains(value, "fusion-capability://") {
		return value
	}
	cleaned := capabilityLinkPattern.ReplaceAllStringFunc(value, func(match string) string {
		sub := capabilityLinkPattern.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		replacer := strings.NewReplacer(`\\`, `\`, `\[`, `[`, `\]`, `]`)
		return replacer.Replace(sub[1])
	})
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	if cleaned == "" {
		return strings.TrimSpace(value)
	}
	return cleaned
}

func FirstMessage(value string) string {
	value = stripCapabilityReferenceLinks(strings.TrimSpace(value))
	runes := []rune(value)
	if len(runes) <= 40 {
		return value
	}
	return string(runes[:40])
}

func IsDefault(value string) bool {
	trimmed := strings.TrimSpace(value)
	return trimmed == "" || trimmed == "新会话" || strings.EqualFold(trimmed, "New chat") || strings.EqualFold(trimmed, "New conversation")
}

func FirstDirectMessage(text, displayName string) string {
	cleaned := strings.TrimSpace(text)
	mention := "@" + strings.TrimSpace(displayName)
	if displayName != "" && strings.HasPrefix(cleaned, mention) {
		if rest := strings.TrimSpace(strings.TrimPrefix(cleaned, mention)); rest != "" {
			cleaned = rest
		}
	} else if strings.HasPrefix(cleaned, "@") {
		if _, rest, ok := strings.Cut(cleaned, " "); ok && strings.TrimSpace(rest) != "" {
			cleaned = strings.TrimSpace(rest)
		}
	}
	return FirstMessage(cleaned)
}

func MaybeSetFirstDirectMessage(ctx context.Context, tx *sql.Tx, conv string, c *api.Conversation, instruction, displayName string) error {
	if !IsDefault(c.Title) {
		return nil
	}
	var messageCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE conversation=?`, conv).Scan(&messageCount); err != nil {
		return err
	}
	if messageCount != 0 {
		return nil
	}
	if derived := FirstDirectMessage(instruction, displayName); derived != "" {
		c.Title = derived
	}
	return nil
}
