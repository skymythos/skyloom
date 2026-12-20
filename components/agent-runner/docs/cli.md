# Agent Runner 命令结构

目标：统一 Cobra，移除 Agent Runner 自有代码对标准库 flag 的依赖，分离命令解析、业务执行和进程退出。保持工作流、开发环境和渲染的业务合同。记忆统一由控制面 Mem0 管理，已移除 agent-learning 和项目记忆迁移命令；下述旧验证记录仅说明当时状态。

## 计划与验收

- [x] 构建 fusion-harness 根命令和 sandbox/workflow/render 子命令。
- [x] 迁移 IDE host 和 Agent stdio bridge；main 仅保留进程入口。
- [x] 同步长参数调用方，验证旧二进制与子命令别名。
- [x] 补充帮助、错误参数、透传边界和无副作用测试。
- [x] 接入标准库 flag 回归门禁，运行 Agent Runner 测试、vet、构建及相关边界检查。

## 边界

CLI 构造器位于 `internal/command`；每次构造创建独立选项。领域包接收类型化参数，不承担 argv 解析。内部错误逐层返回，进程退出由 `cmd` 完成。Agent bridge 是上游 CLI 协议适配器，通过 Cobra 显式关闭参数解析，保留上游 argv。

长参数统一使用 `--name`；单横线仅供明确定义的短参数。历史二进制名称 `fusion-development-environment`、`fusion-runner-controller` 分别映射至 sandbox、workflow；子命令别名 development-environment、runner-controller 保留。隐藏的 git-proxy-connect 仍支持根入口自调用。

全局约束适用于所有项目；本次代码迁移范围是 Agent Runner。仓库其他组件、providers 和部署辅助工具的存量 flag 命令尚未迁移，不把它们计入本次完成范围。

## CLI 迁移验证（2026-09-28）

命令结构：`cmd` 中四个二进制仅保留进程入口；`internal/command/harness` 组装命令树，machine、idehost、bridge、sandbox、workflow、render、learning 分别持有命令适配。`artifactgenerate.GenerateEncoded` 与 `agentlearning.Manage` 接受类型化输入，不再解析 argv。保留旧二进制/子命令别名和 git-proxy-connect 自调用；单横线长参数不再支持。IDE 启动器、IDE 镜像参数和两个外部 Provider 的启动参数已同步更新。

全局规则写入当前 Codex 配置与默认配置的 AGENTS.md，详细合同归 personal-coding-style 的 Go 附录。后续新增或修改 Go CLI 时按该规则执行，不能只替换库名而保留全局 argv 或内部退出。

已通过：Agent Runner 全模块 `go test ./...`、`go vet ./...`、`go build ./...`；命令适配层、developer、webaccess 的 race 测试；两个外部 Provider 的测试、vet 和构建；`make check-boundaries`、格式及 diff 检查。新增门禁的违规 fixture 已证明会非零退出，覆盖 rg 和 grep 回退；门禁通过 `make check-boundaries` / `make verify` 接入本地检查，未验证远端 CI 合并阻断。

行为覆盖：帮助和错误参数不初始化存储/运行目录，不改写全局 argv；HOME 缺失时 Machine 帮助/版本仍可用；Agent bridge 通过本地 Unix socket 验证上游参数透传与退出码保留；既有学习管理和项目记忆迁移测试保持通过。CodeGraph 索引 sync 后状态为 complete，命令链结合当前源码核对。

未提交、推送或部署；上述证据不代表真实 Sandbox/IDE 部署验收。其他组件的存量 CLI 未迁移；后续能力重构已将 sandbox/workflow 装配迁入 bootstrap，见下节。已有任务目录处于暂存删除状态，本次计划和 Review 留在本文，不恢复被删除文件。

## 能力分层（2026-09-29，已退役沙箱内 Workflow/Automation 旧栈）

`command/sandbox` 只保留命令，开发环境组装归 `bootstrap/development`。项目/Git/IDE/托管执行/记忆各归对应能力包。原生会话及记忆的进程内调用使用 typed 接口。已退役的 `command/workflow`、`bootstrap/workflow`、`execution/automation`、`execution/supervisor`、`transport/grpc`、`transport/automation`、`transport/automationauth`、`webaccess`、`contract` 与 `developer` 已从代码树移除，`fusion-harness` 不再提供 `workflow` 子命令或 `fusion-runner-controller` 别名。领域不得导入 command/bootstrap/transport，完整规则见 [Runner 能力 ADR](../../../context-kg/technical/adr/agent-runner-module-boundaries.md) 和 [验证记录](../../../context-kg/quality/agent-runner-refactor.md)。

## 仓库准备命令与预算（2026-11-04）

Kubernetes Agent Sandbox 与受管任务环境初始化统一调用 `fusion-harness repository-prepare`。它在空目录中拉取指定分支、检出并核验可选冻结 SHA；失败或取消时终止 Git 进程组并清理本次目录，已有非空目录保持不变。凭据沿用各后端的受控环境，不写入命令参数。

```bash
fusion-harness repository-prepare \
  --directory=/workspace/repository \
  --url=https://github.com/example/repository.git \
  --branch=main --revision=<full-commit-sha> \
  --timeout=15m
```

`FUSION_GIT_CLONE_TIMEOUT` 是唯一的克隆超时配置，支持 Go duration，默认 `15m`，须大于零且不超过 `24h`。CLI 的 `--timeout` 覆盖环境配置。总预算覆盖本次准备的所有 Git 命令及最多三次 fetch，不随进度输出或重试重置。

Git 的远端打包、协议协商或传输可能长时间没有 stdout/stderr 输出，`--progress` 也不保证固定频率的心跳。因此所有克隆入口仅使用总预算和父取消，不再检测输出静默，也不会仅凭没有日志提前终止 Git。失败或取消仍回收 Git 进程组和本次不完整目录。

控制面用相同预算派生 Project/Chat HTTP 等待（总预算加 30 秒）、后台任务（加 1 分钟）和持久租约；通过内部请求头向开发环境冻结预算。Task 把预算写入冻结的 Runtime Env，由 Provider 传入初始化命令；启动等待额外覆盖 Git、五分钟能力物化和 Runner 的独立 readiness，相关凭据及下载令牌覆盖该窗口。Flow 仓库准备在节点执行计时前进行，仍受 Run 总预算和取消约束。

更改总预算后应更新对应服务配置并重启；运行中的任务继续使用已冻结的总预算。旧 `FUSION_GIT_CLONE_IDLE_TIMEOUT` 和内部静默请求头不再读取，`--idle-timeout` 参数已移除，调用脚本需删除该参数。本次源码修复不代表已升级现有 Runtime 镜像或已部署。

## 桌面视图命令（2026-10-27）

`fusion-harness desktop serve` 为已运行的有头浏览器（`browser serve --headed` 或页面开启有头模式）按需启动 x11vnc 与 noVNC/websockify，默认 `--display :99 --port 6080 --vnc-port 5900`；VNC 只绑定 loopback，就绪时输出 `FUSION_DESKTOP_READY`，SIGINT/SIGTERM 回收整个视图进程组。X display 不存在时快速失败并提示先开启有头模式。它是体验验证用的前台命令，尚未接入 runtime feature 与控制面代理。
