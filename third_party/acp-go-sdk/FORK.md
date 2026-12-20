# Fusion 本地 ACP SDK

本模块从 [coder/acp-go-sdk v0.13.5](https://github.com/coder/acp-go-sdk/tree/0845a3bb9eddda5bfc22a94dd3598c90cb842451) 导入，上游提交为 `0845a3bb9eddda5bfc22a94dd3598c90cb842451`，保留 Apache-2.0 LICENSE、源码、测试和示例。没有嵌套 Git 仓库。原 module path 保持 `github.com/coder/acp-go-sdk`，便于核对上游差异；Agent Runner 的 go.mod 使用本地 replace，go.work 同时包含 SDK 和独立生成器模块。

本地修订：Fusion 1，2026-10-14。运行时库没有新增第三方依赖；Cobra 仅属于生成器模块。原 README 与 RELEASING 描述上游发布方式，本地维护遵循本文。

## 已维护的补丁

- 内容块 JSON 编码保留 `_meta` 与 `annotations`，同时修复生成器。移植并验证上游 [PR #55](https://github.com/coder/acp-go-sdk/pull/55)，补丁提交 `eed94cf5df2fb2c182a92fec7be384a78d89e143`。
- 入站请求等待其到达之前已接收的通知处理完成。后续通知不延迟该请求；取消等待和断开连接都有回归测试。移植并验证 [PR #56](https://github.com/coder/acp-go-sdk/pull/56)，补丁提交 `ebac5287d3f8433f18f5bdd2a5f8b57db8d41d16`。
- logger 指针改用 atomic，允许构造后并发 SetLogger。移植并验证 [PR #59](https://github.com/coder/acp-go-sdk/pull/59)，补丁提交 `82c17a891f1ea6f5a9f330bf7979554619b70624`。
- 已发出 Prompt 的 context 被取消时，通过连接拥有的有界队列发送 session/cancel，最多等待 500ms 本地写出。远端不再读取消通知时，调用不会无限等待。队满或预算到期会记录诊断；这仍是 best-effort，不代表 Agent 已确认停止。
- 通知队列改为内存加磁盘两级有界 FIFO：内存层默认 1024 条、8 MiB，溢出写入默认 64 MiB 的临时 spool 文件并保持全局序号与处理顺序。spool 消费后按需原地压缩回收已读空间，容量耗尽或磁盘创建/读写失败时连接以明确错误关闭，不静默丢通知、不无限增长；正常排空、断线 drain 和错误路径都会关闭并删除 spool 文件。接收循环不等待通知消费者，响应与 `$/cancel_request` 仍直接处理，不会被慢消费者阻塞。对应 burst、慢消费者、response/cancel 穿过 backlog、断线 drain、spool 限额与故障回归在 `connection_notification_backpressure_test.go` 和 `connection_notification_spool_test.go`。
- context 在请求开始前已经取消时，不发送请求或 session/cancel，避免误取消同一 session 的其他工作。
- 修复 union 生成器为原始类型生成重复 return 后不可达代码的问题；生成器使用 Cobra 并返回错误。

补丁作者及上游来源保留于以上链接；导入没有包含 Eino 实现。

## 协议快照与实验范围

稳定 API 保持上游 v0.13.5 的官方快照，wire protocolVersion 仍为 1。本模块不宣称完整实现当前最新的所有 ACP v1/v2 能力。

新增 MCP-over-ACP 使用固定官方 [schema-v1.25.0](https://github.com/agentclientprotocol/agent-client-protocol/tree/schema-v1.25.0/schema/v1) 快照。`schema/experimental/` 保存原始文件；`schema/sources.json` 记录来源与 SHA-256，检查过程不下载 schema。

生成器的 `ApplyMCPOverlay` 只提取 MCP 方法、McpServer/McpCapabilities 和其引用闭包；其余协议保持原快照。该实验版本使用声明式 MCP server：

- Client 在 session 的 mcpServers 中声明 `type: acp`、name 和 serverId；Agent 必须先声明 `mcpCapabilities.acp`。
- Agent 向提供 server 的 Client 发送 `mcp/message` 请求，包含 serverId、requestId、method 和可选 params。
- Client 向消费方 Agent 发送关联的 `mcp/message` 通知，使用相同 serverId/requestId。
- 外层成功响应携带一个 MCP result 或 error；JSON null 是合法 result。SDK 使用独立 codec 保留内层原始 JSON、大整数和错误扩展字段，接收双方都有时优先 result，发送双方都有或没有结果时拒绝。

旧的 `mcp/connect`、`mcp/disconnect` 和 connectionId 请求不再生成公开方法。实验方法通过可选 handler 接口接入；未实现时返回 method not found。Runner 本次只切换 SDK 来源，没有自动开启或广告 MCP-over-ACP，也没有把 MCP 服务的执行、授权或恢复移入 SDK。

MCP 载体自定义 codec 位于 mcp_response.go/mcp_decode.go。通用生成器不足以表达“缺少 result”和“显式 JSON null result”的区别，因此只跳过该 response 的通用生成；schema 驱动的请求、通知、能力和方法仍由生成器生成。更新 MCP 快照时必须同时复核 codec 合同测试。

## 验证和升级

```sh
make -C third_party/acp-go-sdk check
GOWORK=off go -C components/agent-runner list -m github.com/coder/acp-go-sdk
go -C components/agent-runner test -race ./...
```

check 会校验快照 SHA-256、在临时目录重新生成并逐字节比较、执行两个模块的 go vet/竞态测试，并编译保留的上游示例。生成器输出使用 `make -C third_party/acp-go-sdk generate` 更新。修改快照时审查其来源、变更范围和校验和，禁止用最新网络版本隐式替换固定输入。

CI 的 acp-sdk workflow 执行完整 check；Go 模块选择脚本将 fork/生成器变更同时映射到 Agent Runner。Docker 构建在依赖下载前复制本地 SDK，因此 GOWORK=off 也使用相同 fork。

升级时先比较官方 schema 和上游补丁，再选择性合入。完成元数据往返、request/update/response 顺序、取消、断线、队列溢出、MCP 声明与载体的合同测试后，再验证实际 Agent。协议定义、SDK 测试和真实 Agent 业务验收是不同证据。

## 生命周期边界

SDK 不拥有传入的 Reader/Writer，也不会隐式关闭共享流。任意 io.Writer 的初次 Write 无法由 context 强制中断；宿主必须在超时、断开和进程退出时关闭其拥有的管道或连接。发送取消使用的固定连接 worker 也依赖宿主关闭阻塞的 Writer 才能最终退出。

有序通知回调应快速记录状态并返回。需要等待同一连接后续消息的工作交给宿主任务；在回调中同步等待依赖后续通知的结果仍可能形成等待环。取消不等于回滚远端副作用，断线不等于已确认执行失败。
