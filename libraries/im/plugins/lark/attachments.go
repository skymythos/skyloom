package lark

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
	larkcontact "github.com/larksuite/oapi-sdk-go/v3/service/contact/v3"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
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
	if len(resources) > 0 {
		return resources
	}
	if m.RawContentType == "file" || m.RawContentType == "image" {
		return directMediaResources(m.RawContentType, m.Content)
	}
	if m.RawContentType == "post" {
		return postMediaResources(rawMessageContent(m))
	}
	return nil
}

func directMediaResources(kind, content string) []channeltypes.Resource {
	var raw struct {
		FileKey  string `json:"file_key"`
		ImageKey string `json:"image_key"`
		FileName string `json:"file_name"`
	}
	if json.Unmarshal([]byte(content), &raw) != nil {
		return nil
	}
	key := raw.FileKey
	if kind == "image" {
		key = raw.ImageKey
	}
	return []channeltypes.Resource{{Type: kind, FileKey: key, FileName: raw.FileName}}
}

func rawMessageContent(m *channeltypes.NormalizedMessage) string {
	if event, ok := m.RawEvent.(*larkim.P2MessageReceiveV1); ok && event != nil && event.Event != nil && event.Event.Message != nil {
		if raw := strings.TrimSpace(derefString(event.Event.Message.Content)); raw != "" {
			return raw
		}
	}
	return strings.TrimSpace(m.Content)
}

type postNode struct {
	Tag      string `json:"tag"`
	ImageKey string `json:"image_key"`
	FileKey  string `json:"file_key"`
	FileName string `json:"file_name"`
}

type postBody struct {
	Content [][]postNode `json:"content"`
}

func decodePostBodies(raw string) []postBody {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return nil
	}
	var direct postBody
	if json.Unmarshal([]byte(trimmed), &direct) == nil && len(direct.Content) > 0 {
		return []postBody{direct}
	}
	var localized map[string]json.RawMessage
	if json.Unmarshal([]byte(trimmed), &localized) != nil {
		return nil
	}
	bodies := make([]postBody, 0, len(localized))
	keys := make([]string, 0, len(localized))
	for k := range localized {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		var body postBody
		if json.Unmarshal(localized[k], &body) == nil && len(body.Content) > 0 {
			bodies = append(bodies, body)
		}
	}
	return bodies
}

func postMediaResources(raw string) []channeltypes.Resource {
	var out []channeltypes.Resource
	for _, body := range decodePostBodies(raw) {
		for _, row := range body.Content {
			for _, node := range row {
				if r, ok := postNodeResource(node); ok {
					out = append(out, r)
				}
			}
		}
	}
	return out
}

func postNodeResource(node postNode) (channeltypes.Resource, bool) {
	switch strings.TrimSpace(node.Tag) {
	case "img":
		if strings.TrimSpace(node.ImageKey) == "" {
			return channeltypes.Resource{}, false
		}
		return channeltypes.Resource{Type: "image", FileKey: strings.TrimSpace(node.ImageKey)}, true
	case "file":
		if strings.TrimSpace(node.FileKey) == "" {
			return channeltypes.Resource{}, false
		}
		return channeltypes.Resource{Type: "file", FileKey: strings.TrimSpace(node.FileKey), FileName: strings.TrimSpace(node.FileName)}, true
	default:
		return channeltypes.Resource{}, false
	}
}

func InspectUnsupportedMedia(payload []byte) []string {
	if len(payload) == 0 {
		return nil
	}
	var env struct {
		RawContentType string `json:"raw_content_type"`
		Content        string `json:"content"`
		RawEvent       struct {
			Event struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"event"`
		} `json:"raw_event"`
	}
	if json.Unmarshal(payload, &env) != nil {
		return nil
	}
	msgType := strings.ToLower(strings.TrimSpace(env.RawContentType))
	switch msgType {
	case "", "text", "image", "file":
		return nil
	case "post":
		raw := strings.TrimSpace(env.RawEvent.Event.Message.Content)
		if raw == "" {
			raw = strings.TrimSpace(env.Content)
		}
		return inspectPostUnsupportedMedia(raw)
	default:
		return []string{msgType}
	}
}

func inspectPostUnsupportedMedia(raw string) []string {
	var out []string
	for _, body := range decodePostBodies(raw) {
		for _, row := range body.Content {
			for _, node := range row {
				tag := strings.ToLower(strings.TrimSpace(node.Tag))
				if (tag == "media" || tag == "audio") && !slices.Contains(out, tag) {
					out = append(out, tag)
				}
			}
		}
	}
	return out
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
