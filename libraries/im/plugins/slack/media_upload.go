package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

const maxOutboundMediaBytes = 16 << 20

// SendBotMedia 通过 Slack files.getUploadURLExternal -> 直传字节 -> files.completeUploadExternal 三步发送图片或文件。
func (a *Adapter) SendBotMedia(ctx context.Context, reply imgateway.Reply, media imgateway.OutboundMedia) error {
	if err := a.validateSendMedia(reply, media); err != nil {
		return err
	}
	name := strings.TrimSpace(media.Name)
	if name == "" {
		name = "attachment"
	}
	uploadURL, fileID, err := a.requestExternalUploadURL(ctx, name, len(media.Data))
	if err != nil {
		return err
	}
	if err := a.uploadExternalBytes(ctx, uploadURL, media.Data); err != nil {
		return err
	}
	return a.completeExternalUpload(ctx, reply, fileID, name)
}

func (a *Adapter) validateSendMedia(reply imgateway.Reply, media imgateway.OutboundMedia) error {
	if !a.gate() {
		return imgateway.ErrIdentityUnverified
	}
	if reply.RoleIngress() != a.cfg.RoleIngress || reply.Provider != "slack" || reply.TenantID != a.cfg.TenantID {
		return imgateway.ErrForbidden
	}
	if strings.TrimSpace(reply.ChatID) == "" || len(media.Data) == 0 || len(media.Data) > maxOutboundMediaBytes {
		return imgateway.ErrInvalid
	}
	return nil
}

func (a *Adapter) requestExternalUploadURL(ctx context.Context, filename string, size int) (string, string, error) {
	base := a.apiBase
	if base == "" {
		base = defaultAPIBase
	}
	form := url.Values{
		"filename": {filename},
		"length":   {strconv.Itoa(size)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"files.getUploadURLExternal", strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", imgateway.ErrInvalid
	}
	req.Header.Set("Authorization", "Bearer "+a.cfg.BotToken)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.client.Do(req)
	if err != nil {
		return "", "", imgateway.ErrUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := safeio.ReadAllLimit(resp.Body, maxBody)
	if err != nil || resp.StatusCode != http.StatusOK {
		return "", "", imgateway.ErrUnavailable
	}
	var out struct {
		OK        bool   `json:"ok"`
		UploadURL string `json:"upload_url"`
		FileID    string `json:"file_id"`
	}
	if json.Unmarshal(raw, &out) != nil || !out.OK || out.FileID == "" || !a.validUploadURL(out.UploadURL) {
		return "", "", imgateway.ErrUnavailable
	}
	return out.UploadURL, out.FileID, nil
}

func (a *Adapter) validUploadURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Fragment != "" {
		return false
	}
	if a.allowCustomWSHost {
		return u.Scheme == "http" || u.Scheme == "https"
	}
	host := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && (host == "slack.com" || strings.HasSuffix(host, ".slack.com"))
}

func (a *Adapter) uploadExternalBytes(ctx context.Context, uploadURL string, data []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, bytes.NewReader(data))
	if err != nil {
		return imgateway.ErrInvalid
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := a.client.Do(req)
	if err != nil {
		return imgateway.ErrUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return imgateway.ErrUnavailable
	}
	return nil
}

func (a *Adapter) completeExternalUpload(ctx context.Context, reply imgateway.Reply, fileID, title string) error {
	payload := map[string]any{
		"files":      []map[string]string{{"id": fileID, "title": title}},
		"channel_id": reply.ChatID,
	}
	if reply.Threaded && strings.TrimSpace(reply.ReplyTo) != "" {
		payload["thread_ts"] = reply.ReplyTo
	}
	raw, _ := json.Marshal(payload)
	var out struct {
		OK bool `json:"ok"`
	}
	return a.api(ctx, http.MethodPost, "files.completeUploadExternal", raw, &out)
}
