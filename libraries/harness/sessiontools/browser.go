package sessiontools

import (
	"errors"
	"math"
	"net/url"
	"strings"
)

const (
	// BrowserToolName 是可视浏览器操作工具的稳定名称。
	BrowserToolName = "skymythos_browser_use__v1"
	// BrowserDescription 限定工具只能使用用户授权当前会话控制的浏览器。
	BrowserDescription = "操作用户已在右侧浏览器面板允许本会话控制的可视浏览器。可观察、导航、点击、输入、按键、滚动或截图；未开启或未授权时请用户回到右侧浏览器开启本会话控制，不得隐式接管。"
	// BrowserInputSchema 是浏览器操作的输入合同。
	BrowserInputSchema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["observe","navigate","click","type","key","scroll","screenshot"]},"url":{"type":"string","maxLength":8192},"selector":{"type":"string","maxLength":2048},"role":{"type":"string","maxLength":128},"name":{"type":"string","maxLength":2048},"text":{"type":"string","maxLength":16384},"key":{"type":"string","maxLength":128},"x":{"type":"number","description":"Horizontal position in viewport CSS pixels; use this tool screenshots for visual coordinates."},"y":{"type":"number","description":"Vertical position in viewport CSS pixels."},"deltaX":{"type":"number"},"deltaY":{"type":"number"},"screenshot":{"type":"boolean"}}}`
	// BrowserOutputSchema 是不含图片数据的文本结果合同；图片作为 MCP ImageContent 返回。
	BrowserOutputSchema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string"},"url":{"type":"string"},"title":{"type":"string"},"snapshot":{"type":"string"},"mimeType":{"type":"string"}}}`
)

// BrowserInput 描述一次绑定当前会话的浏览器操作。
type BrowserInput struct {
	Action     string   `json:"action"`
	URL        string   `json:"url,omitempty"`
	Selector   string   `json:"selector,omitempty"`
	Role       string   `json:"role,omitempty"`
	Name       string   `json:"name,omitempty"`
	Text       string   `json:"text,omitempty"`
	Key        string   `json:"key,omitempty"`
	X          *float64 `json:"x,omitempty"`
	Y          *float64 `json:"y,omitempty"`
	DeltaX     float64  `json:"deltaX,omitempty"`
	DeltaY     float64  `json:"deltaY,omitempty"`
	Screenshot bool     `json:"screenshot,omitempty"`
}

// BrowserResult 表示操作结果；Screenshot 是纯 base64 编码的图片。
type BrowserResult struct {
	URL        string `json:"url,omitempty"`
	Title      string `json:"title,omitempty"`
	Snapshot   string `json:"snapshot,omitempty"`
	Action     string `json:"action"`
	Screenshot string `json:"screenshot,omitempty"`
	MIMEType   string `json:"mimeType,omitempty"`
}

// ValidateBrowserInput 检查操作的参数和动作边界；服务仍须校验会话控制许可。
func ValidateBrowserInput(in BrowserInput) error {
	if !browserLengthsValid(in) {
		return errors.New("browser argument exceeds limit")
	}
	if !browserCoordinatesValid(in) {
		return errors.New("invalid browser coordinates")
	}
	if !browserActionValid(in) {
		return errors.New("invalid browser arguments")
	}
	return nil
}

func browserLengthsValid(in BrowserInput) bool {
	return len(in.URL) <= 8192 && len(in.Selector) <= 2048 && len(in.Role) <= 128 && len(in.Name) <= 2048 && len(in.Text) <= 16384 && len(in.Key) <= 128
}

func browserCoordinatesValid(in BrowserInput) bool {
	if (in.X == nil) != (in.Y == nil) {
		return false
	}
	if !finite(in.DeltaX) || !finite(in.DeltaY) || math.Abs(in.DeltaX) > 10000 || math.Abs(in.DeltaY) > 10000 {
		return false
	}
	return in.X == nil || finite(*in.X) && finite(*in.Y) && *in.X >= 0 && *in.Y >= 0
}

func browserHasTarget(in BrowserInput) bool {
	return in.Selector != "" || in.Role != "" || in.Name != "" || in.X != nil
}
func browserTargetValid(in BrowserInput) bool {
	if in.Selector != "" {
		return in.Role == "" && in.Name == "" && in.X == nil
	}
	if in.Role != "" {
		return in.Name != "" && in.X == nil
	}
	return in.Name == "" && in.X != nil
}
func browserNoMotion(in BrowserInput) bool { return in.DeltaX == 0 && in.DeltaY == 0 }
func browserNoTargetOrText(in BrowserInput) bool {
	return !browserHasTarget(in) && in.Text == "" && in.Key == ""
}
func browserURLValid(raw string) bool {
	if raw == "about:blank" {
		return true
	}
	parsed, err := url.Parse(raw)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" && parsed.User == nil
}
func browserActionValid(in BrowserInput) bool {
	switch in.Action {
	case "observe", "screenshot":
		return browserObserveValid(in)
	case "navigate":
		return browserNavigateValid(in)
	case "click":
		return browserClickValid(in)
	case "type":
		return browserTypeValid(in)
	case "key":
		return browserKeyValid(in)
	case "scroll":
		return browserScrollValid(in)
	default:
		return false
	}
}

func browserObserveValid(in BrowserInput) bool {
	return in.URL == "" && browserNoTargetOrText(in) && browserNoMotion(in)
}
func browserNavigateValid(in BrowserInput) bool {
	return browserURLValid(in.URL) && browserNoTargetOrText(in) && browserNoMotion(in)
}
func browserClickValid(in BrowserInput) bool {
	return browserTargetValid(in) && in.URL == "" && in.Text == "" && in.Key == "" && browserNoMotion(in)
}
func browserTypeValid(in BrowserInput) bool {
	return in.URL == "" && in.Key == "" && browserNoMotion(in) && (!browserHasTarget(in) || browserTargetValid(in))
}
func browserKeyValid(in BrowserInput) bool {
	return strings.TrimSpace(in.Key) != "" && in.URL == "" && !browserHasTarget(in) && in.Text == "" && browserNoMotion(in)
}
func browserScrollValid(in BrowserInput) bool {
	return in.URL == "" && browserNoTargetOrText(in) && !browserNoMotion(in)
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }
