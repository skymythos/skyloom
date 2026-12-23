package imgateway

import "strings"

// SenderKind 是适配器根据供应商原始事件得到的可信发送者类别。零值表示旧的
// 平台助手路径没有做分类；角色 Bot 事件只有明确的 SenderKindUser 才会被受理。
type SenderKind string

const (
	SenderKindUser    SenderKind = "user"
	SenderKindBot     SenderKind = "bot"
	SenderKindUnknown SenderKind = "unknown"
)

// RoleIngress 是一条“角色 Bot 连接”的冻结身份。它区别于平台助手 Bot：后者是
// 组织共享的单个 Bot，没有连接维度；这里的每个值都由控制面从已验证的连接
// 记录注入到 ChannelConfig / AdapterConfig，绝不来自消息正文或供应商回调载荷。
//
// 字段全部是可比较的字符串或整数，ChannelConfig 依赖 == 判断配置是否变化，因此
// 不能在此加入 map、slice 或指针。
//
//   - ConnectionID：角色 IM 连接的稳定 ID，是所有入站、回复和持久化的命名空间。
//   - ManagedAgentID：托管 Agent 逻辑身份（不是供应商 Bot 账号，也不是平台助手 Bot）。
//   - ExternalScope：稳定的连接命名空间（新 Lark 为 AppID，Slack 为 team ID；旧 Lark 保留原值）。
//   - ExternalBotID：可被 @ 的 Bot 用户身份（Lark 为 bot.open_id）。
//   - BindingGeneration：组织接入语义代次；凭据轮换不改变它。
type RoleIngress struct {
	ConnectionID      string
	ManagedAgentID    string
	ExternalScope     string
	ExternalBotID     string
	BindingGeneration uint64
}

// IsZero 报告未配置任何角色字段。它按原值比较、不做 TrimSpace，因此只含空白
// 的字段属于“已配置但不完整”，不会被误当作旧模式。
func (role RoleIngress) IsZero() bool { return role == RoleIngress{} }

// Mode 把角色配置解释为三种互斥状态。
//
// 输入 → 输出：全零 → (false, nil)，表示旧的组织平台 Bot 模式，行为不变；
// 五个字段全部有效 → (true, nil)；只填了一部分、含首尾空白或代次为 0 →
// (false, ErrInvalid)，调用方必须拒绝启动，不能回落到旧模式。
func (role RoleIngress) Mode() (active bool, err error) {
	if role.IsZero() {
		return false, nil
	}
	for _, value := range []string{role.ConnectionID, role.ManagedAgentID, role.ExternalScope, role.ExternalBotID} {
		if value == "" || strings.TrimSpace(value) != value {
			return false, ErrInvalid
		}
	}
	if role.BindingGeneration == 0 {
		return false, ErrInvalid
	}
	return true, nil
}
