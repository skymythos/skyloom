---
type: Architecture Decision
title: 飞书与 Lark Agent Chat 卡片及权限
description: 私聊和群聊的逐次鉴权、服务身份、官方交互卡片和持久操作回调合同。
tags: [lark, feishu, agent-chat, authorization]
status: stable
updated: 2026-09-23
---

# 飞书与 Lark Agent Chat 卡片及权限

用户确认私聊、群聊、问答、任务执行、进度回传、协作和审批均属于目标能力，并要求官方卡片 OpenAPI 承载 Agent Chat 交互。本决策更新[早期接入切片](lark-knowledge-agent-integration.md)中“群聊关闭”的旧限制；接入状态必须以当前代码及验证证据为准。

## 身份与权限

外部 chat、thread、message 和卡片 value 仅作定位。每条消息、每次卡片点击、后台执行和结果投递都检查当前绑定、有效平台身份、Workspace 访问权限与群允许列表；权限依赖缺失或失败时拒绝。旧会话不能绕过解绑、禁用或重绑。

个人私聊使用绑定用户的 Agent Session；私聊公共助手使用助手服务身份，但发言人必须有目标 Workspace 权限。群绑定到 Agent Cowork，群成员身份不等于平台权限；通过身份映射的 Workspace 成员才可发起/续聊。共享执行始终使用助手服务用户，不能借用发言人的个人环境或凭据。私聊与群聊沿用各自 Conversation，禁止用外部线程改写执行归属。

群任务的取消、重试和回答由该轮发起人或 Workspace 管理员操作；群审批由 Workspace 管理员操作。个人私聊只允许该轮发起人操作。该规则是当前明确的审批角色，未来指定审批人应通过独立配置和测试扩展，不能把“群成员”直接解释为审批人。

操作 inbox 记录原始外部操作者和已解析的平台 User ID；执行前再次检查解析结果不变、权限仍有效、卡片 message ID 与原 Turn/Conversation/thread 精确匹配。更新后的绑定不能接管旧卡片。

## 卡片与运行状态

使用官方 Go SDK、消息发送/回复/更新 OpenAPI 和 JSON 2.0 卡片；卡片回传走官方长连接 `card.action.trigger`。每轮使用一张持续更新的卡片，显示回答 Markdown、计划、当前工具、状态、等待审批或回答。只展示回答和已公开活动，不展示模型内部思考。

回答超过 12,000 字节时卡片显示 UTF-8 安全预览，终态通过官方文件上传与线程回复 API 交付完整 Markdown 文件；需授予对应文件发送权限。

进度通过 Workspace Agent 的读取接口统一获取；个人 SQLite 会话和群助手 PostgreSQL 会话都按其执行身份读取，不能用 PostgreSQL 的 Turn 表代替个人会话权威。轮询使用 Provider/Tenant 独立游标，单个环境故障不能阻塞同批其他会话；卡片更新节流，终态及时投递。

卡片回调只验证和持久入队，快速返回“已提交”；后台重新鉴权后调用现有取消、重试、原生权限回复及问题回答 API。入队成功不是动作完成。重复点击沿用同一逻辑操作 ID；同一问题或审批换答案返回冲突。执行结果未知时保留重试与租约，不凭 HTTP 超时宣称已拒绝或已完成。

群聊知识和工具权限由助手服务身份及平台既有资源权限决定；本改动不把成员个人 Knowledge、文件或私聊历史复制到群。群内已经发送的可见内容无法通过平台撤权自动从成员记忆或转发副本中删除；撤权停止后续处理和投递。

## 配置及证据

沿用「设置 → 企业 IM → 飞书/Lark → 平台 Bot」同一个自建应用；当前配置模型同一时刻启用一个平台 Bot 渠道。旧 `imbot` HTTP callback 配置不是本轮卡片链路。

详见[配置与验收清单](../../quality/lark-agent-chat-acceptance.md)。本地数据库/SDK 替身验证与 OrbStack 健康不代表真实租户事件、卡片显示、审批或模型工具执行已验收。音视频、图片/文件上传转换以及飞书原生审批产品不是本轮卡片协议自动获得的能力。

