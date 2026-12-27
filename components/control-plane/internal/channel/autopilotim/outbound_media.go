package autopilotim

import (
	"context"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

const maxOutboundMediaPerTurn = 4

// SessionFileReader 读取当前 Managed Agent 会话工作区或产物层中的相对路径文件。
type SessionFileReader func(ctx context.Context, workspaceID, runID, relPath string) ([]byte, error)

var markdownLinkPattern = regexp.MustCompile(`!?\[[^\]]*\]\(([^)]+)\)`)

// extractWorkspaceMediaRefs 从回复 Markdown 中提取合法的工作区出站图片/文件相对路径（单轮最多 4 个）。
func extractWorkspaceMediaRefs(markdown string) []string {
	matches := markdownLinkPattern.FindAllStringSubmatch(markdown, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, m := range matches {
		if len(out) >= maxOutboundMediaPerTurn {
			break
		}
		ref, ok := normalizeWorkspaceMediaRef(m[1])
		if !ok || seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out
}

func normalizeWorkspaceMediaRef(raw string) (string, bool) {
	target := strings.TrimSpace(raw)
	if target == "" {
		return "", false
	}
	if strings.HasPrefix(target, "<") && strings.HasSuffix(target, ">") {
		target = strings.TrimSpace(target[1 : len(target)-1])
	}
	if idx := strings.IndexAny(target, " \t"); idx > 0 {
		target = target[:idx]
	}
	target = strings.TrimPrefix(target, "/workspace/session/")
	target = strings.TrimPrefix(target, "./")
	if isRejectedMediaTarget(target) {
		return "", false
	}
	cleaned := strings.TrimPrefix(path.Clean("/"+target), "/")
	if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "inputs/") || isSensitiveMediaPath(cleaned) {
		return "", false
	}
	return cleaned, true
}

func isRejectedMediaTarget(target string) bool {
	if target == "" || strings.HasPrefix(target, "/") || strings.HasPrefix(target, "#") {
		return true
	}
	if strings.ContainsAny(target, "\\\x00\r\n") || strings.Contains(target, "..") {
		return true
	}
	lower := strings.ToLower(target)
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "mailto:") ||
		strings.HasPrefix(lower, "data:") ||
		strings.Contains(lower, "://")
}

func isSensitiveMediaPath(cleaned string) bool {
	lower := strings.ToLower(cleaned)
	if isSensitiveAttachmentName(path.Base(lower)) {
		return true
	}
	return strings.HasPrefix(lower, ".ssh/") || strings.HasPrefix(lower, ".git/") || strings.Contains(lower, "/.ssh/") || strings.Contains(lower, "/.git/")
}

// deliverTurnOutboundMedia 为支持 MediaSender 的渠道自动回传本轮回复引用的工作区图片或文件。
// 必须保持为包级纯函数，避免增加 *Bridge receiver 的文件分布数。
func deliverTurnOutboundMedia(
	ctx context.Context,
	reader SessionFileReader,
	sender imgateway.ReplySender,
	conn autopilot.IMConnection,
	rec *cardRecord,
	finalText string,
	logger *slog.Logger,
) {
	mediaSender, ok := sender.(imgateway.MediaSender)
	if !ok || reader == nil || rec == nil || strings.TrimSpace(rec.ManagedRunID) == "" {
		return
	}
	refs := extractWorkspaceMediaRefs(finalText)
	if len(refs) == 0 {
		return
	}
	baseReply := imgateway.Reply{
		ID:                rec.ReplyID,
		Provider:          conn.Provider,
		TenantID:          conn.ExternalScope,
		ChatID:            rec.ChatID,
		ChatType:          rec.ChatType,
		ReplyTo:           rec.ReplyToMessageID,
		Threaded:          rec.Threaded,
		ConnectionID:      conn.ID,
		ManagedAgentID:    conn.AgentID,
		ExternalScope:     conn.ExternalScope,
		ExternalBotID:     conn.ExternalBotID,
		BindingGeneration: 1,
	}
	for _, ref := range refs {
		sendOneOutboundMedia(ctx, reader, mediaSender, conn, rec, baseReply, ref, logger)
	}
}

func sendOneOutboundMedia(
	ctx context.Context,
	reader SessionFileReader,
	mediaSender imgateway.MediaSender,
	conn autopilot.IMConnection,
	rec *cardRecord,
	baseReply imgateway.Reply,
	ref string,
	logger *slog.Logger,
) {
	data, err := reader(ctx, rec.WorkspaceID, rec.ManagedRunID, ref)
	if err != nil || len(data) == 0 || len(data) > MaxInboundAttachmentBytes {
		return
	}
	media := imgateway.OutboundMedia{
		Name:     path.Base(ref),
		MimeType: detectOutboundMime(ref, data),
		Data:     data,
	}
	if sendErr := mediaSender.SendBotMedia(ctx, baseReply, media); sendErr != nil && logger != nil {
		logger.Warn("autopilot IM send outbound media failed", "connection_id", conn.ID, "session_id", rec.SessionID, "path", ref, "error", sendErr)
	}
}

func detectOutboundMime(ref string, data []byte) string {
	if ext := path.Ext(ref); ext != "" {
		if t := mime.TypeByExtension(ext); t != "" {
			return t
		}
	}
	return http.DetectContentType(data)
}
