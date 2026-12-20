---
type: Technical Design
title: 原生 Harness 纳管与升级验证
description: 记录四种原生 CLI 共用接入的实现边界、单一安装输入和可重复的升级验证流程。
tags: [runtime, harness, codex, claude, pi, deepseek, automation, collaboration]
status: stable
updated: 2026-11-01
sources:
  - resource: ../../libraries/agentruntime/catalog.go
    title: 共用定义与默认选择
  - resource: ../../libraries/agentruntime/npm/package-lock.json
    title: 实际安装锁
  - resource: ../../components/agent-runner/internal/driver/acp/native_owner.go
    title: Task 具体驱动的原生 owner 接线
  - resource: ../../components/agent-runner/internal/agentsession/runtime_replay_test.go
    title: 固定交互的生命周期回放
  - resource: ../../components/control-plane/internal/bootstrap/application/cowork_models.go
    title: Automation 按 runtime 冻结与恢复模型协议
---

# 原生 Harness 纳管与升级验证

架构依据：[核心与消费方端口](adr/native-harness-dependency-direction.md)。实现不改前端和既有外部请求形状。runtime ID 继续为 `codex`、`claude`、`pi`、`deepseek`。

## 唯一归属

| 内容 | 实现入口 | 调用者 |
| --- | --- | --- |
| 定义、协议/容量约束、默认选择、命令、原生目录与模型值 | `libraries/agentruntime` | 控制面、Runner、开发终端与技能物化 |
| CLI 配置生成 | 同包；复用 `piconfig`、`dshconfig` | `agentcli` 保留 generation 与安全物化 |
| 与业务模型无关的原生输入、安装检查 | Runner `internal/harness` | 各具体驱动与组合根 |
| ACP 握手、认证、恢复、模式/思考、MCP、模型目录、失败解码 | Runner `internal/harness/acp` | 具体 ACP 驱动；业务层不直接调用 |
| Bot 执行端口、问答/权限回调 | `agentsession/port` | Manager 消费、`agentsession/acp` 实现、组合根注入 |
| Task / Automation 原生接线 | `driver/acp` | 现有 Task 与 Automation 消费方接口 |
| 进程、会话、队列、业务事件、审批与取消 | 原 Manager、Driver、执行服务 | 成员执行复用真实会话链路 |
| CLI、adapter 与 SDK 版本 | `libraries/agentruntime/npm/package-lock.json` | npm ci、Go embed、补丁与安装校验 |

依赖方向由组件门禁约束：消费方不导入具体驱动或 ACP SDK，核心不导入传输 DTO、业务模型及 owner；具体驱动实现消费方端口，允许处理厂商和协议差异。组合根保留旧参数入口，转成命令映射后注入。Bot 不再编码 ACP 问答回包或解析原生失败 metadata。会话进程仍由原 owner 创建、等待和回收；工作区写入使用各原生 CLI 的权限策略，不再注入 writer 隔离。

下图箭头表示源码依赖，运行时由组合根将具体驱动注入业务：

```mermaid
flowchart TD
  App[组合根] --> Business[Bot / Task / Automation 业务 owner]
  App --> Driver[各具体驱动]
  Business --> Port[各消费方自己的执行端口]
  Driver --> Port
  Driver --> ACP[共享 ACP 工具]
  Driver --> Core[Harness 核心输入与定义]
  ACP --> Core
```

共享定义直接拥有描述类型，不再嵌入 Runner DTO。对字符串协议类型使用 Go 类型约束兼容既有调用；边界处只转换真实不同的数据，不为复用增加整套映射模型。

成员继续拥有独立执行身份、HOME、原生 session 与冻结角色指令。跨 runtime 传授权输入及产物，不复制凭据、审批状态或声称历史上下文等价。并行、问题回复、交付幂等、迟到取消及重启仍由已有编排负责，不能因为原生 turn 完成就提前宣称协作完成。

