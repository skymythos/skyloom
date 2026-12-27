package autopilotim

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	dingtalkplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/dingtalk"
	larkplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark"
	slackplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/slack"
	wecomplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/wecom"
)

const (
	MaxInboundAttachmentBytes    = 16 << 20
	MaxTurnAttachmentsTotalBytes = 32 << 20
	MaxTurnAttachmentCount       = 16
)

type AttachmentDownloader func(ctx context.Context, conn autopilot.IMConnection, ev imgateway.InboundEvent, att gc.Attachment) ([]byte, error)

type turnAttachmentResult struct {
	attachments []autopilot.SessionInputAttachment
	promptText  string
}

type failedAttachmentNote struct {
	name   string
	kind   string
	reason string
}

func (b *Bridge) inspectInboundPrompt(conn autopilot.IMConnection, ev imgateway.InboundEvent) (string, []string) {
	rawText := cleanInboundTextForConn(conn, ev)
	if isLarkFamily(conn.Provider) {
		return rawText, larkplugin.InspectUnsupportedMedia(ev.Payload)
	}
	if ev.UnsupportedContent && len(ev.Attachments) == 0 && strings.TrimSpace(rawText) == "" {
		return rawText, []string{extractGenericMediaType(ev.Payload)}
	}
	return rawText, nil
}

func extractGenericMediaType(payload []byte) string {
	var env struct {
		MsgType string `json:"msgtype"`
		Event   struct {
			Subtype string `json:"subtype"`
		} `json:"event"`
	}
	if len(payload) > 0 && json.Unmarshal(payload, &env) == nil {
		if t := strings.TrimSpace(env.MsgType); t != "" {
			return t
		}
		if s := strings.TrimSpace(env.Event.Subtype); s != "" {
			return s
		}
	}
	return "media"
}

func (b *Bridge) prepareTurnAttachments(ctx context.Context, conn autopilot.IMConnection, ev imgateway.InboundEvent, rawText string, unsupported []string) turnAttachmentResult {
	if len(ev.Attachments) == 0 && len(unsupported) == 0 {
		return turnAttachmentResult{promptText: rawText}
	}
	if b.attachmentDownloader == nil {
		text := appendAttachmentSummary(rawText, ev)
		return turnAttachmentResult{promptText: appendUnsupportedMediaSection(text, unsupported, conn.Provider)}
	}
	saved, failed := downloadTurnAttachments(ctx, b.attachmentDownloader, conn, ev)
	text := appendDownloadedAttachmentsSection(rawText, saved, failed, unsupported, conn.Provider)
	return turnAttachmentResult{attachments: saved, promptText: text}
}

func downloadTurnAttachments(ctx context.Context, downloader AttachmentDownloader, conn autopilot.IMConnection, ev imgateway.InboundEvent) ([]autopilot.SessionInputAttachment, []failedAttachmentNote) {
	var saved []autopilot.SessionInputAttachment
	var failed []failedAttachmentNote
	var totalBytes int64
	msgSeg := sanitizeAttachmentSegment(ev.ExternalMessageID, "msg")
	for idx, att := range ev.Attachments {
		label := attachmentDisplayName(att)
		if idx >= MaxTurnAttachmentCount {
			failed = append(failed, failedAttachmentNote{name: label, kind: att.Kind, reason: "超过单轮 16 个附件上限"})
			continue
		}
		item, note := downloadOneAttachment(ctx, downloader, conn, ev, att, msgSeg, idx+1, totalBytes)
		if note != nil {
			failed = append(failed, *note)
			continue
		}
		totalBytes += item.SizeBytes
		saved = append(saved, item)
	}
	return saved, failed
}

func downloadOneAttachment(ctx context.Context, downloader AttachmentDownloader, conn autopilot.IMConnection, ev imgateway.InboundEvent, att gc.Attachment, msgSeg string, seq int, usedBytes int64) (autopilot.SessionInputAttachment, *failedAttachmentNote) {
	label := attachmentDisplayName(att)
	data, err := downloader(ctx, conn, ev, att)
	if err != nil {
		return autopilot.SessionInputAttachment{}, &failedAttachmentNote{name: label, kind: att.Kind, reason: classifyAttachmentDownloadError(err)}
	}
	if int64(len(data)) > MaxInboundAttachmentBytes {
		return autopilot.SessionInputAttachment{}, &failedAttachmentNote{name: label, kind: att.Kind, reason: "超过单文件 16 MiB 上限"}
	}
	if usedBytes+int64(len(data)) > MaxTurnAttachmentsTotalBytes {
		return autopilot.SessionInputAttachment{}, &failedAttachmentNote{name: label, kind: att.Kind, reason: "超过单轮 32 MiB 总上限"}
	}
	relPath := buildAttachmentRelPath(msgSeg, seq, att, data)
	sum := sha256.Sum256(data)
	return autopilot.SessionInputAttachment{
		RelPath:   relPath,
		Name:      label,
		Kind:      att.Kind,
		SizeBytes: int64(len(data)),
		SHA256:    hex.EncodeToString(sum[:]),
		Data:      data,
	}, nil
}

