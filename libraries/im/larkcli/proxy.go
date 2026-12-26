// Package larkcli 定义官方 CLI 授权代理的消费端口，不依赖供应商插件实现。
package larkcli

import (
	"errors"
	"net/http"
)

var ErrForbidden = errors.New("lark CLI request is outside its execution scope")
var ErrUnavailable = errors.New("lark CLI upstream is unavailable")

// Access 仅在代理请求期间持有 UAT，Shared/GroupChatID 由已核验入口决定。
type Access struct {
	Provider, Token, GroupChatID, BoundChatID string
	Shared                                    bool
}

// Response 是完成授权复验前的有界供应商响应，不允许直接流向 Agent。
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}
