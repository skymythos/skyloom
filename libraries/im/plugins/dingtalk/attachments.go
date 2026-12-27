package dingtalk

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

var (
	ErrResourceAccess      = errors.New("dingtalk.resource_access_denied")
	ErrResourceLimit       = errors.New("dingtalk.resource_limit")
	ErrResourceUnavailable = errors.New("dingtalk.resource_unavailable")
)

const (
	MaxMessageResourceBytes = 16 << 20
	maxMediaCacheEntries    = 1024
	mediaCacheTTL           = 15 * time.Minute
)

type cachedMediaCode struct {
	downloadCode string
	expiresAt    time.Time
}

type ephemeralMediaCache struct {
	mu      sync.Mutex
	entries map[string]cachedMediaCode
	order   []string
}

var mediaCodeCache = &ephemeralMediaCache{
	entries: make(map[string]cachedMediaCode),
}

func mediaCacheKey(appID, robotCode, msgID, resourceKey string) string {
	return strings.Join([]string{appID, robotCode, msgID, resourceKey}, "\x00")
}

func (c *ephemeralMediaCache) put(key, downloadCode string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked(now)
	if _, exists := c.entries[key]; !exists {
		if len(c.entries) >= maxMediaCacheEntries && len(c.order) > 0 {
			delete(c.entries, c.order[0])
			c.order = c.order[1:]
		}
		c.order = append(c.order, key)
	}
	c.entries[key] = cachedMediaCode{downloadCode: downloadCode, expiresAt: now.Add(mediaCacheTTL)}
}

func (c *ephemeralMediaCache) get(key string, now time.Time) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	item, ok := c.entries[key]
	if !ok || now.After(item.expiresAt) {
		delete(c.entries, key)
		return "", false
	}
	return item.downloadCode, true
}

func (c *ephemeralMediaCache) pruneLocked(now time.Time) {
	kept := c.order[:0]
	for _, k := range c.order {
		if item, ok := c.entries[k]; ok && !now.After(item.expiresAt) {
			kept = append(kept, k)
		} else {
			delete(c.entries, k)
		}
	}
	c.order = kept
}

func (a *Adapter) registerInboundMedia(msgID string, refs []pendingMediaRef) []groupcontext.Attachment {
	if len(refs) == 0 {
		return nil
	}
	now := time.Now().UTC()
	out := make([]groupcontext.Attachment, 0, len(refs))
	for _, ref := range refs {
		sum := sha256.Sum256([]byte(strings.Join([]string{"dingtalk", a.cfg.AppID, a.cfg.RobotCode, msgID, ref.downloadCode}, "\x00")))
		resourceKey := "dtres_" + hex.EncodeToString(sum[:12])
		attID := groupcontext.Digest([]byte(strings.Join([]string{"dingtalk", a.cfg.TenantID, msgID, resourceKey}, "\x00")))
		mediaCodeCache.put(mediaCacheKey(a.cfg.AppID, a.cfg.RobotCode, msgID, resourceKey), ref.downloadCode, now)
		out = append(out, groupcontext.Attachment{
			ID:          attID,
			MessageID:   msgID,
			ResourceKey: resourceKey,
			Name:        ref.name,
			Kind:        ref.kind,
		})
	}
	return out
}

// DownloadMessageResource 使用内存缓存中的临时 downloadCode 换取钉钉官方下载链接并安全拉取字节流。
func DownloadMessageResource(ctx context.Context, appKey, appSecret, robotCode string, att groupcontext.Attachment) ([]byte, error) {
	return downloadMessageResource(ctx, safehttp.NewWithHeaderTimeout(20*time.Second, 20*time.Second, true), defaultAPIBase, appKey, appSecret, robotCode, att)
}

func downloadMessageResource(ctx context.Context, client *http.Client, apiBase, appKey, appSecret, robotCode string, att groupcontext.Attachment) ([]byte, error) {
	code, ok := mediaCodeCache.get(mediaCacheKey(appKey, robotCode, att.MessageID, att.ResourceKey), time.Now().UTC())
	if !ok || strings.TrimSpace(code) == "" {
		return nil, ErrResourceAccess
	}
	token, err := exchangeTokenWithClient(ctx, client, apiBase, appKey, appSecret)
	if err != nil {
		return nil, err
	}
	dlURL, err := fetchDownloadURL(ctx, client, apiBase, token, robotCode, code)
	if err != nil {
		return nil, err
	}
	if !validHTTPSDownloadURL(dlURL) {
		return nil, ErrResourceAccess
	}
	return fetchBoundedBytes(ctx, client, dlURL)
}

func exchangeTokenWithClient(ctx context.Context, client *http.Client, apiBase, appKey, appSecret string) (string, error) {
	raw, _ := json.Marshal(map[string]string{"appKey": appKey, "appSecret": appSecret})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiBase+"/v1.0/oauth2/accessToken", bytes.NewReader(raw))
	if err != nil {
		return "", ErrResourceUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", ErrResourceUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := safeio.ReadAllLimit(resp.Body, maxBody)
	if err != nil || resp.StatusCode != http.StatusOK {
		return "", ErrResourceUnavailable
	}
	var out struct {
		Token string `json:"accessToken"`
	}
	if json.Unmarshal(body, &out) != nil || out.Token == "" {
		return "", ErrResourceAccess
	}
	return out.Token, nil
}