func classifyAttachmentDownloadError(err error) string {
	switch {
	case errors.Is(err, slackplugin.ErrResourceLimit):
		return "超过单文件 8 MiB 上限"
	case errors.Is(err, larkplugin.ErrResourceLimit),
		errors.Is(err, dingtalkplugin.ErrResourceLimit),
		errors.Is(err, wecomplugin.ErrResourceLimit):
		return "超过单文件 16 MiB 上限"
	default:
		return "附件下载失败"
	}
}

func attachmentDisplayName(att gc.Attachment) string {
	if name := strings.TrimSpace(att.Name); name != "" {
		return name
	}
	if kind := strings.TrimSpace(att.Kind); kind != "" {
		return kind
	}
	return "attachment"
}

func buildAttachmentRelPath(msgSeg string, seq int, att gc.Attachment, data []byte) string {
	name := sanitizeAttachmentFileName(att.Name, att.Kind, data)
	return path.Join("inputs", "attachments", msgSeg, fmt.Sprintf("%02d_%s", seq, name))
}

func sanitizeAttachmentSegment(raw, fallback string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	var b strings.Builder
	for _, r := range trimmed {
		if isSafeSegmentRune(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
		if b.Len() >= 64 {
			break
		}
	}
	out := strings.Trim(b.String(), "._")
	if out == "" {
		return fallback
	}
	return out
}

func isSafeSegmentRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_'
}

func sanitizeAttachmentFileName(rawName, kind string, data []byte) string {
	base := strings.TrimSpace(rawName)
	base = strings.ReplaceAll(base, "\\", "_")
	base = strings.ReplaceAll(base, "/", "_")
	base = strings.ReplaceAll(base, "..", "_")
	base = strings.Map(stripUnsafeFileRune, base)
	if base == "" || base == "." || base == "群图片" {
		base = defaultAttachmentBaseName(kind)
	}
	if isSensitiveAttachmentName(base) {
		base = "file_" + strings.TrimLeft(base, ".")
	}
	ext := strings.ToLower(path.Ext(base))
	if ext == "" || ext == "." {
		base += detectAttachmentExtension(kind, data)
	}
	if len(base) > 96 {
		ext = path.Ext(base)
		base = base[:max(1, 96-len(ext))] + ext
	}
	return base
}

func stripUnsafeFileRune(r rune) rune {
	if r < 32 || r == 127 || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
		return '_'
	}
	return r
}

func defaultAttachmentBaseName(kind string) string {
	if strings.EqualFold(strings.TrimSpace(kind), "image") {
		return "image"
	}
	return "attachment"
}

func isSensitiveAttachmentName(base string) bool {
	lower := strings.ToLower(base)
	return lower == ".env" || strings.HasPrefix(lower, ".env.") || strings.Contains(lower, "id_rsa") || strings.Contains(lower, "id_ed25519") || strings.HasSuffix(lower, ".pem") || strings.HasSuffix(lower, ".key")
}

func detectAttachmentExtension(kind string, data []byte) string {
	if !strings.EqualFold(strings.TrimSpace(kind), "image") && len(data) == 0 {
		return ".bin"
	}
	contentType := http.DetectContentType(data)
	switch contentType {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "application/pdf":
		return ".pdf"
	default:
		return ".bin"
	}
}

func appendDownloadedAttachmentsSection(rawText string, saved []autopilot.SessionInputAttachment, failed []failedAttachmentNote, unsupported []string, provider string) string {
	parts := make([]string, 0, 4)
	if trimmed := strings.TrimSpace(rawText); trimmed != "" {
		parts = append(parts, trimmed)
	}
	if len(saved) > 0 {
		lines := make([]string, 0, len(saved)+1)
		lines = append(lines, "[已落盘入站附件]")
		for _, a := range saved {
			lines = append(lines, fmt.Sprintf("- %s (类型: %s, 原始名称: %s, 大小: %d bytes)", a.RelPath, a.Kind, a.Name, a.SizeBytes))
		}
		parts = append(parts, strings.Join(lines, "\n"))
	}
	if len(failed) > 0 {
		lines := make([]string, 0, len(failed)+1)
		lines = append(lines, "[未落盘入站附件]")
		for _, f := range failed {
			lines = append(lines, fmt.Sprintf("- %s (类型: %s, 原因: %s)", f.name, f.kind, f.reason))
		}
		parts = append(parts, strings.Join(lines, "\n"))
	}
	out := strings.Join(parts, "\n\n")
	return appendUnsupportedMediaSection(out, unsupported, provider)
}

func appendUnsupportedMediaSection(rawText string, unsupported []string, provider string) string {
	if len(unsupported) == 0 {
		return rawText
	}
	label := providerDisplayLabel(provider)
	lines := make([]string, 0, len(unsupported)+1)
	lines = append(lines, "[未自动落盘媒体]")
	for _, kind := range unsupported {
		lines = append(lines, fmt.Sprintf("- 类型: %s (原因: 暂不支持该%s媒体类型自动落盘)", kind, label))
	}
	section := strings.Join(lines, "\n")
	if strings.TrimSpace(rawText) == "" {
		return section
	}
	return strings.TrimSpace(rawText) + "\n\n" + section
}
