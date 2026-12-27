package wecom

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5" //nolint:gosec // 企微智能机器人分片上传协议要求 md5 校验字段，非安全摘要用途。
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

var (
	ErrResourceAccess      = errors.New("wecom.resource_access_denied")
	ErrResourceLimit       = errors.New("wecom.resource_limit")
	ErrResourceUnavailable = errors.New("wecom.resource_unavailable")
)

const (
	MaxInboundMediaBytes  = 16 << 20
	MaxOutboundMediaBytes = 10 << 20
	uploadChunkBytes      = 512 * 1024
	maxMediaCacheSize     = 1024
	mediaCacheTTL         = 15 * time.Minute
)

type wecomPendingMedia struct {
	kind   string
	name   string
	url    string
	aesKey string
}

type cachedWeComMedia struct {
	url       string
	aesKey    string
	expiresAt time.Time
}

type wecomMediaCacheStore struct {
	mu      sync.Mutex
	entries map[string]cachedWeComMedia
	order   []string
}

var mediaCache = &wecomMediaCacheStore{entries: make(map[string]cachedWeComMedia)}

func wecomCacheKey(botID, msgID, resourceKey string) string {
	return strings.Join([]string{botID, msgID, resourceKey}, "\x00")
}

func (c *wecomMediaCacheStore) put(key, rawURL, aesKey string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	kept := c.order[:0]
	for _, k := range c.order {
		if item, ok := c.entries[k]; ok && !now.After(item.expiresAt) {
			kept = append(kept, k)
		} else {
			delete(c.entries, k)
		}
	}
	c.order = kept
	if _, exists := c.entries[key]; !exists {
		if len(c.entries) >= maxMediaCacheSize && len(c.order) > 0 {
			delete(c.entries, c.order[0])
			c.order = c.order[1:]
		}
		c.order = append(c.order, key)
	}
	c.entries[key] = cachedWeComMedia{url: rawURL, aesKey: aesKey, expiresAt: now.Add(mediaCacheTTL)}
}

func (c *wecomMediaCacheStore) get(key string, now time.Time) (cachedWeComMedia, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	item, ok := c.entries[key]
	if !ok || now.After(item.expiresAt) {
		delete(c.entries, key)
		return cachedWeComMedia{}, false
	}
	return item, true
}

func extractWeComImage(item *wecomMediaItem) []wecomPendingMedia {
	if item == nil || strings.TrimSpace(item.URL) == "" {
		return nil
	}
	return []wecomPendingMedia{{
		kind:   "image",
		name:   "image",
		url:    strings.TrimSpace(item.URL),
		aesKey: strings.TrimSpace(item.AESKey),
	}}
}

func extractWeComFile(item *wecomMediaItem) []wecomPendingMedia {
	if item == nil || strings.TrimSpace(item.URL) == "" {
		return nil
	}
	name := strings.TrimSpace(item.Filename)
	if name == "" {
		name = strings.TrimSpace(item.Name)
	}
	if name == "" {
		name = "attachment"
	}
	return []wecomPendingMedia{{
		kind:   "file",
		name:   name,
		url:    strings.TrimSpace(item.URL),
		aesKey: strings.TrimSpace(item.AESKey),
	}}
}

func parseWeComMixed(mixed *struct {
	MsgItem []struct {
		MsgType string `json:"msgtype"`
		Text    struct {
			Content string `json:"content"`
		} `json:"text"`
		Image *wecomMediaItem `json:"image,omitempty"`
	} `json:"msg_item"`
}) (text, raw string, media []wecomPendingMedia, supported bool) {
	if mixed == nil {
		return "", "", nil, false
	}
	var parts []string
	for _, item := range mixed.MsgItem {
		switch item.MsgType {
		case "text":
			if item.Text.Content != "" {
				parts = append(parts, item.Text.Content)
			}
		case "image":
			media = append(media, extractWeComImage(item.Image)...)
		}
	}
	raw = strings.Join(parts, "\n")
	trimmed := strings.TrimSpace(raw)
	if len(media) > 0 && (strings.HasPrefix(trimmed, "/sky-") || (strings.HasPrefix(trimmed, "@") && strings.Contains(trimmed, "/sky-"))) {
		return "", raw, media, false
	}
	return trimmed, raw, media, trimmed != ""
}

