package observability

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const MaxCapturedContentBytes = 64 << 10

// ContentCapture is an opt-in, bounded content-plane writer. Secrets and bodies
// never enter trace attributes; only the dedicated content log receives them.
type ContentCapture struct {
	enabled  bool
	recorder Recorder
	snapshot SnapshotView
	secrets  []string
	sequence atomic.Uint64
}

type ContentInput struct {
	Role, Source, SessionID, WorkNodeID, MessageID, ContentType, Body string
	At                                                                time.Time
}

func NewContentCapture(enabled bool, recorder Recorder, snapshot SnapshotView, secrets ...string) *ContentCapture {
	return &ContentCapture{enabled: enabled, recorder: recorder, snapshot: snapshot, secrets: append([]string(nil), secrets...)}
}

func (c *ContentCapture) Record(ctx context.Context, input ContentInput) {
	if c == nil || !c.enabled || c.recorder == nil || input.Body == "" {
		return
	}
	event := EventView{Type: "observation.content", ContentRole: input.Role, ContentSource: input.Source, SessionID: input.SessionID, WorkNodeID: input.WorkNodeID, MessageID: input.MessageID, ContentType: input.ContentType, Message: input.Body, At: input.At}
	if role, _ := contentIdentity(event); role == "" {
		return
	}
	if event.At.IsZero() {
		event.At = time.Now().UTC()
	}
	event = SanitizeContentEvent(event, c.secrets...)
	event.ContentSequence = c.sequence.Add(1)
	if dedicated, ok := c.recorder.(interface {
		RecordContent(context.Context, SnapshotView, EventView)
	}); ok {
		dedicated.RecordContent(ctx, c.snapshot, event)
		return
	}
	c.recorder.Record(ctx, c.snapshot, event)
}

// RecordContent writes without creating a task span. A planner may capture
// content before task lifecycle events are available.
func (recorder *otelRecorder) RecordContent(ctx context.Context, snapshot SnapshotView, event EventView) {
	recorder.recordContent(ctx, snapshot, event, recorder.baseAttributes(snapshot, event))
}

var contentCredentialAssignment = regexp.MustCompile(`(?i)(["']?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|password|passwd|secret|authorization)["']?\s*[:=]\s*)(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s,;]+)`)
var contentBearer = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`)
var contentPrivateKey = regexp.MustCompile(`(?s)-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----.*?-----END (?:RSA |EC |OPENSSH )?PRIVATE KEY-----`)

// SanitizeContentEvent is defense in depth for explicit content capture, not a
// promise to detect every possible secret in arbitrary user text.
func SanitizeContentEvent(event EventView, secrets ...string) EventView {
	body := event.Message
	for _, secret := range secrets {
		if secret != "" {
			body = strings.ReplaceAll(body, secret, "[REDACTED]")
			encoded, _ := json.Marshal(secret)
			if len(encoded) > 2 {
				body = strings.ReplaceAll(body, string(encoded[1:len(encoded)-1]), "[REDACTED]")
			}
		}
	}
	body = contentPrivateKey.ReplaceAllString(body, "[REDACTED PRIVATE KEY]")
	body = contentBearer.ReplaceAllString(body, "Bearer [REDACTED]")
	body = contentCredentialAssignment.ReplaceAllString(body, `${1}"[REDACTED]"`)
	if len(body) > MaxCapturedContentBytes {
		body = body[:MaxCapturedContentBytes]
		for !utf8.ValidString(body) {
			body = body[:len(body)-1]
		}
		event.ContentTruncated = true
	}
	event.Message = body
	event.ContentSize = int64(len(body))
	digest := sha256.Sum256([]byte(body))
	event.ContentSHA256 = hex.EncodeToString(digest[:])
	return event
}
