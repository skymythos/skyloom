package nativereport

import (
	"fmt"
	"unicode/utf8"
)

// TextMessage 生成群消息的完整固定正文；标题和版本也计入渠道容量。
func TextMessage(title string, number int64, markdown string) (string, error) {
	text := fmt.Sprintf("%s · 报告 v%d\n\n%s", title, number, markdown)
	// 群出站在 5000 个字符截断；留出余量并限制字节数，超限绝不发送部分报告。
	if utf8.RuneCountInString(text) > 4500 || len(text) > 8192 {
		return "", ErrMessageSize
	}
	return text, nil
}
