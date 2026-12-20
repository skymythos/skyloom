# 自定义 LLM 网关密钥管理对接合同

本文定义 Fusion 与自定义网关之间的 v1 合同，机器可读版本见 [OpenAPI](llm-gateway-key-management.openapi.yaml)。它是对接要求，不表示任意供应商已经实现或通过验收。

## 配置与信任边界

管理员分别填写推理 URL、平台推理 Key，以及管理 API Base URL、管理 Bearer Token。管理地址是下列路径的前缀，例如 `https://gateway.example/management/v1`；路径拼接保留该前缀。使用 HTTPS；HTTP 仅允许本机回环地址。管理 Token 仅发送到管理 API，推理与模型目录请求使用推理 Key，不得混用或记录明文。管理服务必须校验 Token 所授权的 installation 及托管资源归属，拒绝跨 installation 或跨资源操作。

Fusion 生成稳定、路径安全的不透明 `request_id`；`subject_id` 是稳定的 Fusion 账号 ID，不使用邮箱。`installation_id`、`gateway_id` 和 `subject_id` 共同标识目标归属。所有响应均为裸 JSON，不使用包装 envelope；状态操作可返回无正文的 204。

## 管理 API

| 方法与路径 | 请求与成功响应 | 合同 |
| --- | --- | --- |
| `GET /capabilities` | `{ "version": "v1", "operations": ["credentials.ensure", "credentials.lookup", "credentials.set-status"] }` | 必须支持全部三项。 |
| `GET /credentials/by-request/{request_id}` | `{ "key_id": "…", "enabled": true }` | 仅查询授权范围内的请求；无结果返回 404，不返回密钥。 |
| `POST /credentials/ensure` | 请求 `{ "installation_id": "…", "gateway_id": "…", "subject_id": "…", "request_id": "…" }`；200 或 201 返回 `{ "key_id": "…", "api_key": "…", "enabled": true }` | 同一请求 ID 与相同请求内容重放必须返回同一 Key ID 和同一可用明文，不创建新 Key；同 ID 不同内容或独立请求与已有托管资源冲突时返回 409，不静默认领或轮换。 |
| `POST /credentials/status/{key_id}` | 请求 `{ "enabled": false }`；返回 `{ "key_id": "…", "enabled": false }` 或 204 | `true` 恢复，`false` 停用；重复设置相同状态幂等，必须校验托管归属。 |

创建请求超时不说明远端是否成功：保留原 `request_id` 和完整请求，以同一请求重试 `ensure`，取得同一明文并保存；`lookup` 可确认资源存在，但不能代替明文重交付。不得换 ID 重试或静默生成另一把 Key。远端应原子地保存请求、资源与重交付所需材料，避免并发重复创建；若无法安全重交付，不满足本合同。

401 表示管理凭据无效，403 表示权限或归属不足，404 表示资源不存在，409 表示请求或托管资源冲突，422 表示输入无效，429 表示限流，5xx 表示服务端失败。对于 429、5xx、网络故障与超时，调用方可按原请求 ID 退避重试；不能将错误当作不存在或成功。

## 模型目录

使用推理凭据访问推理服务的 `/v1/models`，基础兼容合同只要求 `data[].id`。响应顶层显式声明 `catalog_version: "ai-gateway.v1"` 时，Fusion 可读取已知扩展：`context_size` / `context_window`、`max_output_tokens` / `max_completion_tokens`、`capabilities` 中的 `anthropic_messages`、`responses`、`chat_completions`，以及 `billing_unit`、`pricing_headline`、`price_items`。无版本或未知版本按 ID-only 处理；容量应为有效正整数，价格只在明确 USD 和 `billing_unit: "1M"`、明细单位 `/1M` 等条件满足时导入，冲突或阶梯价格不推断固定价。字段及冲突规则见 [模型发现记录](../../../../context-kg/technical/adr/apigo-model-discovery.md)。目录存在不等于推理健康。
