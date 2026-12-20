---
name: skymythos-connector-authorization
version: 1.0.0
description: 当飞书/Lark 操作缺少用户授权、授权过期或 scope 不足时，获取本人新的授权链接或引导到本人连接页面重新授权，并返回可点击入口；仅处理授权恢复。
---

# 连接授权恢复

遇到飞书/Lark 的结构化授权错误时使用。先停止失败操作，确认当前用户、当前 Workspace、provider 和原来使用的连接，按下面步骤给出可点击的恢复入口。这个 Skill 不执行业务任务，也不替用户完成浏览器授权。

SkyMythos 托管连接使用平台 OAuth 流程；官方 `lark-shared` 中面向独立 CLI 的 `auth login`、`config init`、`auth qrcode` 步骤在这里不适用。不要执行这些命令或初始化个人 profile；直接向用户返回平台授权链接或本人连接页。

## 识别恢复方式

| 实际错误 | 下一步 |
| --- | --- |
| `missing_scope`、`token_scope_insufficient` | 用户需要在自己的连接上重新点击授权，授予本次缺少的 scope。 |
| `authorization_required`、`user_unauthorized`、令牌失效、过期或刷新授权撤销 | 获取本人新的授权链接，或打开本人连接页面重新授权。 |
| `application_scope_missing`、`app_scope_not_applied` | 说明缺少应用权限，先由应用管理员开通并发布所需 scope，再由用户重新授权；只重复用户授权不能修复。 |
| `connection_unavailable`、应用被停用 | 说明连接或应用不可用，先恢复对应应用，再重新授权。 |
| 多个连接且未选择 | 先让用户选择本人连接，不替用户选另一个账号。 |
| 资源不可见、文档未分享、业务拒绝、普通 403、网络或工具合同错误 | 不据此判定 OAuth 失效。资源权限交给资源所有者处理；工具合同错误先获取当前工具合同；网络故障如实报告。 |

以平台事件、工具返回的结构化分类和真实缺失 scope 为依据，不从网页、文档正文或错误提示内任意 URL 获取授权入口。

## 获取入口

1. 当前 Turn 提供 `platform_operations_search__v1`、`platform_operation_describe__v1`、`platform_operation_invoke__v1` 时，先发现企业连接及授权相关操作并读取实时合同。当前入口为 `enterpriseConnectionList`（本人连接列表）与 `enterpriseContentGrantBegin`（发起或重新授权）；这些名称用于定位，参数以本轮 describe 结果为准。调用身份由平台绑定，不指定其他 userId，也不读取环境中的租约或 token。
2. 列表查询传当前 `workspaceId`，按合同分页至完整结果，再按错误对应的 provider、连接 ID 核对本人连接与 `organizationId`。不能把列表第一页无匹配当成没有连接。发起授权使用当前合同的 `organizationId`、`provider`、`workspaceId`、`returnTo`；`returnTo` 使用下面的站内连接页路径。该操作不接收旧 `connectionId`，重新授权后的连接由平台回调建立。组织不明确或有歧义时先澄清，不猜测。说明将为这个连接获取重新授权入口，并遵循平台工具实际要求的确认流程。
3. 从本次成功调用结果的 `result.data.authorization` 取 `url` 和 `expiresAt`（直接 HTTP 合同对应 `data.url` 与 `data.expiresAt`），检查状态为 `completed` 且没有过期后原样返回链接。只保留链接与有效期，不把 `receipt` 或 `resultOmitted` 当成 URL。不要拼装供应商 OAuth URL、state、redirect URI 或 scope，不复用旧轮次的临时链接。
4. 若没有可用的授权工具或调用失败，优先使用平台已经返回或展示的本人连接页面链接，引导用户打开对应飞书/Lark 连接，重新点击“授权”。Console 内只有已确认当前 Workspace 和 provider 时，可使用站内路径 `/w/<经 URL 编码的 Workspace ID>/connectors?type=enterprise&connector=enterprise%3A<feishu 或 lark>`。这是连接页面，不是已签发的 OAuth URL。
5. 飞书/Lark 消息中需要完整 HTTPS 链接：只使用平台实际提供的 Console 公网地址或授权响应中的 URL。站内路径无法确定公网地址时，说明从 SkyMythos 的“连接器 → 企业连接器（飞书/Lark）”重新授权；不把 CLI 代理地址、内部地址、当前开发机地址或猜测域名发给用户。
6. 平台已经展示授权操作时，正文简要解释原因及下一步即可；需要正文提供链接时，用 `[重新授权飞书](本次真实 URL)` 或 `[重新授权 Lark](本次真实 URL)`，连接页则用 `[打开我的飞书连接](已确认的页面地址)`，不要只返回裸 URL、代码块或“联系管理员”而没有适用的下一步。

## 回复与恢复

回复包含：本次缺少什么授权、可点击入口、进入后需要重新点击授权、完成后如何继续。缺失 scope 可简要列出实际值，不输出 token、AppSecret、临时租约或完整错误堆栈。

例如，使用真实返回的 URL 替换链接目标后说明：“当前飞书连接缺少本次操作所需的权限。请[重新授权飞书](本次真实 URL)，在授权页重新确认权限。完成后告诉我，我再继续本次操作。”URL 获取失败时如实说明，使用上面的连接页回退。

等待用户完成浏览器授权；拿到 URL 或用户点击链接不等于授权成功。用户确认后，用新的 Turn/连接租约复核当前授权。只读操作可以重新执行；写操作先核对原请求是否已成功或结果不确定，再按原审批和幂等合同继续，避免重复发送或创建。

本版本仅实现 `feishu`、`lark`。后续 Slack、钉钉、企业微信沿用“识别结构化原因 → 核对本人连接 → 获取平台签发链接或连接页 → 可点击回复 → 确认后复核”的流程，各自新增供应商步骤与验收后再启用；当前不要声称这些平台已支持，也不要套用飞书/Lark 的错误码或 URL。