func registerWeComMedia(botID, msgID string, refs []wecomPendingMedia) []groupcontext.Attachment {
	if len(refs) == 0 {
		return nil
	}
	now := time.Now().UTC()
	out := make([]groupcontext.Attachment, 0, len(refs))
	for _, ref := range refs {
		sum := sha256.Sum256([]byte(strings.Join([]string{"wecom", botID, msgID, ref.url}, "\x00")))
		resourceKey := "wcres_" + hex.EncodeToString(sum[:12])
		attID := groupcontext.Digest([]byte(strings.Join([]string{"wecom", botID, msgID, resourceKey}, "\x00")))
		mediaCache.put(wecomCacheKey(botID, msgID, resourceKey), ref.url, ref.aesKey, now)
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

// sanitizeInboundPayload 在写入 InboundEvent.Payload 前移除临时媒体 URL 与 aeskey。
func sanitizeInboundPayload(original json.RawMessage, m message, rawText string) json.RawMessage {
	if m.Image == nil && m.File == nil && m.Mixed == nil {
		return original
	}
	m.Image = nil
	m.File = nil
	m.Mixed = nil
	m.Text.Content = rawText
	sanitized, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return sanitized
}

// DownloadMessageResource 从内存缓存读取临时 URL 与 aeskey，下载后执行 AES-256-CBC 解密。
func DownloadMessageResource(ctx context.Context, botID string, att groupcontext.Attachment) ([]byte, error) {
	return downloadMessageResource(ctx, safehttp.NewWithHeaderTimeout(20*time.Second, 20*time.Second, true), botID, att)
}

func downloadMessageResource(ctx context.Context, client *http.Client, botID string, att groupcontext.Attachment) ([]byte, error) {
	item, ok := mediaCache.get(wecomCacheKey(botID, att.MessageID, att.ResourceKey), time.Now().UTC())
	if !ok || strings.TrimSpace(item.url) == "" {
		return nil, ErrResourceAccess
	}
	u, err := url.Parse(item.url)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, ErrResourceAccess
	}
	raw, err := fetchWeComMediaBytes(ctx, client, item.url)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(item.aesKey) == "" {
		return enforceInboundMediaLimit(raw)
	}
	plain, err := decryptWeComMedia(raw, item.aesKey)
	if err != nil {
		return nil, err
	}
	return enforceInboundMediaLimit(plain)
}

func fetchWeComMediaBytes(ctx context.Context, client *http.Client, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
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
	limit := int64(MaxInboundMediaBytes + 64)
	if resp.ContentLength > limit {
		return nil, ErrResourceLimit
	}
	raw, err := safeio.ReadAllLimit(resp.Body, limit)
	if errors.Is(err, safeio.ErrLimitExceeded) {
		return nil, ErrResourceLimit
	}
	if err != nil {
		return nil, ErrResourceUnavailable
	}
	return raw, nil
}

func enforceInboundMediaLimit(data []byte) ([]byte, error) {
	if len(data) > MaxInboundMediaBytes {
		return nil, ErrResourceLimit
	}
	return data, nil
}

// decryptWeComMedia 按企微规范使用 AES-256-CBC（IV = key[:16]）与 32 字节块 PKCS#7 解密。
func decryptWeComMedia(ciphertext []byte, aesKeyBase64 string) ([]byte, error) {
	if len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return nil, ErrResourceUnavailable
	}
	key, err := decodeWeComAESKey(aesKeyBase64)
	if err != nil || len(key) != 32 {
		return nil, ErrResourceAccess
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrResourceAccess
	}
	plain := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, key[:aes.BlockSize]).CryptBlocks(plain, ciphertext)
	return stripWeComPKCS7Padding(plain)
}

