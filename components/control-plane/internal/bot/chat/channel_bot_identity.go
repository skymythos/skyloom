package workspaceagent

import (
	"context"
	"strings"
	"unicode"
)

const maxChannelBotDisplayNameRunes = 64

type (
	channelBotDisplayNameKey struct{}
	imChannelTurnKey         struct{}
)

// WithIMChannelTurn 在服务端可信上下文中标记本轮请求来自 IM 渠道。
func WithIMChannelTurn(ctx context.Context) context.Context {
	return context.WithValue(ctx, imChannelTurnKey{}, true)
}

// IsIMChannelTurn 判断本轮请求是否来自可信 IM 渠道入口。
func IsIMChannelTurn(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	if marked, _ := ctx.Value(imChannelTurnKey{}).(bool); marked {
		return true
	}
	return ChannelBotDisplayNameFromContext(ctx) != ""
}

// WithChannelBotDisplayName 在服务端可信上下文中记录当前 IM 渠道识别到的机器人名称。
// 清洗后的空名称不覆盖已有上下文；调用方不得传入未核验的外部请求正文。
func WithChannelBotDisplayName(ctx context.Context, name string) context.Context {
	cleaned := CleanBotDisplayName(name)
	if cleaned == "" {
		return ctx
	}
	return context.WithValue(ctx, channelBotDisplayNameKey{}, cleaned)
}

// ChannelBotDisplayNameFromContext 读取服务端可信上下文中的当前 IM 机器人展示名。
func ChannelBotDisplayNameFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	value, _ := ctx.Value(channelBotDisplayNameKey{}).(string)
	return CleanBotDisplayName(value)
}

// CleanBotDisplayName 去除控制字符、换行与提示词分隔符，并按 rune 长度截断。
func CleanBotDisplayName(value string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '「' || r == '」' {
			return -1
		}
		return r
	}, value)
	cleaned = strings.TrimSpace(cleaned)
	runes := []rune(cleaned)
	if len(runes) > maxChannelBotDisplayNameRunes {
		cleaned = strings.TrimSpace(string(runes[:maxChannelBotDisplayNameRunes]))
	}
	return cleaned
}

func appendIMOriginInstruction(ctx context.Context, snapshot *InstructionSnapshot, fromIM bool) *InstructionSnapshot {
	if !fromIM {
		return snapshot
	}
	if snapshot == nil {
		snapshot = &InstructionSnapshot{}
	}
	snapshot.Sources = append(snapshot.Sources, InstructionSource{
		Kind:    "channel_origin",
		ID:      "im",
		Name:    ChannelBotDisplayNameFromContext(ctx),
		Version: "1",
		Enabled: false,
	})
	return snapshot
}

func HasIMOriginInstruction(snapshot *InstructionSnapshot) bool {
	return hasIMOriginInstruction(snapshot)
}

func hasIMOriginInstruction(snapshot *InstructionSnapshot) bool {
	if snapshot == nil {
		return false
	}
	for _, source := range snapshot.Sources {
		if source.Kind == "channel_origin" && source.ID == "im" {
			return true
		}
	}
	return false
}
