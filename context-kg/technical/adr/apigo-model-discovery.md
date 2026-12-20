---
type: Architecture Decision
title: ApiGo 模型目录能力识别
description: 按 Gateway 地址解析 ApiGo 容量、协议与明确的 USD 单价，回填可编辑草稿并保留通用目录兼容性。
tags: [gateway, apigo, models, protocols]
status: stable
updated: 2026-09-26
---

# ApiGo 模型目录能力识别

平台模型发现仍由 Control Plane 使用临时输入或已加密保存的平台凭据调用 `/v1/models`，不会把凭据交给浏览器。查询不保存配置；管理员检查、修改草稿并保存后，新的模型配置才生效。

## 解析边界

- 仅 HTTPS、精确主机 `api.apigo.ai`、默认端口或 443、规范化目录路径 `/v1/models` 启用 ApiGo 适配。根地址、尾斜杠及 `/v1` 后缀均使用已有 URL 规范化；其他地址保持 ID 目录语义。
- 兼容用户指定的 `context_size`，并在它缺失或无效时读取已核实实现的 `context_window`；只接受正整数且不超过 JavaScript 安全整数范围。映射至 `contextWindowTokens`，不把输出 token 限额或价格字段当上下文容量。
- 最大输出能力独立读取明确的 `max_output_tokens`；它缺失或无效时可读取 `max_completion_tokens`，只接受可精确表示的正整数并映射为 `maxOutputTokens`。缺失则保留未知，刷新未返回字段时保留已配置值；不从 context_window 推导，不采用平台固定上限。Console 可编辑并通过正常保存生效，Runtime 按[模型输出合同](/technical/adr/workspace-agent-chat-orchestration-and-memory.md)消费冻结值。
- 协议只读取 `capabilities` 对象的明确布尔 `true`：`anthropic_messages`、`responses`、`chat_completions` 分别映射为 Fusion 的 `anthropic-messages`、`openai-responses`、`openai-chat-completions`。不根据模型 ID、供应商、`vision`、`streaming` 或内部目录 `api_protocols` 推断。
- 只导入当前 Fusion 支持的三种推理协议，不将 Embeddings 或 Gemini 映射为 OpenAI。没有有效扩展信息时保留已有配置；新模型沿用现有可编辑默认值，该默认值不是发现证明。
- 扩展目录最多读取 8 MiB、保留 1000 个去重的合法模型 ID；超过大小限制、损坏或不完整 JSON 报告查询失败。

## 草稿和兼容性

Console 的 LLM 查询显式请求 `includeMetadata: true`，响应列表包含 `modelId` 与可选的上下文、输出能力、协议及 `pricing`。省略该标志仍返回模型 ID 字符串数组；Embedding 查询保持字符串目录。Console 能正规化旧字符串响应，但新字段的严格校验仍要求对应后端版本支持。

查询有效元数据回填已启用模型与新候选。已有默认协议若仍在发现集合中则保留，否则按 Messages → Responses → Chat Completions 选择；不把旧默认协议强行并入新的显式集合。之后的人工编辑可覆盖发现值，移除再添加保留本次草稿。地址变化清理旧目录元数据与已移除模型缓存，过期响应不能覆盖其他地址的草稿。具有独立 `model.baseUrl` 的模型保留自身元数据，不被 Gateway 目录覆盖。

## 证据与限制

- ApiGo 当前本地实现：`enterprises/ai-gateway/src/gateway/models.rs` 的 `ModelDetails`、`model_capabilities` 和同文件测试。公开响应使用 `context_window`，协议布尔值来自 API Key 可用协议投影；`context_size` 是本次按用户需求补充的兼容字段。
- Fusion：`components/control-plane/internal/model/gateway/model_discovery.go`、对应解析测试、HTTP 兼容测试、Console 查询与保存回归。
- 公网匿名请求返回 401 `missing_platform_authorization`。未取得公网已鉴权目录，也未验证公网部署与本地 ApiGo 源码版本一致；具体模型能力以查询返回为准。
- 验证与发布边界见 [任务 Review](/tasks/todo.md)。

