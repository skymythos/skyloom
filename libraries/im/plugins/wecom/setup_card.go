package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

const setupCardType = "button_interaction"

var setupTaskID = regexp.MustCompile(`^[a-zA-Z0-9_@-]{1,128}$`)

type templateCard struct {
	Type      string              `json:"card_type"`
	TaskID    string              `json:"task_id"`
	MainTitle map[string]string   `json:"main_title"`
	Subtitle  string              `json:"sub_title_text,omitempty"`
	Buttons   []map[string]string `json:"button_list"`
	Rows      []map[string]string `json:"horizontal_content_list,omitempty"`
}

// renderSetupCard 保留选择说明和全部选项。超过企微六按钮限制或名称放不下时，沿用文本选择。
// 短按钮无法显示完整名称时，以编号匹配卡片中的名称行，避免截断后选错目标。
func renderSetupCard(reply imgateway.Reply) *templateCard {
	c := reply.Setup
	if c == nil || reply.Streaming || len(c.Options) > 6 || !setupTaskID.MatchString(c.Token) {
		return nil
	}
	text := strings.TrimSpace(reply.Text)
	if !fitsCardText(c, text) {
		return nil
	}
	card := &templateCard{Type: setupCardType, TaskID: c.Token, MainTitle: map[string]string{"title": c.Title, "desc": c.Prompt}, Subtitle: text}
	for i, option := range c.Options {
		label := option.Label
		length := utf8.RuneCountInString(label)
		if length > 26 {
			return nil
		}
		if length > 10 {
			label = "选项" + strconv.Itoa(i+1)
			card.Rows = append(card.Rows, map[string]string{"keyname": label, "value": option.Label})
		}
		card.Buttons = append(card.Buttons, map[string]string{"text": label, "key": option.Value})
	}
	return card
}

func fitsCardText(c *imgateway.RoleSetupCard, text string) bool {
	return utf8.RuneCountInString(c.Title) <= 26 && utf8.RuneCountInString(c.Prompt) <= 30 && utf8.RuneCountInString(text) <= 112
}

type templateCardSelection struct {
	TaskID   string `json:"task_id"`
	EventKey string `json:"event_key"`
	CardType string `json:"card_type"`
}

type templateCardEvent struct {
	message
	Event struct {
		Type string `json:"eventtype"`
		templateCardSelection
		Nested *templateCardSelection `json:"template_card_event"`
	} `json:"event"`
}

func (e templateCardEvent) selection() (templateCardSelection, bool) {
	selected := e.Event.templateCardSelection
	if nested := e.Event.Nested; nested != nil {
		if conflictingCardSelection(selected, *nested) {
			return templateCardSelection{}, false
		}
		selected = *nested
	}
	return selected, (selected.CardType == "" || selected.CardType == setupCardType) && setupTaskID.MatchString(selected.TaskID) && selected.EventKey != ""
}

// 厂商 SDK 示例与早期协议中的卡片字段层级不同。两者同时出现时，只接受一致的字段。
func conflictingCardSelection(flat, nested templateCardSelection) bool {
	return flat.TaskID != "" && flat.TaskID != nested.TaskID ||
		flat.EventKey != "" && flat.EventKey != nested.EventKey ||
		flat.CardType != "" && flat.CardType != nested.CardType
}

func (e templateCardEvent) target() (imgateway.ChatType, string) {
	switch e.ChatType {
	case "group":
		return imgateway.ChatTypeGroup, e.ChatID
	case "":
		if e.ChatID != "" {
			return imgateway.ChatTypeGroup, e.ChatID
		}
		return imgateway.ChatTypeDirect, e.From.UserID
	case "single":
		if e.ChatID == "" {
			return imgateway.ChatTypeDirect, e.From.UserID
		}
	}
	return "", ""
}

func (a *Adapter) setupAction(f frame) (imgateway.RoleSetupAction, bool) {
	var e templateCardEvent
	if a.cfg.RoleSetup == nil || f.Headers.RequestID == "" || json.Unmarshal(f.Body, &e) != nil {
		return imgateway.RoleSetupAction{}, false
	}
	if e.Type != "event" || e.Event.Type != "template_card_event" || !a.trustedMessage(e.message) {
		return imgateway.RoleSetupAction{}, false
	}
	selection, ok := e.selection()
	if !ok {
		return imgateway.RoleSetupAction{}, false
	}
	kind, chat := e.target()
	action := imgateway.RoleSetupAction{Role: a.cfg.RoleIngress, Provider: "wecom", ChatType: kind, ChatID: chat, MessageID: e.ID, SenderID: e.From.UserID, Token: selection.TaskID, CardTaskID: selection.TaskID, Value: selection.EventKey}
	return action, action.Valid()
}

// handleSetupEvent 只把可信卡片点击交给角色工作选择，领域层核对卡片回执和原操作者。
// 明确拒绝的点击不影响其余消息。持久写入故障保留给上层连接监督处理。
func (a *Adapter) handleSetupEvent(ctx context.Context, f frame) error {
	action, ok := a.setupAction(f)
	if !ok {
		return nil
	}
	// 读取回执的 goroutine 与消费点击的 goroutine 并行。等在途发送保存检查点，
	// 让紧跟 ACK 的点击也能核对卡片。调用业务前释放锁，避免阻塞后续回复。
	a.deliveryMu.Lock()
	ready := a.roleReady()
	a.deliveryMu.Unlock()
	if !ready {
		return imgateway.ErrIdentityUnverified
	}
	err := a.cfg.RoleSetup.HandleRoleSetup(ctx, action)
	if errors.Is(err, imgateway.ErrInvalid) || errors.Is(err, imgateway.ErrForbidden) {
		return nil
	}
	return err
}
