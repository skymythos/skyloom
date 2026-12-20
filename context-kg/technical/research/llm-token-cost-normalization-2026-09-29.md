---
type: Research
status: draft
title: Token 用量归一化与费用公式对照
description: 参考本地 APIGO Java 公式，实现独立 Token 归一化与十进制费用工具包，记录调用入口、缺价状态和历史兼容边界。
tags: [llm, token, pricing, observability]
updated: 2026-09-29
sources:
  - id: java-reference
    resource: external://c-platform-billing-java@79ff4b3d16d0049a6c61884506202ba9bcab4440/README.md
    title: 用户指定的 Java 源码快照，标记提交 79ff4b3d16d0049a6c61884506202ba9bcab4440
  - id: fusion-pricing
    resource: libraries/llm-pricing/cost.go
    title: Fusion 当前估算器
---

# Token 用量归一化与费用公式对照

## 范围

用户先要求参考本地 `c-platform-billing-java` 源码快照中 Token 公式，随后确认统一公式并封装独立工具包。本次已实现 `libraries/llm-pricing` 及现有调用入口的接入，不迁移账户结算、不回写历史费用、不部署。参考目录是源码交接快照，不是可直接运行的完整 Java 服务。

## 已实现的统一入口（2026-09-29）

- [工具包](../../../libraries/llm-pricing/README.md) 提供 `Normalize`、`Estimate`、`PriceBuckets`。归一化负责包含关系与数值校验；计价按互斥桶执行十进制 HALF_UP 12 位舍入，再对分项求和。对外保留既有浮点 JSON 金额字段，内部计算使用有理数和定点整数。
- Eino Chat/Responses/Claude 的 `Input` 包含缓存，设置 `InputIncludesCache=true`；Pi ACP 输入排除缓存，使用默认 false。输出包含关系由各入口的 `ReasoningIncludedInOutput` 明确传入，不再在调用端直接清零 reasoning。
- Claude cache creation 从 adapter extra 透传至逐调用观察和运行汇总。Control Plane Chat、Planning 与 Runner ACP 使用同一估算器；provider 报告的本次调用 USD 总额继续优先，不能再加上目录估算。
- 内部可观测 `TokenUsage.Input` 延续既有“未缓存输入”合同；`Output` 为包含推理的输出总量。Eino 在观测边界使用 `Normalize.Input` 和 `Normalize.OutputTotal` 转换，原始 Runtime usage 不变。前端与后端总量统一为 `Input + CacheRead + CacheWrite + Output + Unclassified`，构成图各项守恒。
- `Breakdown` 增加 `Status=complete|partial|unknown`、`Reason`、`MissingPrices`。`Available` 仅表示完整计价，`HasAmount` 允许汇总已知部分。OTel 导出、存储读取、WorkNode/Task 汇总保留部分费用与未完整计价调用数；Run 汇总保留已知金额和未知费用覆盖数。
- `Snapshot` 固定调用时目录价，只接受 USD / USD/1M tokens（空字段兼容旧快照）；明确的其他币种/单位拒绝计算。旧 float 价格 0 仍代表未配置，不视为免费。

验证包括工具包公式、HALF_UP 边界、JSON 往返、非法包含关系、缺价、Eino/Native 等价用量、Claude cache creation、OTel 状态往返和前端构成守恒。没有调用真实付费模型，没有证明供应商账单与估算完全一致。

### 兼容与剩余范围

历史观测曾混用包含式与排他式输入。本次只修复新事件生产者，不从旧模型名称猜测历史字段含义、不回填历史价。旧 Trace 没有费用状态字段时，继续按其明确的费用来源兼容读取，因此旧数据中既有误算不会自动消失。

`PriceBuckets` 可以接收显式拆开的 TTL/音频等桶；当前五类价格快照和采集入口尚未新增对应的模型规则、免费价标识或多模态采集合同。分时/阶梯选择仍在调用方，不移植 APIGO 专属默认倍率。现有 Console 费用 UI 仍以 `available` 控制展示，完整的部分费用明细交互需后续接入新增字段；此轮前端只对齐 Token 合计与说明。旧运行汇总仍按冻结价对汇总用量估算，逐调用舍入与汇总后舍入可能存在 12 位小数级差异，不将其当结算账本。

## 应借鉴的规则