## 会话容量传递与未知用量（2026-09-26）

- `/v1/models` 的 `context_window: 1000000` 与 `max_output_tokens: 384000` 分别进入 `contextWindowTokens`、`maxOutputTokens`；`max_input_tokens` 不是上下文总容量的替代字段，也不能与最大输出相加推算窗口。
- Agent 会话的新建、续轮必须把冻结模型的两个容量字段传给 Runner；本机自有 CLI 配置分支仍不注入平台模型。`LocalRequestPreparer` 与既有开发机会话、侧聊入口遵守同一传递合同。
- Codex 使用收到的容量生成模型目录及 `model_context_window`，界面显示原生运行时上报的有效窗口。固定版本 Codex 的测试中，目录容量 1,000,000 对应有效窗口 950,000；不把目录值直接覆盖到原生用量事件。
- Codex ACP 1.2.0 原先在窗口容量为空时丢弃整条用量更新。镜像适配现在将未知容量投影为 `size: 0`，保留真实 `used`；负数、非整数和超过安全整数范围的值仍不转发。Runner 与界面沿用“已用量 / 容量未知”的合同，不伪造百分比。
- 回归证据：用户提供的 DeepSeek 目录响应、LocalRequestPreparer 新建/续轮与本机隔离、真实 Codex/ACP 的已知和未知容量路径；Provider 响应为本地受控数据。生产会话升级和真实上游端到端验收另行记录，不由测试镜像证明。

## 价格自动发现（2026-09-14）

- 企业 APIGo 的 `/v1/models` 实际透传 `billing_unit`、`pricing_headline`、`price_items` 和 `time_range_prices`；不读取不存在的通用 `pricing` 字段。控制面目录的金额合同为 USD，只有明确 `billing_unit: "1M"` 才导入；`price_items` 的单位另须为 `/1M`。
- 普通单价映射：`input_usd_per_1m` / `input` → 输入；`output_usd_per_1m` / `output` → 输出；`reasoning_usd_per_1m` / `thoughts` → 推理；`cached_input_usd_per_1m` / 唯一的 `cache_read` 或 `cached_input` → 缓存读取；`cache_write_usd_per_1m` / `cache_write` → 缓存写入。只读取 JSON 数值，不推断缺失推理价格；沿用 Fusion float64 分析估算合同而非供应商 decimal 结算合同。
- headline 与明细同时存在须一致；重复明细、多个缓存读取类别、非法或超范围数值不任选。每项接受 0 至 1,000,000；0 沿用现有未定价语义，未定价项不冒充免费。
- 有分时或长上下文阶梯规则时，不导入该模型的固定单价。缓存 TTL 价格不能折算为单一缓存写入价，该桶保持未知；其他明确普通单价可导入。按次、其他单位、非 APIGo 地址保持无价格发现。无可映射价格不影响目录 ID 和能力发现。
- 新候选自动携带价格；已有模型仅补齐空白且本次未编辑的项。已有价格（含显式 0）、本次手动输入及主动清空不被查询覆盖；独立模型端点不套用 Gateway 目录价格。移除再添加保留草稿，地址变化或取消后的过期响应仍被丢弃。查询不自动保存，也不创建后台定时同步。
- 保存继续使用现有 revision/CAS。运行时冻结价格用于 `catalog_inferred` 成本估算，后续发现或修改不重算历史快照。

证据：APIGo `enterprises/ai-gateway/src/gateway/models.rs` 的 ModelDetails 与透传测试，以及 `enterprises/maas-control-plane/internal/data/model_catalog.go` 的 upstreamPricing/mapPricing。Fusion 由 model_discovery_pricing.go 和目录/HTTP/Console 回归覆盖；包含发现价格持久化、成本估算及快照不变测试。公网匿名目录仍返回 401，未将本地源码与模拟目录证据表述为真实鉴权 APIGo E2E。
