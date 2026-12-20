# Pi ACP 适配器

该进程将 stdio ACP 转为原生 `pi --mode rpc` 子进程协议。平台镜像固定 `@earendil-works/pi-coding-agent@1.6.1`；所有 Agent 执行均由原生 CLI 完成，桥内不创建 SDK Agent，也没有其他执行路径。

## 配置来源

`FUSION_PI_CONFIG_SOURCE` 缺省为 `platform`，仅接受 `platform` 和 `local_cli`。

- `platform` 使用平台生成的 `models.json`、`settings.json` 和受管 session 目录。模型必须显式提供正安全整数 `contextWindow` 与 `maxTokens`；缺失或不一致时拒绝创建会话。CLI 使用 `--no-extensions --no-approve --no-mcp`，仅显式加载 Fusion 桥扩展；MCP 由宿主接线。模型 ID 与 provider 必须与冻结配置精确匹配。
- `local_cli` 要求 `FUSION_PI_EXECUTABLE` 为已授权本机 CLI 的绝对路径，保留用户 HOME、Pi 配置、登录和扩展。`FUSION_PI_MODEL` 为空时继承 CLI 默认模型，非空时精确核对实际选择。子进程不继承平台 gateway key，桥不改写用户配置。

平台不再下载、打包或加载 SoL-Pi，也不生成 `sol-pi.json`。文件编辑与命令验证分别使用 Pi 原生 `edit`／`write` 和 `bash`，上下文压缩由 Pi 原生机制处理。

## ACP 与权限

支持 initialize/authenticate、session new/load/prompt/cancel、mode 与 model config。所有工具调用经过 ACP `session/request_permission`；拒绝与权限传输失败均阻止执行。`plan` 阻止文件变更、命令执行及未经明确授权的 MCP 查询。stdio、HTTP 和 SSE MCP 由宿主连接，凭据保留在宿主。

MCP 工具目录被缓存后，上游可能已撤销工具。`InvalidParams` 的 `unknown tool` 响应映射为固定错误码 `mcp_tool_unavailable`，经 loopback 桥传给 CLI；网络故障仍为 `mcp_transport_failed`。两者均不携带上游错误正文或凭据。

恢复按精确 session ID 查找文件，核对真实 cwd、当前 session 分支模型和 CLI 返回的 session 路径。支持本机 settings 中的 `sessionDir`、环境覆盖及 `~` 路径；拒绝跨工作目录恢复或模型静默回退。宿主正常退出/stdio EOF 会关闭所有 CLI；宿主被强杀时原生 CLI 的 stdin EOF 负责退出。

## 本地验证

```bash
npm ci --ignore-scripts
npm run typecheck
npm run build
npm test
npm run test:runtime
```

测试直接使用包内 Pi CLI，不再要求外部 SoL-Pi 源码。协议集成使用本地 stub provider，覆盖三种 API、MCP、权限拒绝、取消和会话恢复；生产产物 smoke 验证原生 CLI 启动、冻结模型选择和项目扩展／MCP 隔离。镜像中可通过 `FUSION_PI_EXECUTABLE` 指定入口。

这些检查不代表真实 provider、历史 SoL-Pi 会话跨版本恢复或部署业务端到端验收。
