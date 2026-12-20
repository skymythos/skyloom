---
type: Test Case
title: Git 克隆时间预算与取消清理
description: 验证 Project、Chat、Task sandbox 与 Flow 仓库准备只使用总时限，覆盖静默等待、外层等待、取消和资源回收。
tags: [git, clone, sandbox, timeout, cancellation]
status: stable
updated: 2026-11-05
sources:
  - resource: ../../../contracts/repositoryclone/v1/budget.go
    title: 跨组件克隆预算合同
  - resource: ../../../components/agent-runner/docs/cli.md
    title: 受管仓库准备命令与配置
---

# Git 克隆时间预算与取消清理

需求：所有克隆入口只保留总预算，持续传输不能被较短外层固定期限截断；无输出不能判定 Git 失活，不保留输出静默超时及其配置。总预算与父取消保持有效。适用 Project/Chat、Kubernetes Agent Sandbox 初始化以及 Flow 节点仓库准备。

前置：本机 Git、Go 工具链可用；使用临时仓库及 loopback HTTP，不读取生产凭据。

| Case | 输入和步骤 | 预期结果 | 自动化映射 |
| --- | --- | --- | --- |
| CLONE-01 | 执行静默及持续输出的真实命令，延迟真实 Git HTTP 响应；变体残留极短或非法的旧静默环境变量/请求头，或持续输出直到总截止 | 静默与活动输出均可正常成功；旧静默配置不再生效；输出不能重置总预算；静默或活动命令到总截止均终止 | `internal/gitclone/command_test.go`、`workdir/project/session_workspace_clone_budget_test.go` |
| CLONE-02 | 在真实 Git HTTP 等待期间取消父 context 或向 CLI 发送 SIGTERM | Git 及其同组后代结束；本次不完整目录和进度消失；已有非空目录保留 | `internal/gitclone/prepare_test.go`、`command/repository/command_test.go`、`workdir/project/session_workspace_clone_budget_test.go` |
| CLONE-03 | 配置总预算 45m，提交带 cloneId 的内部请求及持久回执 | HTTP、Job、租约覆盖同一总预算；Runner 不再接收静默预算；普通读取仍保持短期限 | `contracts/repositoryclone/v1/budget_test.go`、`bot/workspace/clone_budget_test.go`、`agentconversation/clone_budget_test.go` |
| CLONE-04 | Task 等待 Runner；Git 总预算大于原 90 秒，另给较短父 deadline | 外层覆盖 Git、能力物化、Runner 探测；父 deadline 仍优先；终态立即失败 | `bot/task/orchestration/repository_clone_budget_test.go` |
| CLONE-05 | 内置 Provider 准备分支及冻结 SHA，传入自定义预算 | 同一 CLI 和预算生效；分支缺失、tag 替代、SHA 漂移被拒绝；同步 HTTP 不先于远端命令截止 | `kubeworkload/repository_clone_test.go` |
| CLONE-06 | Flow 仓库准备耗时超过 node.Timeout，之后开始执行；变体为 Run 截止或准备后撤权 | 执行仍有完整节点预算，服从 Run 剩余总期限；撤权不启动执行；每次 Attempt 独立目录并清理 | `execution/automation/attempt_preparation_test.go`、`driver/acp/automation_attempt_preparation_test.go` |
| CLONE-07 | 传入非法 URL、嵌入凭据、无效目录/分支/SHA/预算，或请求在开始前已取消；另将目标设为已有文件或符号链接 | 无效请求不创建 checkout，不暴露输入凭据；已有文件和链接目标保持完整 | `internal/gitclone/prepare_validation_test.go` |
| CLONE-08 | 真实 loopback Git HTTP 返回 503，在两次 fetch 间的退避期间触发总截止 | 退避不重置总预算；返回总期限原因并删除本次目录；阶段输出没有远端地址或原始响应正文 | `internal/gitclone/prepare_validation_test.go` |

映射路径分别位于 `components/agent-runner`、`components/control-plane/internal` 与 `components/sandbox` 下。当前覆盖为本地自动化，执行结果与日志随本次交付说明提供。没有执行真实云端慢网络、SDK 断连后的远端即时回收或现有集群升级，不能由本地通过推断这些环境已修复。
