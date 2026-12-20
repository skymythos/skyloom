---
type: Test Case
title: 原生 Harness 统一纳管回归
description: 验证集中厂商规则后四种 runtime 的会话、协作、场景执行和同锁安装保持兼容。
tags: [runtime, harness, regression, replay, integration]
status: stable
updated: 2026-11-01
sources:
  - resource: ../../../components/agent-runner/internal/agentsession/runtime_replay_test.go
    title: 固定交互回放
  - resource: ../../../components/agent-runner/internal/execution/managed/member_execution_test.go
    title: 真实成员执行与原生会话
  - resource: ../../../libraries/agentruntime/npm/install.test.cjs
    title: 实际安装锁与兼容路径
  - resource: ../../../components/control-plane/internal/bootstrap/application/cowork_protocol_test.go
    title: 非默认协议准入与冻结恢复回归
---

# 原生 Harness 统一纳管回归

需求：[原生 Harness 纳管](../../technical/native-harness-unification.md)。仅改变规则归属与安装布局，保留外部合同及业务状态所有权。

## 前置条件与执行

Go 1.27.2、Node 24、同锁 `npm ci` 和已构建 Pi workspace；真实 CLI 用例需要 Docker 镜像及 `FUSION_TEST_NATIVE_ACP_IMAGE`，DSH 指向同安装根的已打补丁 `FUSION_TEST_DSH_COMMAND`。数据库回归使用隔离 Postgres；旧记忆迁移另需 pgvector，设置 `FUSION_TEST_DATABASE_URL`；本机 SoL-Pi 条件用例显式设置 `SOL_PI_TEST_EXTENSION`。缺失这些条件的 skip 不算已验证。

| Case | 输入与步骤 | 预期及边界 | 自动化映射 |
| --- | --- | --- | --- |
| HR-01 | 四种 ID 新建、连续两轮、重发已完成 turn、关闭 Manager 后恢复第三轮 | 请求/策略/配置逐帧一致，重发不产生新副作用，原生 session 不被新建替代；仅临时根目录与请求关联 ID 可变化 | `TestRuntimeTransportReplayPreservesLifecycle`；`testdata/runtime-replay` |
| HR-02 | Codex 成员续跑，Claude/Pi/DSH 独立成员并行 | 原生会话独立、角色指令冻结、父执行收到对应交付 | `TestMemberEngineUsesPersistentNativeSessionsAndRoleInstructions`；同包已有协调、问题、交付、取消、重启和 writer 测试 |
| HR-03 | Bot/Task/Automation 走真实 CLI，外部模型换本地模拟网关 | 三协议、权限拒绝阻止实际写入、取消中止请求、失败不报成功、恢复与 usage 保留；Claude 启动允许模型探测但禁止派发用户 Prompt | Runner `agentsession/*integration_test.go`、`driver/acp/*integration_test.go`；Pi workspace 完整 Node 测试 |
| HR-04 | 依赖锁安装、重复安装、非链接目标已存在、实际安装版本错误 | 原命令及绝对路径可用；重复安装幂等，拒绝覆盖他人文件，错误版本不能报告成功 | `npm/install.test.cjs`、两项补丁测试文件、`test:runtime`、`smoke-runtime-image.sh` |
| HR-05 | 所有 workspace 消费者及独立模块运行，业务新增厂商分支、SDK/具体驱动 import、核心依赖业务模型或传输 DTO、业务解析原生 metadata 作为负例 | 完整 race/build 通过；GOWORK=off 闭包成立；架构负例被拒绝；改动行覆盖率至少 80% | 全模块 `go test -race -p 2` / `go build` / `go mod tidy -diff`；组件边界夹具及质量门禁 |
| HR-06 | 同一 Bot DSH 会话切换模型、分别更新输出/上下文容量；旧补丁安装升级及重复执行；恢复校验失败或取消 | 新请求采用本次模型与容量，原生 ID/历史不变，同模型思考选择不丢失；模型选择在 compose/发布前完成；无标记恢复不变，源码变化失败且不写文件 | `TestNativeDeepSeekFrozenModelChanges`；`patch-dsh-acp.test.cjs`；固定 HR-01 回放及最终镜像 |
| HR-07 | Automation 中 Codex、DSH、Pi 绑定同一多协议模型，再与 Claude Code 分支汇合 | Codex 冻结 Responses、DSH/Pi 冻结 Messages；旧共享绑定兼容，精确绑定不串用，协议撤回拒绝；四原生会话的上下文与产物内容、SHA256 一致 | `TestCoworkHubAcceptsCodexNonDefaultProtocol`、`TestCoworkModelsFreezeAndRestoreProtocolPerRuntime`、`TestRuntimeModelBindingsStaySeparateAndAcceptLegacy`、`TestAutomationCredentialUsesExactRuntimeProtocol`；真实供应商验证 |

## 覆盖状态与证据

第一版纳管的 HR-01～HR-05 本地回归为 verified（2026-11-01）；13 模块竞态/构建、跨模块差分覆盖率 82.60%、完整 Node 及最终 amd64 镜像 smoke 已通过。逐项命令、退出码与边界以[当轮任务 Review](../../tasks/todo.md)为准，不把测试文件存在等同执行成功。旧实现源码快照及固定轨迹来源保存在本轮本地验收目录；轨迹录制使用受控 peer，真实 CLI 检查另行运行。不能由这些回归推导真实供应商质量、跨版本会话数据降级或云端升级已验证。

依赖方向整改：Bot 生产协议代码及相应原测试迁入具体驱动，业务策略和持久化测试继续调用真实驱动；固定回放 expected 未修改。本轮 HR-01～HR-05 已重新 verified：13 模块竞态/构建、独立依赖、83.02% 差分覆盖率、架构负例及最终 amd64 镜像 smoke 通过。权限空 ID 回归亦确认能识别迁移中出现的信息损失。详细命令、条件及边界见任务 Review，不能用第一版的覆盖率或镜像代替本轮证据。

DSH 修复的 HR-06 已 verified：三组真实官方 CLI 连续 turn 用例保留原生 ID/历史，并实际检查模型、输出上限、上下文容量及同模型思考选择；本地模拟网关代替外部模型。补丁 12 项检查、Pi 全部 50 项测试、旧补丁升级、固定回放以及本轮新构建的 amd64 镜像 smoke 通过。全量 Go、覆盖率及环境限制见当轮任务 Review，证据保存在 `/tmp/fusion-dsh-fixes-verification/`。

HR-07 已 verified（2026-11-01）：原快照的发布回归失败，修复后 Contracts、Control Plane、Agent Runner 完整竞态回归、OpenAPI 同步和官方 arm64 镜像 smoke 通过，改动行覆盖率 96%。本地真实 ApiGo 流程 DSH → Codex/Pi 并行 → Claude Code 四节点均成功；前三者实际使用同一 DeepSeek 模型，四份文件经正式下载 API 逐字段与逐层哈希核验，严格最终收据匹配完整产物。证据见本地 `.fusion/local-dsh-20261101/protocol-verification.json`。ApiGo 的长 Claude 流式 JSON 截断未修复，完整汇总以文件交付；未由本用例推导 Bot 原生委派、Task 多 Agent、云端或故障恢复已验证。
