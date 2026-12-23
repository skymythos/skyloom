# Eino Claude 流式并发修复

来源：`github.com/cloudwego/eino-ext/components/model/claude v0.1.25`，保留上游 LICENSE、说明、模块定义与全部四份生产 Go 源码。未引入上游示例与测试。

上游两份 README 仅清理行尾空白。

唯一源码差异：`ChatModel.Stream` 内部流协程拼接空消息时，使用局部 `concatErr`，不再写外层函数的命名返回变量 `err`。原写法与函数返回路径并发写入同一变量，`go test -race` 可复现。

Fusion 的零时间预算 Anthropic 请求必须使用流式传输，避免 SDK 非流式调用的默认超时和大输出额度预检。此修复不改变协议、参数、消息转换或回调合同。

回归入口（仓库根目录）：

```sh
go test -race ./components/control-plane/internal/workflow/planner ./components/control-plane/internal/workspaceagent/runtime/eino ./components/control-plane/internal/workspaceagent/runtime/remote
```

当上游正式版本包含相同修复且以上回归通过时，移除 Control Plane 的本地 replace、本目录及 Dockerfile 对本目录的提前复制，恢复固定版本依赖。不要修改宿主机 module cache。