func fetchDownloadURL(ctx context.Context, client *http.Client, apiBase, token, robotCode, downloadCode string) (string, error) {
	raw, _ := json.Marshal(map[string]string{"downloadCode": downloadCode, "robotCode": robotCode})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiBase+"/v1.0/robot/messageFiles/download", bytes.NewReader(raw))
	if err != nil {
		return "", ErrResourceUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-acs-dingtalk-access-token", token)
	resp, err := client.Do(req)
	if err != nil {
		return "", ErrResourceUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := safeio.ReadAllLimit(resp.Body, maxBody)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return "", ErrResourceAccess
		}
		return "", ErrResourceUnavailable
	}
	var out struct {
		DownloadURL string `json:"downloadUrl"`
	}
	if json.Unmarshal(body, &out) != nil || strings.TrimSpace(out.DownloadURL) == "" {
		return "", ErrResourceAccess
	}
	return strings.TrimSpace(out.DownloadURL), nil
}

func validHTTPSDownloadURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.Fragment == ""
}

func fetchBoundedBytes(ctx context.Context, client *http.Client, dlURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return nil, ErrResourceAccess
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, ErrResourceUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, ErrResourceUnavailable
	}
	if resp.ContentLength > MaxMessageResourceBytes {
		return nil, ErrResourceLimit
	}
	data, err := safeio.ReadAllLimit(resp.Body, MaxMessageResourceBytes)
	if errors.Is(err, safeio.ErrLimitExceeded) {
		return nil, ErrResourceLimit
	}
	if err != nil {
		return nil, ErrResourceUnavailable
	}
	return data, nil
}

// SendBotMedia 上传图片或文件至钉钉临时素材库，并通过 sampleImageMsg / sampleFile 发送至会话。
func (a *Adapter) SendBotMedia(ctx context.Context, reply imgateway.Reply, media imgateway.OutboundMedia) error {
	if err := a.validateSendMediaRequest(reply, media); err != nil {
		return err
	}
	token, err := a.fetchAccessToken(ctx)
	if err != nil {
		return err
	}
	mediaType, name := normalizeOutboundMediaMeta(media)
	mediaID, err := a.uploadMedia(ctx, token, mediaType, name, media.Data)
	if err != nil {
		return err
	}
	endpoint, body := a.buildMediaMessageRequest(reply, mediaType, mediaID, name)
	var receipt struct {
		ProcessKey string `json:"processQueryKey"`
	}
	return a.post(ctx, endpoint, token, body, &receipt)
}

func (a *Adapter) validateSendMediaRequest(reply imgateway.Reply, media imgateway.OutboundMedia) error {
	if !a.gate() {
		return imgateway.ErrIdentityUnverified
	}
	if !a.ownsReply(reply) {
		return imgateway.ErrForbidden
	}
	if reply.ChatID == "" || len(media.Data) == 0 || len(media.Data) > MaxMessageResourceBytes {
		return imgateway.ErrInvalid
	}
	if reply.ChatType != imgateway.ChatTypeGroup && reply.ChatType != imgateway.ChatTypeDirect {
		return imgateway.ErrInvalid
	}
	return nil
}

func normalizeOutboundMediaMeta(media imgateway.OutboundMedia) (mediaType, name string) {
	mediaType = "file"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(media.MimeType)), "image/") {
		mediaType = "image"
	}
	name = strings.TrimSpace(media.Name)
	if name == "" {
		name = mediaType
	}
	return mediaType, name
}

func (a *Adapter) buildMediaMessageRequest(reply imgateway.Reply, mediaType, mediaID, name string) (string, map[string]any) {
	msgKey, msgParam := mediaMessageTemplate(mediaType, mediaID, name)
	paramRaw, _ := json.Marshal(msgParam)
	body := map[string]any{"robotCode": a.cfg.RobotCode, "msgKey": msgKey, "msgParam": string(paramRaw)}
	if reply.ChatType == imgateway.ChatTypeDirect {
		body["userIds"] = []string{reply.ChatID}
		return "/v1.0/robot/oToMessages/batchSend", body
	}
	body["openConversationId"] = reply.ChatID
	return "/v1.0/robot/groupMessages/send", body
}

func mediaMessageTemplate(mediaType, mediaID, name string) (string, map[string]string) {
	if mediaType == "image" {
		return "sampleImageMsg", map[string]string{"photoURL": mediaID}
	}
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	if ext == "" {
		ext = "bin"
	}
	return "sampleFile", map[string]string{"mediaId": mediaID, "fileName": name, "fileType": ext}
}

func (a *Adapter) uploadMedia(ctx context.Context, token, mediaType, name string, data []byte) (string, error) {
	buf, contentType, err := buildMultipartMediaBody(name, data)
	if err != nil {
		return "", err
	}
	endpoint := a.oapiBaseURL() + "/media/upload?" + url.Values{"access_token": {token}, "type": {mediaType}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, buf)
	if err != nil {
		return "", imgateway.ErrInvalid
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := a.client.Do(req)
	if err != nil {
		return "", imgateway.ErrUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := safeio.ReadAllLimit(resp.Body, maxBody)
	if err != nil || resp.StatusCode != http.StatusOK {
		return "", imgateway.ErrUnavailable
	}
	var out struct {
		ErrCode int    `json:"errcode"`
		MediaID string `json:"media_id"`
	}
	if json.Unmarshal(raw, &out) != nil || out.ErrCode != 0 || strings.TrimSpace(out.MediaID) == "" {
		return "", imgateway.ErrUnavailable
	}
	return strings.TrimSpace(out.MediaID), nil
}

func buildMultipartMediaBody(name string, data []byte) (*bytes.Buffer, string, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("media", name)
	if err != nil {
		return nil, "", imgateway.ErrInvalid
	}
	if _, err := part.Write(data); err != nil {
		return nil, "", imgateway.ErrInvalid
	}
	if err := writer.Close(); err != nil {
		return nil, "", imgateway.ErrInvalid
	}
	return &buf, writer.FormDataContentType(), nil
}
