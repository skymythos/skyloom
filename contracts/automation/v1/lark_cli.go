package automation

import (
	"errors"
	"strings"
)

// SelectedLarkCLIConnection 读取节点明确冻结的连接 ID；租约内容只能由控制面提供。
func SelectedLarkCLIConnection(node Node) (string, error) {
	selected := node.LarkConnectionID
	if selected != strings.TrimSpace(selected) || len(selected) > 256 || strings.ContainsAny(selected, "\x00\r\n") {
		return "", errors.New("invalid automation CLI connection selection")
	}
	for _, variable := range node.Environment {
		if variable.Name == "FUSION_LARK_CLI_CONNECTIONS" || variable.Name == "FUSION_LARK_CLI_CONNECTION_ID" {
			return "", errors.New("automation cannot override managed CLI credentials")
		}
	}
	return selected, nil
}
