package lark

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

var ErrResourceLimit = errors.New("lark.resource_limit")
var ErrResourceAccess = errors.New("lark.resource_access_denied")

const (
	MaxMessageResourceBytes = 16 << 20
	resourceLimit           = MaxMessageResourceBytes
)

// DownloadMessageResource 按原安装下载指定消息附件。固定官方区域，禁重定向，SDK 缓冲前限制响应体。
func DownloadMessageResource(ctx context.Context, c SDKConfig, a gc.Attachment) ([]byte, error) {
	if c.AppID == "" || c.AppSecret == "" || (c.Domain != larkDomain && c.Domain != feishuDomain) || a.MessageID == "" || a.ResourceKey == "" || strings.ContainsAny(a.ResourceKey, "/\\\x00\r\n") {
		return nil, errors.New("lark.invalid_resource")
	}
	client := lark.NewClient(c.AppID, c.AppSecret, lark.WithOpenBaseUrl(c.Domain), lark.WithHttpClient(safehttp.NewWithTransport(resourceTransport{}, 20*time.Second, true)))
	return downloadMessageResource(ctx, client, a)
}

func downloadMessageResource(ctx context.Context, client *lark.Client, a gc.Attachment) ([]byte, error) {
	req := larkim.NewGetMessageResourceReqBuilder().MessageId(a.MessageID).FileKey(a.ResourceKey).Type(a.Kind).Build()
	resp, err := client.Im.MessageResource.Get(ctx, req)
	if resourceDenied(resp) {
		return nil, ErrResourceAccess
	}
	if err != nil {
		return nil, errors.New("lark.resource_download_failed")
	}
	if resp == nil || !resp.Success() || resp.File == nil {
		return nil, ErrResourceAccess
	}
	body, err := safeio.ReadAllLimit(resp.File, resourceLimit)
	if errors.Is(err, safeio.ErrLimitExceeded) {
		return nil, ErrResourceLimit
	}
	return body, err
}

type resourceTransport struct{}

func (resourceTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil {
		resp.Body = &resourceBody{Reader: io.LimitReader(resp.Body, resourceLimit+1), Closer: resp.Body}
	}
	return resp, err
}

type resourceBody struct {
	io.Reader
	io.Closer
}

func resourceDenied(resp *larkim.GetMessageResourceResp) bool {
	return resp != nil && resp.ApiResp != nil && (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusNotFound)
}