Automation 的协议属于执行绑定，不是模型的全局默认值。发布校验使用模型能力与 runtime 协议的交集，Run 准入按模型引用与 runtime 冻结协议、凭据版本和价格；同一 DeepSeek 模型可同时供 Codex 使用 Responses、供 DSH/Pi 使用 Anthropic Messages。派发与恢复保持冻结协议并据此生成地址，协议已撤回时拒绝执行。历史未限定 runtime 的共享绑定保持原协议，精确 runtime 绑定优先于历史回退；不新增模型别名或复制模型配置。实现见 [Automation 模型绑定](../../components/control-plane/internal/bootstrap/application/cowork_models.go)与[绑定合同](../../contracts/automation/v1/model_credential.go)。

## 安装与升级

实际 npm 根中的 Pi workspace 取代原 Runner adapter 目录与独立锁；镜像保留 `/opt/fusion/pi-acp`、原命令和旧包路径的兼容链接。语言工具链与 Harness 安装分层，CLI 更新不改变工具链摘要规则。

升级步骤：修改实际依赖声明/锁 → 审查上游及补丁指纹 → 完整回归与固定交互回放 → 同锁构建最终镜像 → 实际二进制版本检查与开发机 smoke → 按已有发布流程发布 digest → 按授权升级选定环境。任一步失败均不得报告已兼容。

目录版本只是构建目标。Task 保留 manifest 的原生版本，未知旧值不伪造；Bot 尚无完整会话版本绑定。没有加入新的全局版本不匹配拒绝或降级数据迁移。现有环境升级仍为“停止 → 确认目标 → 升级 → 保持停止”；自动等待任务、停机后自动重启及任意新增原生能力的前端编辑不在此次去重范围。

Bot 的 DSH 模型、上下文容量或输出上限变化会重建进程并恢复同一个原生会话。具体 ACP 驱动仅在 DSH 声明 Resume 能力时附加 `fusion.io/model-on-resume: true`；固定版本补丁在未发布的恢复 setup 中采用当前冻结配置的模型，不扩充历史模型目录。不同模型先校验再写入原生模型选择事件；同模型保留原思考选择，容量从新进程配置读取。失败或取消时沿用原恢复错误，不新建替代会话；其他 runtime、仅支持 Load 的连接及未带标记的 DSH 恢复保持原行为。补丁逐段校验原始或已修改源码，兼容旧用量/工具补丁，任何指纹不符都阻断写入及镜像构建。

## 验证边界

验收用例及执行状态见[原生 Harness 回归](../quality/test-cases/native-harness-unification.md)。四种固定轨迹来自重构前 Manager 与受控 ACP peer，不冒充官方 CLI 原始录制；只允许临时根目录和请求关联 ID 变化。真实 CLI 另接本地模拟网关验证。

借鉴的 T3 固定提交为 `5732bbee397f0a2b0e61d0c2e432f01dca6df3dc`，采用[测试策略](https://github.com/pingdotgg/t3code/blob/5732bbee397f0a2b0e61d0c2e432f01dca6df3dc/docs/orchestration-v2/testing-strategy.md)的外部边界替身和真实编排原则；没有引入其 Effect、投影或大型 ProviderAdapter，也未运行 T3 本身。

## 同版本迁移

Pi 版本从唯一 npm 锁文件安装为 1.4.0，移除 SoL-Pi 下载、配置及运行路径。工具集合在 Pi `session_start` 事件内按当前角色设置；从持久会话恢复时同时支持协调者收紧和普通角色恢复执行工具。

项目主会话角色由权威项目绑定计算，Bot 与 Task/Automation 继续使用既有消费方端口；厂商配置、MCP 环境和 ACP metadata 收敛在具体驱动。协调者拒绝本机执行与写入，保留冻结 MCP 派发；讨论与执行子会话沿用既有权限。工作召回直接读取 Thread 与权威会话数据，不增加讨论投影表。

回归包括四类原生 CLI 与本地模拟模型服务、持久恢复及双向角色切换、跨项目召回边界、派发和监督。Pi 历史 SoL-Pi 会话跨版本兼容未作保证；升级应先验证目标环境的存量会话并保留回滚镜像与会话目录。
