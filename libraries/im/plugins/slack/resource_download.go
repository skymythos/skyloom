package slack

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

var ErrResourceAccess = errors.New("slack.resource_access_denied")
var ErrResourceLimit = errors.New("slack.resource_limit")
var ErrResourceUnavailable = errors.New("slack.resource_unavailable")

const resourceLimit = 8 << 20

type fileShare struct {
	TS string `json:"ts"`
}

type fileInfo struct {
	OK   bool `json:"ok"`
	File struct {
		ID         string `json:"id"`
		Size       int64  `json:"size"`
		External   bool   `json:"is_external"`
		PrivateURL string `json:"url_private_download"`
		Shares     struct {
			Public  map[string][]fileShare `json:"public"`
			Private map[string][]fileShare `json:"private"`
		} `json:"shares"`
	} `json:"file"`
}

// DownloadMessageResource 只下载 Slack 确认属于指定频道和消息的文件，不能使用入站 URL。
// 无权限或缺少归属证据返回 ErrResourceAccess；响应超限返回 ErrResourceLimit。
// 不跟随重定向，防止 token 被转发到非预期主机；远程 URL 不进入错误信息。
func DownloadMessageResource(ctx context.Context, botToken, chatID string, attachment groupcontext.Attachment) ([]byte, error) {
	return downloadMessageResource(ctx, newResourceHTTPClient(), botToken, chatID, attachment)
}

func newResourceHTTPClient() *http.Client {
	return safehttp.NewWithHeaderTimeout(20*time.Second, 20*time.Second, true)
}

func downloadMessageResource(ctx context.Context, client *http.Client, token, chat string, attachment groupcontext.Attachment) ([]byte, error) {
	info, err := inspectMessageResource(ctx, client, token, chat, attachment)
	if err != nil {
		return nil, err
	}
	if resourceSizeInvalid(info.File.Size) {
		return nil, ErrResourceLimit
	}
	if !trustedFileURL(info.File.PrivateURL) {
		return nil, ErrResourceAccess
	}
	return resourceRequest(ctx, client, token, info.File.PrivateURL, resourceLimit)
}

func inspectMessageResource(ctx context.Context, client *http.Client, token, chat string, attachment groupcontext.Attachment) (fileInfo, error) {
	var info fileInfo
	if token == "" || !validResourceReference(chat, attachment) {
		return info, ErrResourceAccess
	}
	endpoint := "https://slack.com/api/files.info?" + url.Values{"file": {attachment.ResourceKey}}.Encode()
	raw, err := resourceRequest(ctx, client, token, endpoint, maxBody)
	if err != nil {
		return info, err
	}
	if json.Unmarshal(raw, &info) != nil || !validFileInfo(info, chat, attachment) {
		return fileInfo{}, ErrResourceAccess
	}
	return info, nil
}

func resourceSizeInvalid(size int64) bool {
	return size < 0 || size > resourceLimit
}

func validResourceReference(chat string, attachment groupcontext.Attachment) bool {
	return validSlackID(chat) && validSlackID(attachment.ResourceKey) && attachment.MessageID != "" && (attachment.Kind == "file" || attachment.Kind == "image")
}

func validFileInfo(info fileInfo, chat string, attachment groupcontext.Attachment) bool {
	return info.OK && info.File.ID == attachment.ResourceKey && !info.File.External && fileBelongsToMessage(info, chat, attachment.MessageID)
}

func validSlackID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if c < 'A' || c > 'Z' {
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	return true
}

func fileBelongsToMessage(info fileInfo, chat, message string) bool {
	for _, shares := range [][]fileShare{info.File.Shares.Public[chat], info.File.Shares.Private[chat]} {
		for _, share := range shares {
			if share.TS == message {
				return true
			}
		}
	}
	return false
}

func trustedFileURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host == "files.slack.com" && u.User == nil && u.Fragment == ""
}

func resourceRequest(ctx context.Context, client *http.Client, token, endpoint string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, ErrResourceAccess
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return nil, ErrResourceUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound {
			return nil, ErrResourceAccess
		}
		return nil, ErrResourceUnavailable
	}
	return readResource(resp, limit)
}

func readResource(resp *http.Response, limit int64) ([]byte, error) {
	if resp.ContentLength > limit {
		return nil, ErrResourceLimit
	}
	body, err := safeio.ReadAllLimit(resp.Body, limit)
	if err != nil {
		if errors.Is(err, safeio.ErrLimitExceeded) {
			return nil, ErrResourceLimit
		}
		return nil, ErrResourceUnavailable
	}
	return body, nil
}
