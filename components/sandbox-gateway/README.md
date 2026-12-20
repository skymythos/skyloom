# Fusion Sandbox Gateway

Sandbox Gateway 承载 Sandbox 的受控协议接入。Control Plane 决定身份、资源权限与运行时路由；Gateway 负责连接、代理和凭据隔离，Runner 负责实际执行与终端进程。

当前支持：

| 通道 | 默认监听 | 职责 |
| --- | --- | --- |
| HTTP / WebSocket | `8083` | 一次性 Grant 换取路径限定的浏览器会话，代理 IDE、页面 Terminal 和会话 Terminal；检查权限、有效期和 Runtime Generation。 |
| Runner gRPC Relay | `8084`，仅内部 | 通过 Control Plane 解析受控路由、校验凭据，转发 Runner 的执行、事件流、文件和归档等 API。 |

当前不支持原生 SSH、SFTP 或 VS Code Remote-SSH 到 Sandbox。页面 Terminal 使用 WebSocket / PTY Broker，不依赖 sshd。未来协议扩展归属此组件，但当前不包含 SSH 实现或 Warpgate 部署。

启动需要 `FUSION_SANDBOX_ACCESS_KEY`（base64url 编码的 32 字节密钥）与 `FUSION_SANDBOX_GATEWAY_RESOLVER_TOKEN`。真实运行地址和内部凭据只在服务端解析，不接受客户端提供的任意 upstream。

验证命令（在本组件目录运行）：

```sh
GOWORK=off go test ./...
GOWORK=off go vet ./...
GOWORK=off go build ./...
```

详见 [接入边界与路由 ADR](../../context-kg/technical/adr/sandbox-gateway-task-routing.md)。测试通过不代表已部署或已完成认证浏览器验收。
