// Package im 汇集编译期 IM 插件，不启动独立服务或动态加载代码。
package im

import (
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/dingtalk"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/slack"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/wecom"
)

// NewRegistry 汇集受支持的 IM；飞书与 Lark 共享协议实现，保留各自配置身份。
func NewRegistry() (*imgateway.Registry, error) {
	open := func(config imgateway.AdapterConfig) (imgateway.Adapter, error) {
		return lark.NewOfficialSDKAdapter(config)
	}
	capabilities := imgateway.Capabilities{Streaming: true, Threads: true, Actions: true, Files: true, MessageUpdates: true, GroupMessages: imgateway.CoverageSubscribedMessages}
	return imgateway.NewRegistry(
		imgateway.Provider{ID: "feishu", Capabilities: capabilities, Open: open},
		imgateway.Provider{ID: "lark", Capabilities: capabilities, Open: open},
		slack.Provider(),
		wecom.Provider(),
		dingtalk.Provider(),
	)
}
