# Go ACP 客户端实现对比

观测日期：2026-10-14。ACP 指 Agent Client Protocol。本笔记比较公开源码和本地可执行行为，不构成 Fusion 依赖选型决策，也不涉及依赖修改或迁移。

## 结论

- **功能广度：eino-contrib/acp 更完整。** 除 stdio 外，提供 HTTP POST/SSE、WebSocket、服务端适配和透明代理；实验性 `mcp/message` 也有实际发送及分派实现。
- **只做本地 stdio 客户端：倾向修补后的 coder/acp-go-sdk。** 它没有运行时第三方依赖，已处理响应与此前更新回调之间的顺序，并把 Prompt context 取消桥接到协议取消。这个判断来自具体语义，不来自 star 或版本号。
- **未经修补的稳定性没有全面赢家。** Coder 存在已复现的 logger race 和内容元数据丢失；Eino 的响应可先于此前更新回调返回，context 取消默认只取消本地等待。后两项不应直接等同违反 ACP 规范，但应用必须明确处理。
- **需要远程直连：Eino 更省接入工作。** 仍需验证目标 Agent 的远程传输约定；官方文档中的 Streamable HTTP 仍是草案，WebSocket 属于自定义传输，不能据此宣称通用互操作。

来源：[Coder README](https://github.com/coder/acp-go-sdk/blob/0845a3bb9eddda5bfc22a94dd3598c90cb842451/README.md)、[Eino 源码树](https://github.com/eino-contrib/acp/tree/eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f)、[ACP transports](https://agentclientprotocol.com/protocol/v1/transports)。

## 固定比较基线

| 项目 | 当前 main | 最新 tag | 维护观察 |
| --- | --- | --- | --- |
| coder/acp-go-sdk | `0845a3bb9eddda5bfc22a94dd3598c90cb842451`，2026-06-02 | `v0.13.5`，与 main 相同 | 此后有 PR/issue 活动，但不能视为已合入代码；修复 PR #55/#56/#59 仍 open |
| eino-contrib/acp | `eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f`，2026-08-20 | `v0.0.4`，`0735f2517ced1c8195f906bb70949ee6f65ceea5`，2026-06-29 | main 在最新 tag 之后有一笔较大变更，不能把 main 能力全算到已发布包 |

Eino 的 stdio、HTTP/SSE、WebSocket 和 proxy 在 v0.0.4 已存在；Gin/Hertz 分开的 adapter API 及一批关闭、连接管理和 HTTP 生命周期修复位于其后的 PR #23。`git diff v0.0.4 HEAD --stat` 显示 82 个文件、10891 行新增和 1503 行删除，包含文档与测试，不应将全部行数当作运行时代码。

来源：[Coder release](https://github.com/coder/acp-go-sdk/releases/tag/v0.13.5)、[Eino release](https://github.com/eino-contrib/acp/releases/tag/v0.0.4)、[Eino main 与 tag 对比](https://github.com/eino-contrib/acp/compare/v0.0.4...eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f)、[PR #23](https://github.com/eino-contrib/acp/pull/23)。GitHub API 查询范围为 repositories、commits、tags、releases、open issues/PRs 和 contributors；`pushed_at` 包含分支活动，不代替 main 提交日期。

## 实现能力

| 维度 | Coder | Eino | 判断 |
| --- | --- | --- | --- |
| 常用协议 | initialize/authenticate、new/load/list/resume/close、prompt/cancel、mode/config、文件、权限、terminal、流式更新 | 均有对应接口、wrapper 和 handler | 常用能力都比较齐全，仍须遵守对端 capability |
| 实验协议 | document、NES、providers、fork/delete、elicitation、MCP connect/disconnect 等 | 同类能力，并实现双向 `mcp/message` request/notification | Eino 在此有具体增量，不能把实验能力计作稳定协议保证 |
| 传输 | io.Reader/io.Writer 上的逐行 JSON-RPC，可接 stdio 或自行适配字节流 | stdio、HTTP POST/SSE、WebSocket | Eino 更广；Coder 没有现成 HTTP/WS 客户端 |
| 远程接入 | 应用自行构建 | HTTP/WS server、Gin/Hertz adapters、WS proxy | Eino 提供的接入组件更多，其中 server/proxy 超出了纯客户端范畴 |
| JSON 兼容 | 生成类型、校验、union、golden/parity tests | 生成类型、校验、union，并实现 schema 指定的 default-on-error / skip-invalid-items | Eino 在这些容错注解上有专门实现和测试，不能推广为任意坏数据都可接受 |
| 依赖 | go.mod 声明 Go 1.21，无第三方依赖 | Go 1.24；module 声明 Hertz、WebSocket、UUID，main 增加 Gin/Gorilla 等 | Coder 更轻；Eino 实际编译依赖随所用包而定 |
| API 组织 | 基础接口加可选能力接口 | 较大的生成接口，以 BaseClient/BaseAgent 提供明确失败的默认实现 | Coder 的最小实现更小；Eino 嵌入 Base 类型可降低接入负担 |
| CI | 格式检查、普通测试及 example build；默认未启用 race | vet、普通测试、race | Eino 的默认并发检查更强；不代表没有并发缺陷 |

实现来源：[Coder client wrappers](https://github.com/coder/acp-go-sdk/blob/0845a3bb9eddda5bfc22a94dd3598c90cb842451/client_gen.go)、[Coder agent handlers](https://github.com/coder/acp-go-sdk/blob/0845a3bb9eddda5bfc22a94dd3598c90cb842451/agent_gen.go)、[Eino client wrappers](https://github.com/eino-contrib/acp/blob/eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f/conn/client_outbound_gen.go)、[Eino handler 注册表](https://github.com/eino-contrib/acp/blob/eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f/conn/handlers_gen.go)、[Eino 容错测试](https://github.com/eino-contrib/acp/blob/eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f/deserialize_tolerance_test.go)、[Coder go.mod](https://github.com/coder/acp-go-sdk/blob/0845a3bb9eddda5bfc22a94dd3598c90cb842451/go.mod)、[Eino go.mod](https://github.com/eino-contrib/acp/blob/eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f/go.mod)、[Coder CI](https://github.com/coder/acp-go-sdk/blob/0845a3bb9eddda5bfc22a94dd3598c90cb842451/.github/workflows/ci.yaml)、[Eino CI](https://github.com/eino-contrib/acp/blob/eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f/.github/workflows/ci.yml)。

特别核查：两库生成文件中的 wire method 名称看起来相近；Coder 的 `mcp/message` 存在于 schema、类型与常量，但缺少生成的 sender/dispatcher。Eino 的实际 wrapper 和注册表包含此方法。因此不能以常量数量作为实现覆盖率。Eino 对部分实验来源方法的命名没有 Unstable 前缀，也不意味着已经稳定。

## 与稳定性直接相关的行为

### 响应、更新和权限请求的顺序

Coder 顺序处理 notification，并在收到 response 时记录此前通知的水位。`SendRequest` 在这些通知回调处理完之后返回；因此正常成功返回的 `Prompt` 或 `LoadSession` 具有实用的回调完成边界。队列容量为 1024，溢出关闭连接，慢回调会影响该连接的其他 session。

Eino 将 `session/update` 放入单独有序队列，保证这些更新彼此顺序；response 则直接唤醒 pending caller，不等待更新回调。默认 dispatch queue 上限为 4096，使用 8 个 request workers，关闭时有 30 秒 drain 上限。增加容量、worker pool 和 drain 并不等于具有响应顺序屏障。

两库都可能让入站 request 先于此前 update 的处理完成，例如权限回调可能先看到未更新的本地工具状态。Coder 的 PR #56 正在处理该问题，当前 main/tag 尚无此修复。不要在应用中假设所有消息回调都与 wire 全局顺序一致。

来源：[Coder receive/response](https://github.com/coder/acp-go-sdk/blob/0845a3bb9eddda5bfc22a94dd3598c90cb842451/connection.go#L366)、[Coder watermark](https://github.com/coder/acp-go-sdk/blob/0845a3bb9eddda5bfc22a94dd3598c90cb842451/connection.go#L493)、[Coder 屏障测试](https://github.com/coder/acp-go-sdk/blob/0845a3bb9eddda5bfc22a94dd3598c90cb842451/connection_notification_barrier_test.go)、[Eino 直接响应分派](https://github.com/eino-contrib/acp/blob/eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f/internal/jsonrpc/connection.go#L700)、[Eino 顺序更新处理](https://github.com/eino-contrib/acp/blob/eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f/internal/jsonrpc/connection.go#L939)、[PR #56](https://github.com/coder/acp-go-sdk/pull/56)。

### 取消和断开

Coder 将普通请求的 context 取消转换为异步 best-effort `$/cancel_request`；Prompt 还发送 `session/cancel`。但其底层 Writer 不带 context，Prompt 专用 Cancel 使用 Background context，故阻塞 Writer 仍可能妨碍及时返回。这是源码推断，未做阻塞 Writer 故障注入。

Eino 的 Prompt 直接调用通用 SendRequest；context 取消删除本地 pending 并返回，默认不发送 `session/cancel`。应用必须显式调用 `SessionCancel` 才能通知 Agent 停止。该行为不是“库没有 cancel API”，也不是已证明违反协议，而是接入时必须处理的语义差异。

Eino 的 HTTP GET SSE listener 有可选重连、退避和次数控制；WebSocket 有 heartbeat 和超时。重连一个 listener 不保证请求重放、事件补齐或 exactly-once；服务端业务状态恢复仍需应用负责。

来源：[Coder Prompt 取消](https://github.com/coder/acp-go-sdk/blob/0845a3bb9eddda5bfc22a94dd3598c90cb842451/client_gen.go#L291)、[Eino Prompt](https://github.com/eino-contrib/acp/blob/eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f/conn/client_outbound_gen.go#L142)、[Eino SendRequest](https://github.com/eino-contrib/acp/blob/eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f/internal/jsonrpc/connection.go#L539)、[Eino SSE 重连选项](https://github.com/eino-contrib/acp/blob/eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f/transport/http/client/client.go#L109)、[Eino WebSocket 生命周期](https://github.com/eino-contrib/acp/blob/eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f/transport/ws/client.go#L225)。

### Coder 的两个已复现问题

1. `SetLogger` 无同步写 logger 指针，而 receive 已在构造时启动，读取也无同步。并行设置 logger 和接收坏 JSON 能被 race detector 捕获。对应 issue #58 和未合并 PR #59。
2. `ContentBlock.MarshalJSON` 重新构造 wire map 时丢弃 `_meta` 和 `annotations`。有效 text block 反序列化后再序列化会只剩 type/text；相同测试 Eino 通过。对应未合并 PR #55。类型中存在 Meta 字段不能证明序列化保真。

来源：[SetLogger](https://github.com/coder/acp-go-sdk/blob/0845a3bb9eddda5bfc22a94dd3598c90cb842451/connection.go#L123)、[issue #58](https://github.com/coder/acp-go-sdk/issues/58)、[PR #59](https://github.com/coder/acp-go-sdk/pull/59)、[ContentBlock.MarshalJSON](https://github.com/coder/acp-go-sdk/blob/0845a3bb9eddda5bfc22a94dd3598c90cb842451/types_gen.go#L1473)、[PR #55](https://github.com/coder/acp-go-sdk/pull/55)、[Eino union marshal](https://github.com/eino-contrib/acp/blob/eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f/types_gen.go#L620)。

## 本地验证

工具链：临时 clone 下 Go 1.27.1，darwin/arm64。测试均在主项目以外的临时 clone 执行；未修改上游 tracked 实现。

| 对象 | 命令/断言 | 结果 |
| --- | --- | --- |
| Coder main / v0.13.5 原有根模块测试 | `go test -race ./...` | 退出 0，根包 ok；此命令不包含独立的 cmd/generate Go 模块 |
| Eino main 原有测试 | `go test -race ./...` | 所有测试包 ok，包括 generator、conn、HTTP/WS、server、proxy |
| Eino v0.0.4 原有测试 | `go test -race ./...` | 退出 0 |
| Coder 研究用补充测试 | `go test -race -run TestResearchSetLoggerRace -count=1 .` | 退出 1；DATA RACE，读 connection.go:128/384，写 connection.go:125 |
| Coder 内容保真 | `go test . -run '^TestResearchContentMetadataRoundTrip$' -count=1 -v` | 退出 1；输出只剩 `{"text":"hello","type":"text"}` |
| Eino 内容保真 | 相同 JSON round-trip 测试 | 退出 0；保留 _meta 和 annotations |
| Eino 响应屏障 | 先阻塞 SessionUpdate 回调，再送 Prompt response，断言调用不应提前返回 | 退出 1；Prompt 在回调未结束时成功返回 |
| Eino 自动协议取消 | 已写出 Prompt 后取消其 context，等待本地返回，再观察 outbound 100ms | 退出 1；未观察到 session/cancel；与源码默认行为一致 |

补充测试用于验证特定接入假设，失败不代表上游原有测试失败。Eino 两项接入假设测试使用 `go test -race ./conn -run '^TestResearch' -count=1 -v`，总退出 1；无需时间竞争即可复现提前返回，取消的 100ms 观察仅是源码分析的辅助证据。

原始日志与研究测试保留在 `/tmp/acp-sdk-compare.YcO0IR/`：`coder-test.log`、`coder-logger-race.log`、`coder-metadata.log`、`eino-race.log`、`eino-release-race.log`、`eino-research-tests.log`、`eino-metadata.log`；测试源码位于两个 clone 的 `research_metadata_test.go`、Coder 的 `research_logger_race_test.go` 和 Eino 的 `conn/research_comparison_test.go`。临时路径不承诺长期保留；关键断言、结果与固定源码链接已记录于本笔记。

## 维护和接入条件

Coder 已明确 Apache-2.0；Eino 当前 main 文件树中未发现 LICENSE/COPYING，GitHub repository API 的 license 为 null。这只说明尚未确认其授权声明；企业接入前应向维护者确认，不根据组织名称推定许可证。来源：[Coder LICENSE](https://github.com/coder/acp-go-sdk/blob/0845a3bb9eddda5bfc22a94dd3598c90cb842451/LICENSE)、[Eino 文件树](https://github.com/eino-contrib/acp/tree/eba57736f6cf237ed0fe2d1afb1b1bddfa106f4f)、[Eino repository API](https://api.github.com/repos/eino-contrib/acp)。

GitHub contributors API 当前列出 Coder 五位人类贡献者和一个 bot，Eino 一位贡献者。它们只是协作分布信号，不是长期支持承诺；未统计外部生产使用规模。来源：[Coder contributors API](https://api.github.com/repos/coder/acp-go-sdk/contributors)、[Eino contributors API](https://api.github.com/repos/eino-contrib/acp/contributors)。

建议本地 stdio 接入选择固定版本的 Coder，并在正式使用前处理内容保真与 logger race，按应用需求处理权限请求和更新的顺序。远程接入选择 Eino 时，明确使用 release 还是 main 的固定提交，补足取消桥接与完成边界，并验证目标 Agent 的 HTTP/WS 协议约定。

## 导航与证据边界

两库均先使用 codegraph-navigator：Coder init complete，42 files、1321 nodes；Eino init complete，153 files、4272 nodes。入口分别为 `NewClientSideConnection -> Connection`、`NewClientConnection -> jsonrpc.NewConnection -> Transport`。随后读取生成 wrapper、handler 注册表和已定位实现核实，未以文档声明代替代码。

本次包含源码审查、原有竞态测试和受控内存 transport 测试；没有真实 Gemini/Claude/其他 ACP Agent E2E、跨库 HTTP/WS 互操作、持续压测、断网事件补偿、泄漏审计或最低 Go 版本验证，也未执行安全审计。没有证据可宣称任一库在所有生产场景下更稳定。