func stripWeComPKCS7Padding(plain []byte) ([]byte, error) {
	padLen := int(plain[len(plain)-1])
	if padLen < 1 || padLen > 32 || padLen > len(plain) {
		return nil, ErrResourceUnavailable
	}
	for i := len(plain) - padLen; i < len(plain); i++ {
		if plain[i] != byte(padLen) {
			return nil, ErrResourceUnavailable
		}
	}
	return plain[:len(plain)-padLen], nil
}

func decodeWeComAESKey(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if key, err := base64.StdEncoding.DecodeString(trimmed); err == nil {
		return key, nil
	}
	return base64.RawStdEncoding.DecodeString(trimmed)
}

// SendBotMedia 通过 WebSocket 串行分片上传临时素材（init -> chunk -> finish），再用 aibot_send_msg 发送。
func (a *Adapter) SendBotMedia(ctx context.Context, reply imgateway.Reply, media imgateway.OutboundMedia) error {
	a.mu.Lock()
	if !a.ready || a.closed {
		a.mu.Unlock()
		return imgateway.ErrIdentityUnverified
	}
	a.sends.Add(1)
	a.mu.Unlock()
	defer a.sends.Done()
	if !a.isReplyOwner(reply) {
		return imgateway.ErrForbidden
	}
	chatType, err := validateTarget(reply, "media")
	if err != nil {
		return err
	}
	if len(media.Data) == 0 || len(media.Data) > MaxOutboundMediaBytes {
		return imgateway.ErrInvalid
	}
	mediaType := "file"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(media.MimeType)), "image/") {
		mediaType = "image"
	}
	name := strings.TrimSpace(media.Name)
	if name == "" {
		name = mediaType
	}
	mediaID, err := a.uploadWeComMedia(ctx, mediaType, name, media.Data)
	if err != nil {
		return err
	}
	body := map[string]any{
		"chatid":    reply.ChatID,
		"chat_type": chatType,
		"msgtype":   mediaType,
		mediaType:   map[string]string{"media_id": mediaID},
	}
	return a.request(ctx, "aibot_send_msg", body)
}

func (a *Adapter) uploadWeComMedia(ctx context.Context, mediaType, filename string, data []byte) (string, error) {
	sum := md5.Sum(data) //nolint:gosec // 企微智能机器人分片上传协议要求 md5 校验字段，非安全摘要用途。
	totalChunks := (len(data) + uploadChunkBytes - 1) / uploadChunkBytes
	initBody := map[string]any{
		"type":         mediaType,
		"filename":     filename,
		"total_size":   len(data),
		"total_chunks": totalChunks,
		"md5":          hex.EncodeToString(sum[:]),
	}
	_, initResp, err := a.requestRaw(ctx, "aibot_upload_media_init", "", initBody)
	if err != nil {
		return "", err
	}
	var initOut struct {
		UploadID string `json:"upload_id"`
	}
	if json.Unmarshal(initResp, &initOut) != nil || strings.TrimSpace(initOut.UploadID) == "" {
		return "", imgateway.ErrUnavailable
	}
	if err := a.uploadWeComChunks(ctx, initOut.UploadID, data); err != nil {
		return "", err
	}
	_, finishResp, err := a.requestRaw(ctx, "aibot_upload_media_finish", "", map[string]any{"upload_id": initOut.UploadID})
	if err != nil {
		return "", err
	}
	var finishOut struct {
		MediaID string `json:"media_id"`
	}
	if json.Unmarshal(finishResp, &finishOut) != nil || strings.TrimSpace(finishOut.MediaID) == "" {
		return "", imgateway.ErrUnavailable
	}
	return strings.TrimSpace(finishOut.MediaID), nil
}

func (a *Adapter) uploadWeComChunks(ctx context.Context, uploadID string, data []byte) error {
	for idx, off := 0, 0; off < len(data); idx, off = idx+1, off+uploadChunkBytes {
		end := min(off+uploadChunkBytes, len(data))
		chunkBody := map[string]any{
			"upload_id":   uploadID,
			"chunk_index": idx,
			"base64_data": base64.StdEncoding.EncodeToString(data[off:end]),
		}
		if err := a.request(ctx, "aibot_upload_media_chunk", chunkBody); err != nil {
			return err
		}
	}
	return nil
}
