package observability

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

// SnapshotView and EventView are the small seam between the runtime domain and
// the observability projector. Message bodies are carried only for the
// dedicated Content projection and never copied into span attributes.
type SnapshotView struct {
	TaskID, WorkspaceID, Status, FlowID, FlowVersion string
	RunID                                            string
	ProviderID, ModelID                              string
	WorkloadKind, WorkloadID                         string
	WorkNodes                                        []StageView
}

type StageView struct {
	ID, Title, Status, Failure string
	Attempt                    int
}

type EventView struct {
	UsageScope                                     string
	Seq                                            uint64
	Type, WorkNodeID, SessionID, ToolName          string
	ModelCallID                                    string
	ModelCallStartedAt                             time.Time
	ToolCallID, Summary, Runtime, AgentName        string
	Attempt                                        int
	DurationMS                                     int64
	InputTokens, OutputTokens, UnclassifiedTokens  int64
	ReasoningTokens, CacheRead, CacheWrite         int64
	ProviderID, ModelID                            string
	Message, MessageID, ContentType, ContentSHA256 string
	ContentRole, ContentSource                     string
	ContentSize                                    int64
	ContentSequence                                uint64
	ContentTruncated                               bool
	Cost                                           llmcost.Breakdown
	Context                                        *ContextSnapshot
	At                                             time.Time
}

// contentIdentity is an allow-list, not a generic event-to-log conversion.
// Only content that the Runner can identify at a concrete capture boundary is
// allowed into the separately governed content plane.
func contentIdentity(event EventView) (string, string) {
	role, source := strings.TrimSpace(event.ContentRole), strings.TrimSpace(event.ContentSource)
	wantRole := ""
	switch source {
	case "platform_system":
		wantRole = "system"
	case "user_prompt":
		wantRole = "prompt"
	case "assistant_history":
		wantRole = "response"
	case "tool_request":
		wantRole = "tool_request"
	case "tool_result":
		wantRole = "tool_result"
	default:
		if source != "" {
			return "", ""
		}
		// Preserve the original transcript projection for older stored Runner
		// events while keeping new user prompts sourced from the call boundary.
		switch event.Type {
		case "session.user_message":
			return "prompt", "session_transcript"
		case "session.assistant_message":
			return "response", "session_transcript"
		default:
			return "", ""
		}
	}
	if role != "" && role != wantRole {
		return "", ""
	}
	return wantRole, source
}

func stagePoints(worknodes []StageRollup, value func(StageRollup) float64) []Point {
	points := make([]Point, 0, len(worknodes))
	for _, s := range worknodes {
		points = append(points, Point{Label: s.Title, Value: value(s), WorkNodeID: s.WorkNodeID, Attempt: s.Attempt})
	}
	return points
}

func stableID(parts ...any) string {
	length := 16
	if v, ok := parts[len(parts)-1].(int); ok {
		length = v
		parts = parts[:len(parts)-1]
	}
	textParts := make([]string, len(parts))
	for i, p := range parts {
		textParts[i] = fmt.Sprint(p)
	}
	sum := sha256.Sum256([]byte(strings.Join(textParts, "\x00")))
	encoded := hex.EncodeToString(sum[:])
	if length > len(encoded) {
		length = len(encoded)
	}
	return encoded[:length]
}
