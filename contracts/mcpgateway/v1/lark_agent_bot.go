package mcpgateway

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	LarkIdentityUser          = "user"
	LarkIdentityBot           = "bot"
	LarkAgentBotPurposePrefix = "lark-agent-bot:"
	larkAgentBotChatMarker    = ":chat:"
)

type LarkCallerIdentity struct {
	ActorUserID       string `json:"actorUserId,omitempty"`
	ExternalProvider  string `json:"externalProvider,omitempty"`
	ExternalTenantKey string `json:"externalTenantKey,omitempty"`
	ExternalUnionID   string `json:"externalUnionId,omitempty"`
	ExternalOpenID    string `json:"externalOpenId,omitempty"`
	TriggerMode       string `json:"triggerMode,omitempty"`
	ScheduleID        string `json:"scheduleId,omitempty"`
	ScheduleRunID     string `json:"scheduleRunId,omitempty"`
	ProposerUserID    string `json:"proposerUserId,omitempty"`
}

func (c LarkCallerIdentity) Valid() bool {
	fields := []string{
		c.ActorUserID,
		c.ExternalProvider,
		c.ExternalTenantKey,
		c.ExternalUnionID,
		c.ExternalOpenID,
		c.TriggerMode,
		c.ScheduleID,
		c.ScheduleRunID,
		c.ProposerUserID,
	}
	for _, f := range fields {
		if f == "" {
			continue
		}
		if len(f) > 256 || !utf8.ValidString(f) || strings.IndexFunc(f, unicode.IsControl) >= 0 {
			return false
		}
	}
	return true
}

func FormatLarkAgentBotPurpose(agentID, connectionID, boundChatID string) string {
	agentID = strings.TrimSpace(agentID)
	connectionID = strings.TrimSpace(connectionID)
	boundChatID = strings.TrimSpace(boundChatID)
	if !validPurposeSegment(agentID) || !validPurposeSegment(connectionID) {
		return ""
	}
	base := LarkAgentBotPurposePrefix + agentID + ":" + connectionID
	if boundChatID == "" {
		return base
	}
	if !validPurposeSegment(boundChatID) {
		return ""
	}
	return base + larkAgentBotChatMarker + boundChatID
}

func ParseLarkAgentBotPurpose(purpose string) (agentID, connectionID, boundChatID string, ok bool) {
	trimmed, found := strings.CutPrefix(strings.TrimSpace(purpose), LarkAgentBotPurposePrefix)
	if !found || trimmed == "" {
		return "", "", "", false
	}
	base, chatID, hasChat := strings.Cut(trimmed, larkAgentBotChatMarker)
	if hasChat && !validPurposeSegment(chatID) {
		return "", "", "", false
	}
	agentID, connectionID, hasSep := strings.Cut(base, ":")
	if !hasSep || !validPurposeSegment(agentID) || !validPurposeSegment(connectionID) {
		return "", "", "", false
	}
	return agentID, connectionID, chatID, true
}

func validPurposeSegment(seg string) bool {
	if seg == "" || len(seg) > 128 || !utf8.ValidString(seg) {
		return false
	}
	for _, r := range seg {
		if r == ':' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}