1. **先识别字段语义，再形成互斥计费桶。** Java `TokenSettlementTask.java:1553–1567` 明确 Responses 的 `inputTokens` 在写入侧已经扣除缓存和缓存写入；`1736` 对 Chat 还提到扣除音频。不能把这些已经处理过的字段直接等同于 Fusion 当前的输入总量。
2. **每个桶单独算，再汇总。** `TokenSettlementTask.java:2104–2123` 的基础公式为 `amount = tokens × unitPrice / 1,000,000`，使用 BigDecimal、12 位小数、HALF_UP。值得借鉴确定性的十进制计算；Fusion 可使用 Go 十进制或定点表示，不需要引入 Java 结算服务。
3. **按调用发生时的规则确定价格。** 长上下文判档与分时定价属于价格规则的一部分，应保留选中的价格快照；不能用今天的价格无标记地重算历史记录。
4. **区分没有用量与缺少价格。** Java 的 `tokenAmount` 对正用量但无有效单价返回 null，不把缺价直接算零。但 Chat / Responses 调用方对独立 cacheWrite 缺价有特例：告警后将金额设为零并继续（`TokenSettlementTask.java:1601–1618,1808–1814`）。可观测场景应保留已知部分并说明覆盖范围，不照搬跳过核销或缺价算零流程。
5. **计费明细保存用量、单价、金额与来源。** `BillingNormalizationService.java:423–459` 读取已经持久化的分项金额，检查单价和金额；它不是从原始 provider usage 直接算账的入口。

## 不照搬的部分

- 独立 cacheWrite 缺价继续按零结算，以及缓存 TTL 的固定默认倍率；Fusion 不应将它们当作所有模型的通用计价合同。
- APIGO 的租户折扣、供应商成本折扣、账户扣款、配额、批处理与重试核销；Fusion 此处解决可观测费用估算，不把目录价当实际账单。
- 基于模型名前缀的默认阈值（例如 200K）、未匹配价格时回退低档：改由显式模型价格规则驱动。完整 prompt 用来选价格档，不代表超过阈值的部分才使用新价格；是否整包切价取决于实际规则。
- Gemini 在缓存价缺失时将缓存并回普通文本全价的特定策略（`TokenSettlementTask.java:1977–1993`）：不能静默应用于所有模型。若未来提供此估算回退，需要单独标注假设及费用来源。
- 用 null/0 表示未使用或未定价的局部约定：Fusion 应区分缺失、确认零用量、明确免费价。现有历史价格零值仍代表未配置，不能直接改成免费，需要合同版本或显式状态。
- 多模态、缓存写入 5m/1h、阶梯与分时维度：只在采集到用量、价格规则受支持时计价。支持范围外显示未支持/部分费用，不能用统一文本价格冒充精确费用。

## 修复前的源码差异（研究基线）

| 当前实现 | 证据 | 影响 |
| --- | --- | --- |
| 成本引擎直接相加输入、输出、推理、缓存读写各桶；只要任一单价大于零就 Available | `libraries/llm-pricing/cost.go:14–25,65–87` | 输入必须已经是互斥桶；正用量的缺价桶会被算成零，同时仍标记可用 |
| Chat 适配器同时传 PromptTokens 和 CachedTokens；调用处直接交给 Estimate | `components/control-plane/internal/agentruntime/eino/chat_models.go:188–192`；`components/control-plane/internal/bot/chat/runtime_observability.go:33–39` | 对缓存包含在 PromptTokens 中的路径，重复计价 |
| 仓库内 Claude 适配器先将 Input、CacheRead、CacheCreation 相加成为 PromptTokens | `components/control-plane/third_party/eino-claude/claude.go:1389–1404` | 已存在明确的包含式输入来源；缓存写入明细还需确认是否完整透传，不能再以原始 Claude 输入语义推断 |
| 后端总 Token 把缓存读写再加到 Input 上；前端总量只加 Input、Output、Unclassified | `libraries/telemetry/model.go:80–85`；`components/console/web/src/lib/observability-tokens.ts:19–32` | 同一数据可能出现前后端总量不同；前端构成图又使用全量 Input 和 Cache 两部分，合计可能超过总量 |
| 缺费页面通常只提示价格目录未配置 | `components/console/web/src/pages/task-observability-page.tsx:181–185` | 无法说明用量、快照、计价规则和费用属性的不同缺口 |

