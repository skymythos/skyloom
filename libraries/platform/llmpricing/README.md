# LLM Token 估算

`llmcost` 是纯 Go 的目录价估算工具包，不执行实际扣费。`Usage` 的历史默认语义是五个互斥桶：`Input`、`Output`、`Reasoning`、`CacheRead`、`CacheWrite`。当提供者的 `Input` 已包含缓存，调用方设置 `InputIncludesCache=true`；当 `Output` 已包含推理，设置 `ReasoningIncludedInOutput=true`。`Normalize` 校验负值、溢出和包含关系，返回含缓存的 `InputTotal`、含推理的 `OutputTotal`、两者之和 `Total`，以及五个互斥桶。非法数据返回 `ErrInvalidUsage`，估算结果为 `unknown` 并给出原因，不把超额子桶截成零。

`Estimate` 对每个正用量桶分别计算 `tokenCount × USDPerMillion / 1,000,000`，以十进制 `HALF_UP` 保留 12 位，再将各项相加。推理已包含在输出且没有独立推理价时，整个输出只按输出价计一次；有独立推理价时拆分。推理不包含在输出且缺独立价时，推理桶缺价。已有 `Prices` 的零值仍表示未配置，不表示免费。正用量缺价使结果为 `partial` 或 `unknown`，`MissingPrices` 指出桶名，`TotalUSD` 保留已知部分，`HasAmount()` 表示至少有正用量桶完成计价；只有 `complete` 的 `Available` 为 true。全零用量返回 `unknown`、`zero_usage`，不宣称零费用账单。

`PriceBuckets` 可对其他命名互斥桶计价，例如缓存创建 5m/1h 或音频模态。它接受字符串十进制单价，避免调用方先将精确目录价转为二进制浮点数。调用方必须先确定协议用量字段的包含关系，并提供彼此互斥的桶；该工具只检查单桶和总量的数值合法性，无法从任意名称推断重叠。对外 `float64` 金额字段为兼容已有合同，十进制计算及 12 位舍入在转换前完成。

`Prices.LongContext` 是可选的长上下文档：一次调用的总输入（`InputTotal`，含缓存读写）超过 `ThresholdTokens` 时，`Estimate` 对整次调用使用这一档，这一档中为零的单价沿用基础价，`Breakdown.LongContext` 为 true。地区、分时和多级阶梯规则不在本包内解析，调用方应在固化 `Snapshot` 前选出单价；不能用当前价格重算历史调用。包内没有 APIGO 的模型名前缀阈值、缓存写入缺价免费、缓存 TTL 默认倍率或租户折扣规则。

`Estimate` 仅接受美元、`USD/1M tokens` 的快照；币种或单位为空兼容旧快照，明确给出的其他币种或单位返回 `unknown` 和原因。