官方依据：[飞书卡片实体接口](https://open.feishu.cn/document/cardkit-v1/card/create)、[飞书卡片流式文本接口](https://open.feishu.cn/document/cardkit-v1/card-element/content)、[官方 Go SDK](https://github.com/larksuite/oapi-sdk-go)。原 Agent Chat 群聊投递采用 IM 卡片原位更新；不将定期更新描述成 CardKit token 级打字机效果。2026-09-22 平台 Bot 默认助手与开发机私聊新增 CardKit 原生流式投递，持久序列、超长结果与模型 RPC 合同见[平台 Bot ADR](lark-platform-bot-commands.md#cardkit-流式回复)。


## 2026-09-22 平台默认助手与指令进入 Fusion Bot

用户明确的目标为一个平台级 Bot：普通消息默认进入平台智能助手；通过 `/fusion-bot` 选择对应开发机后，后续消息进入所选开发机的 Fusion Bot 会话。平台智能助手不是 Agent Cowork 公共助手，平台级 Bot 也不固定绑定某个默认 Workspace。

这条目标修正了前文把显式私聊 ChatBinding 当成全部私聊前提的局限。当前实现仍先查询静态 ChatBinding，无绑定即拒绝；默认平台助手路由与指令切换尚未实现。身份映射、实时权限、会话隔离和执行归属校验继续保留。

待确认的交互规则：切换生效范围（整个私聊或当前话题）、退出命令、重复进入时的会话选择。建议先以 `/fusion-bot` 展示本人可用开发机及当前状态，选择后显示当前目标；`/assistant` 返回平台助手，`/status` 查看目标，`/new` 在当前目标新建会话，`/help` 展示命令。以上命令除用户提出的 `/fusion-bot` 外均为建议，尚未确认为实施合同。

实现计划与实际验证边界见[任务记录](../../tasks/todo.md)，纠正见[经验记录](../../tasks/lessons.md)。

完整指令、模式状态和执行控制的建议见[平台 Bot 指令与持续会话草案](lark-platform-bot-commands.md)。该草案包含用户新增的 `/fusion-task`、`/fusion-agents`、`/context`、`/clear`、`/skill-load`，尚未实施。


## 2026-09-22 IM 源码分层决策

用户认可平台 Bot 业务、通用 imgateway 与供应商插件的职责划分，并明确本次仅调整代码组织，不独立部署。

- Control Plane 保留身份与权限、组织配置与凭据管理、平台 Bot 指令、会话路由、任务和 Skill 业务。`/thread` 全局策略由平台决定。
- imgateway 是通用代码模块，定义入站事件、投递目标、回复视图、能力声明与可靠投递合同。它不是新增服务。
- 飞书/Lark 等供应商实现集中在插件目录，负责 SDK、长连接/webhook、验签、卡片渲染、供应商错误映射及私有投递状态。插件通过静态注册和现有入口装配，参与现有程序编译。
- 沿用当前进程、容器、部署及调用方式；本次不增加独立网关进程、网络 RPC、动态插件加载或部署配置。不能为了目录拆分人为引入远程调用。
- 整理 larkbot、larkchannel 与旧 imbot 时保留现有持久数据、权限检查、租约、去重、消息顺序及业务状态与发件箱的原子提交；代码目录改变不要求拆库或搬表。

源码分层已实施，保持同进程静态装配：

| 位置 | 职责 |
| --- | --- |
| `components/control-plane/internal/platformbot` | 原 larkbot 的平台指令、会话、执行路由与业务事务 |
| `components/control-plane/internal/agentchannel` | 原 larkchannel 的身份/群绑定、逐次授权、Agent 会话与进度投影 |
| `libraries/imgateway` | 中性消息/回复/卡片视图、连接 Controller、可靠投递 Worker、静态 Provider 注册合同 |
| `libraries/plugins/im` | 当前程序编译期插件清单，注册飞书与 Lark |
| `libraries/plugins/im/lark` | 官方 SDK、长连接、CardKit、卡片渲染和文件投递 |
| `libraries/plugins/im/lark/legacy` | 原 imbot webhook 的验签、解密、消息解码和 HTTP 回执协议 |

`internal/imbot` 保留旧回调对应的业务配置、IAM、持久状态与派发，通过必填解码器和回执接口注入插件。旧 HTTP 路径仍兼容；本次没有把不同业务入口强制改成同一种会话语义。

平台回复的 Delivery 改为 `json.RawMessage`；控制面在原租约 fencing 下保存完整 JSON，插件解释 CardKit 单调序号、pending 操作和卡片定位。旧 JSON 字段、数据库表名与迁移 SQL 保持兼容。平台群聊 Guard 先用完整平台事件重新授权，再转换成中性 Reply；插件无法借此取得平台身份或选择执行目标。

消息 Outbox 与平台 Bot Reply 各自保留业务事务及投递租约。主聊天进度的终态超长正文使用 Outbox 文件投递，不再伪造一个不存在于 Bot Reply 表中的卡片回复。文件完整正文、冻结位置与稳定 UUID 由协议回归覆盖。

依赖门禁禁止 imgateway 导入具体插件/供应商 SDK，也禁止控制面业务生产代码导入 IM 插件。插件仅由入口静态装配；测试可通过公开接口验证完整链路。验收证据见[实施 Review](../../tasks/todo.md#2026-09-22-im-源码分层实施)，本次未部署或发送真实飞书消息。

## 2026-09-23 平台助手回答操作

用户确认优先提供复制、重新回答和继续追问。卡片采用原生轻灰身份栏、自然 Markdown 正文和默认收起的辅助区域；普通回答不重复欢迎介绍。

- 平台助手最终问答显示“重新回答”及确认提示，保留旧卡片，对原问题生成新回答。模型输入移除上一版问答，保留该问题之前的上下文；结果沿用会话 CAS、流式快照和最终回复事务。
- “继续追问”在折叠面板内使用独立多行 input，其内置提交图标触发 callback，文本来自 action.input_value。保留原回答上下文；斜杠开头的追问也作为普通文本，不触发管理指令。
- 官方按钮协议未提供剪贴板行为。“复制文本”展开原文代码区域，提示使用客户端选择复制，不宣称一键剪贴板支持。超长复制区退化为预览或正文复制提示，不能挤占正文预算；超长正文继续发送完整 Markdown 文件。
- 回答操作仅对无 Workspace 的平台助手真实终态问答开放。命令提示、流式中间帧和 Fusion Bot/Task 执行不借用“重新回答”语义。结束时完整更新同一卡片并关闭流式模式；旧 pending settings 仍可恢复。
- 持久保存中性 external_message_id；cardId、sequence、pending 仍留在供应商 Delivery 内。回调按内部 Reply ID 查库，核对 provider、tenant、chat、外部消息、原发言人、当前平台身份、权限及会话版本，执行前再次检查。会话变更后拒绝旧卡片操作，不改投新会话。
- 原回答、动作与追问内容构成稳定操作 ID，重复回调不重复入队。通过平台 Bot inbox/Engine 执行；回调成功仅表示受理。原回复的主聊天/话题位置保持冻结。
- 流式结束时正文、Event、Session 同事务更新，确保追问获得最终上下文；存储同时约束外部定位不可变、租约 fencing 和终态不回退。

官方协议：[按钮](https://open.feishu.cn/document/uAjLw4CM/ukzMukzMukzM/feishu-cards/card-json-v2-components/interactive-components/button)、[输入框](https://open.feishu.cn/document/uAjLw4CM/ukzMukzMukzM/feishu-cards/card-json-v2-components/interactive-components/input)、[折叠面板](https://open.feishu.cn/document/uAjLw4CM/ukzMukzMukzM/feishu-cards/card-json-v2-components/containers/collapsible-panel)。form 只能置于根层，本轮不嵌入折叠面板。

实现入口：platformbot/reply_actions.go、飞书插件 platform_reply_card.go。本地协议与独立数据库测试不代表真实客户端验收；未部署、未向用户聊天发送验收消息。证据见[任务 Review](../../tasks/todo.md)。
