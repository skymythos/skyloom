package lark

import (
	"context"
	"encoding/json"
	"strings"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
	larkcontact "github.com/larksuite/oapi-sdk-go/v3/service/contact/v3"
)

// 资源只从官方 SDK 的可信消息提取；模型文本、转发和卡片不能制造下载引用。
func normalizedAttachments(provider, tenant string, m *channeltypes.NormalizedMessage) []gc.Attachment {
	resources := attachmentResources(m)
	var out []gc.Attachment
	seen := map[string]bool{}
	for _, r := range resources {
		if seen[r.FileKey] || !validSDKResource(r) {
			continue
		}
		id := gc.Digest([]byte(strings.Join([]string{provider, tenant, m.ChatID, m.MessageID, r.FileKey}, "\x00")))
		name := r.FileName
		if name == "" {
			name = "群图片"
		}
		out = append(out, gc.Attachment{ID: id, MessageID: m.MessageID, ResourceKey: r.FileKey, Name: name, Kind: r.Type})
		seen[r.FileKey] = true
	}
	return out
}

func attachmentResources(m *channeltypes.NormalizedMessage) []channeltypes.Resource {
	resources := m.Resources
	if len(resources) == 0 && (m.RawContentType == "file" || m.RawContentType == "image") {
		var raw struct {
			FileKey  string `json:"file_key"`
			ImageKey string `json:"image_key"`
			FileName string `json:"file_name"`
		}
		if json.Unmarshal([]byte(m.Content), &raw) == nil {
			key := raw.FileKey
			if m.RawContentType == "image" {
				key = raw.ImageKey
			}
			resources = []channeltypes.Resource{{Type: m.RawContentType, FileKey: key, FileName: raw.FileName}}
		}
	}
	return resources
}
func validSDKResource(r channeltypes.Resource) bool {
	return (r.Type == "file" || r.Type == "image") && r.FileKey != "" && len(r.FileKey) <= 500 && !strings.ContainsAny(r.FileKey, "/\\\x00\r\n")
}

func newUnionByOpenIDResolver(client *lark.Client) func(context.Context, string) string {
	return func(ctx context.Context, openID string) string {
		if client == nil {
			return ""
		}
		req := larkcontact.NewGetUserReqBuilder().UserId(openID).UserIdType("open_id").Build()
		resp, err := client.Contact.User.Get(ctx, req)
		if err != nil || resp == nil || !resp.Success() || resp.Data == nil || resp.Data.User == nil || resp.Data.User.UnionId == nil {
			return ""
		}
		return strings.TrimSpace(*resp.Data.User.UnionId)
	}
}

func stripMentionPlaceholder(text, key string) string {
	if key == "" {
		return text
	}
	var builder strings.Builder
	for {
		index := strings.Index(text, key)
		if index < 0 {
			builder.WriteString(text)
			return builder.String()
		}
		end := index + len(key)
		if end < len(text) && text[end] >= '0' && text[end] <= '9' {
			builder.WriteString(text[:end])
		} else {
			builder.WriteString(text[:index])
		}
		text = text[end:]
	}
}
