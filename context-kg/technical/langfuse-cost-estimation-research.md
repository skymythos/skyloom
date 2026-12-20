---
type: Technical Research
title: Langfuse 成本估算实现研究
description: 研究 Langfuse OSS 成本内核及 Fusion 最小复刻边界。
tags:
- technical
- observability
- cost
- pricing
- langfuse
status: stable
links:
- task-agent-observability
updated: 2026-08-13
evidence_count: 11
---

# Langfuse 成本估算实现研究

## 结论

**可以复刻 Langfuse 的成本估算内核，且不需要接入 Langfuse 或复制其整套产品。** 推荐复刻的是“受治理价格目录 + 模型解析 + 互斥 Usage 归一 + 写入时成本快照”这四件事；不要照搬其数据库、UI、Redis 缓存或 Langfuse 的默认价格 JSON 作为 Fusion 的运行时权威。

本页的源码证据固定在 Langfuse OSS [`v4.10.0` / `ddc198b`](https://github.com/langfuse/langfuse/tree/ddc198b49f1439f95ecf674c68863bfb0c2bd07f)。这是可复核的实现快照；模型价格本身会随供应商调价而失效，不能当作 Fusion 的持续正确价格来源。

## Langfuse OSS 内核

### 1. 价格目录与匹配

- 默认目录是 [`worker/src/constants/default-model-prices.json`](https://github.com/langfuse/langfuse/blob/ddc198b49f1439f95ecf674c68863bfb0c2bd07f/worker/src/constants/default-model-prices.json)：每个模型有 `modelName`、PostgreSQL 正则 `matchPattern`、可选 tokenizer 和 `pricingTiers[]`；每层有优先级、条件及 `prices: {usageType: USD-per-unit}`。目录由 [`upsertDefaultModelPrices`](https://github.com/langfuse/langfuse/blob/ddc198b49f1439f95ecf674c68863bfb0c2bd07f/worker/src/scripts/upsertDefaultModelPrices.ts#L10-L46) 校验“恰有一个 default tier”，再以事务同步默认模型、tiers 和 prices。[实现](https://github.com/langfuse/langfuse/blob/ddc198b49f1439f95ecf674c68863bfb0c2bd07f/worker/src/scripts/upsertDefaultModelPrices.ts#L235-L355)
- [`Model` / `PricingTier` / `Price`](https://github.com/langfuse/langfuse/blob/ddc198b49f1439f95ecf674c68863bfb0c2bd07f/packages/shared/prisma/schema.prisma#L777-L838) 把模型定义、条件价格层与按 `usageType` 单价分开；`Model.projectId = NULL` 是全局默认，非空则是项目自定义定义。
- [`findModel`](https://github.com/langfuse/langfuse/blob/ddc198b49f1439f95ecf674c68863bfb0c2bd07f/packages/shared/src/server/ingestion/modelMatch.ts#L44-L305) 以记录的 `model` 和 `match_pattern` 正则匹配；项目自定义优先于全局定义，同级选择最新 `start_date`。它可使用本地/Redis 缓存，但缓存只是性能层。随后 [`matchPricingTier`](https://github.com/langfuse/langfuse/blob/ddc198b49f1439f95ecf674c68863bfb0c2bd07f/packages/shared/src/server/pricing-tiers/matcher.ts#L13-L124) 按优先级逐层匹配 Usage-key 正则和 `gt/gte/lt/lte/eq/neq` 条件，未命中时回退 default tier。

### 2. Usage 归一与成本公式

Langfuse 的当前官方契约要求 Usage bucket 互斥：`input` 要扣掉 `input_cached_tokens` 等已单列 bucket，`output` 要扣掉 reasoning 等已单列 bucket；`total` 不是 bucket，而是所有 bucket 的和。[官方文档](https://langfuse.com/docs/observability/features/token-and-cost-tracking)

- [`getUsageUnits`](https://github.com/langfuse/langfuse/blob/ddc198b49f1439f95ecf674c68863bfb0c2bd07f/worker/src/services/IngestionService/index.ts#L1310-L1522) 优先用上游提供的 usage/cost；只在二者皆未提供、模型有支持的 tokenizer 且不是错误 Observation 时，对 input/output 手工计数。没有 `total` 时以所有已提供 bucket 求和。对于非互斥 bucket，当前实现只告警而不自动修正。
- [`calculateUsageCosts`](https://github.com/langfuse/langfuse/blob/ddc198b49f1439f95ecf674c68863bfb0c2bd07f/worker/src/services/IngestionService/index.ts#L1524-L1596) 的推断公式是 `cost[usageType] = usage[usageType] × price[usageType]`。存在同名 `total` price 时它优先作为 `total_cost`；否则将已计算的每个 bucket 成本求和。
- 只要上游传入任意 `costDetails`，该函数便不再混合推断其它 bucket：保留上游成本；仅当提供的键完全是 `input` / `output` 时补出二者和的 `total`。这体现了“Provider 已计费结果优先于估算”的取舍，但也意味着部分上游成本不会自动用目录补齐。

### 3. 写入时快照，而非回溯重算

[`IngestionService`](https://github.com/langfuse/langfuse/blob/ddc198b49f1439f95ecf674c68863bfb0c2bd07f/worker/src/services/IngestionService/index.ts#L1223-L1289) 在摄取时依次解析模型、归一 usage、匹配价格层、计算 `cost_details` / `total_cost`，并写入 `internal_model_id` 和 tier。ClickHouse Observation 表保存 `provided_*`、最终 `usage_details`、最终 `cost_details` 与 `total_cost`，见[迁移](https://github.com/langfuse/langfuse/blob/ddc198b49f1439f95ecf674c68863bfb0c2bd07f/packages/shared/clickhouse/migrations/unclustered/0002_observations.up.sql#L16-L24)。

因此更新模型价只影响新摄取的 Generation；历史记录保留已经算出的金额。官方文档也明确说明推断成本按摄取时可用价格计算，后续改价不会回写旧 Generation。[官方说明](https://langfuse.com/docs/observability/features/token-and-cost-tracking)

## Fusion 应复刻的最小合同

在既有 [Task 与 Agent 执行可观测性](/technical/adr/task-agent-observability.md) 的 `llm.call` 上增加独立的 `CostResolver`，而不是把 Langfuse schema 或 API 暴露到 Runner / RPC / Console：

```text
LLM 调用结果（provider/model/usage/可选账单成本）
  → UsageNormalizer（互斥 bucket）
  → ModelResolver（Workspace override > 平台发布价）
  → CostResolver（provider cost 优先，否则逐 bucket × 单价）
  → 不可变 LlmCallCostSnapshot + Task/Stage/Model 聚合
```

建议的数据合同：

- `ModelPriceRelease`：`id`、scope、provider、model matcher、`effective_from`、货币、`price_per_unit`、来源与审核信息；**发布后不可修改**，新价格新建 Release。
- `LlmCallCostSnapshot`：原始 provider/model、命中的 release ID、每个互斥 usage bucket、每个 bucket 成本、`estimated_total`、`cost_source = provider_reported | catalog_inferred | unknown` 与计算时间。
- Fusion 当前已有 `input/output/reasoning/cacheRead/cacheWrite` Token 字段，但在实现前必须确认各上游字段是否互斥；若 `input` 含 cache read 或 `output` 含 reasoning，必须先扣减，否则会与 Langfuse 文档指出的情形一样双计费。
- 无模型命中、无价格、缺少 usage 或 bucket 不完整时返回 `unknown/partial`，不能记为零美元；产品文案应为“估算成本”，不等同供应商账单。

刻意不复刻：默认模型价格同步脚本、Redis match cache、Langfuse `models/prices` 表、`total` 作为可定价 Usage bucket、Langfuse UI/API。Fusion 若没有性能证据，`ModelResolver` 先直接查询已发布的价格快照即可；若日后加缓存，必须使 Release 发布原子失效缓存。

## 验证样例与许可证边界

Langfuse 的 [`calculateTokenCost.unit.test.ts`](https://github.com/langfuse/langfuse/blob/ddc198b49f1439f95ecf674c68863bfb0c2bd07f/worker/src/services/IngestionService/tests/calculateTokenCost.unit.test.ts) 覆盖目录计算、上游成本覆盖、部分成本、无模型、零/缺失/小数/大数 token、模型匹配、重复 Generation 更新与 error/tokenisation 边界。Fusion 需要以这些行为类别重写自己的 Go 测试，另加 Release 不可变、override 优先、过期价格、缓存/推理 token 不双计、Provider 报价与目录价差异、Task/Stage 聚合守恒测试。

上述实现文件均位于 Langfuse 仓库的 OSS 区域；根 [`LICENSE`](https://github.com/langfuse/langfuse/blob/ddc198b49f1439f95ecf674c68863bfb0c2bd07f/LICENSE#L3-L17) 对 `ee/`、`web/src/ee/`、`worker/src/ee/` 以外内容采用 MIT。不得复制或依赖 [`ee/LICENSE`](https://github.com/langfuse/langfuse/blob/ddc198b49f1439f95ecf674c68863bfb0c2bd07f/ee/LICENSE#L14-L37) 覆盖的代码；即使只借鉴 OSS 代码，Fusion 更适合以本领域模型重写算法，并在需要直接复制时保留 MIT 许可与版权声明。

## 证据

- Langfuse OSS `v4.10.0`，固定提交 `ddc198b49f1439f95ecf674c68863bfb0c2bd07f`：价格目录、摄取服务、匹配器、schema、测试及许可证。
- Langfuse 官方 Token & Cost Tracking：互斥 Usage bucket、优先级与摄取时成本快照语义。
- Fusion `internal/observability/{model,projector,otel}.go` 与 [Task 与 Agent 执行可观测性](/technical/adr/task-agent-observability.md)：现有 Token 字段、`llm.call` 投影和“价格未配置”边界。

## 相关页面

- [Task 与 Agent 执行可观测性](/technical/adr/task-agent-observability.md)