“价格→快照→费用→Trace”的代码存在，不代表所有 provider 用量口径已一致，也不代表现有费用精度已验证。上一轮价格链路测试验证的是互斥输入下的计算和冻结行为，未覆盖包含式输入到互斥计费桶的适配。

## 公式合同与后续扩展

保留原始 provider usage 和协议来源，统一输出展示用量，再生成计费桶；不要直接改既有 `Input` 的含义而忽略已有存储与消费者。

对仅含文本、推理和缓存的请求，定义：

- `I`：包含缓存读写的输入总量；`O`：包含推理的输出总量。
- `Cr`：缓存读取；`Cw`：缓存写入；`R`：推理输出；`U`：来源明确的未分类 Token。
- 若原始协议输入不含缓存，则先做 `I = rawInput + Cr + Cw`；若已经包含，就保留原始总量，不再加。
- 若原始输出不含 reasoning，则先做 `O = rawOutput + R`；若已经包含，则保留。语义未知时记录未确定，不猜测。

```text
展示总 Token = I + O + U
普通输入计费桶 = I - Cr - Cw

推理与普通输出同价且包含在 O 中：
  输出费用 = O × Pout / 1M
  R 仅作为输出子集展示，不额外计费

推理独立单价，且 R 已确定：
  普通输出桶 = O - R
  输出费用 = ((O - R) × Pout + R × Preasoning) / 1M

已知费用 = 普通输入桶 × Pin / 1M
         + Cr × PcacheRead / 1M
         + Cw × PcacheWrite / 1M
         + 输出费用
```

上述公式只适用于对应协议已归一化、桶之间互斥、用量与价格齐全的情况；多模态或多种 TTL 须继续拆桶。不要用 `max(0, ...)` 掩盖缓存超过输入等不一致数据，应保留原始记录并给出异常原因。

费用结果至少区分 complete、partial、unknown，来源区分 provider_reported 与 catalog_estimated；提供缺失桶/原因、币种、价格版本和已知金额。只对发生正用量的桶要求有效价格；明确的零用量不需要价格。确认免费价应有独立状态。上游金额与估算不能相加；上游金额只有确认属于同一次调用或经过累计差分后才能采用。

按模型调用唯一身份去重后，聚合为 Agent → WorkNode → Task；父级汇总不要再次计入。上下文占用率单独计算为单次请求上下文 / 有效容量，Task/Agent 累计 Token 不能作为占用率分子。价格覆盖率应明确是调用覆盖或 Token 覆盖，不用前者暗示已覆盖同比例金额。

## 修复前复现与回归算例

修复前的探针结果保留在 `output/observability-cost-research/probe-result.json`。探针现已改为校验修复后的行为，新输出另存 `probe-fixed-result.json`。以下基线合成数据不是实际模型报价或实际账单：

- 输入总量 1,000，其中缓存 800；普通输入 $10/1M、缓存 $1/1M。
- 当前直接传包含式输入给估算器得到 `$0.0108`。
- 归一化后的普通输入 200、缓存 800，结果为 `$0.0028`。
- 相差 `$0.008`，正好是缓存部分被额外按普通输入价格计算的金额。
- 另用输入 1,000、输出 500、只配置输入价格，当前返回 `$0.01` 且 Available=true；建议状态应为 partial，说明输出价缺失。

另一个公式校验例：`I=1000, O=500, Cr=800, R=100`。总量应是 1,500，不是 2,400。若输出/推理同价 $20/1M、输入与缓存仍为上例单价，费用为 `$0.0028 + $0.01 = $0.0128`。Reasoning 不再多计一次。若显式推理价 $30/1M，则输出费用为 `400×20/1M + 100×30/1M = $0.011`，总费用 `$0.0138`。

后续实现验收应覆盖：各协议包含/排除语义、缓存与推理守恒、缺价与免费、分时边界/长上下文边界、缓存 TTL、重复/累计 usage 事件、父子汇总去重、分项与总价一致、历史快照不漂移以及前后端同值。本轮已修复上述新调用路径，但不证明线上历史账单存在同样误差；Java 快照未作为完整服务执行。详细参考提取见工作区 `output/observability-v2-demo/token-formula-reference.md`；该辅助文件为本地研究产物。
