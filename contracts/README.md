# Fusion Contracts

`contracts/proto` 是 Fusion 跨 Component 消息与 RPC 的唯一 IDL 权威。Provider 协议按当前正式设计统一实现，不保留旧 RPC、握手、Go 导入路径或未消费草案的兼容实现。

生成代码位于 `contracts/gen`，不得手工修改。Component 必须在自己的传输 Adapter 中完成 Proto DTO 与内部领域模型的转换，不能把生成类型直接作为数据库模型或组件内部权威。

```bash
make proto-check
make proto-generate
```

服务间使用原生 gRPC/HTTP/2。浏览器 HTTP/SSE 接口由 `api/openapi` 契约与 Control Plane `httpapi` 统一承载；code-server 与 Extension 的私有协议由 `sandbox-gateway` 透明代理。Terminal 使用平台原生 `fusion.terminal.v1` WebSocket 帧协议，由 Sandbox-local PTY Broker 承载；访问租约仍由 `sandboxaccess/v1` 精确绑定应用、Runtime generation 与 Attempt target。

Runner V1 只携带执行治理投影，不携带完整 Agent Session Chat 消息。`agent-runner` 的控制面只暴露原生 gRPC/HTTP/2；浏览器通过 `sandboxaccess/v1` grant 和 Sandbox Gateway 访问独立 Web 监听面。Control Plane 旧 JSON-RPC 兼容层已移除，浏览器治理与事件流统一通过 OpenAPI HTTP/SSE 接口提供，仓库不维护 OpenRPC 镜像契约。

## Provider V1 的唯一权威

- 进程外 `SandboxProviderService` / `SecretLeaseExchangeService` Proto、生成桩及 `provider/v1/conformance` 已随外部 Task Sandbox Provider 退役删除（外部云沙箱统一由标准 E2B 协议接入）。
- `contracts/provider/v1/protocol.go` 继续作为唯一协议版本常量 `ProtocolVersion = "fusion.provider/v1"` 的权威保留。
- 旧 `components/sandbox/legacy/providerapi/v1`、未消费的 `proto/fusion/sandbox/v1` 草案及其生成代码也已删除，不保留 alias、版本降级或旧描述符冻结基线。
- `make proto-generate` 与 `make proto-check` 继续覆盖现行有效 Proto（`runner/v1`、`sandboxaccess/v1`、`agentbot/v1`、`imtransport/v1`）的标准 lint、格式、只读生成漂移与合同测试。

协议修改与消费方 Component 同批交付并验证，历史设计通过 Git 查阅，不在当前源码中维护第二套协议。
