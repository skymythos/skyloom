---
type: Test Case
title: 平台助手委托 Sandbox 原生诊断
description: 验证项目、会话、Task 与 Automation 的目标授权、内部 mTLS、独立原生会话、回执与历史降级。
tags: [assistant, sandbox, a2a, mtls, diagnostics, authorization]
status: stable
updated: 2026-11-04
sources:
  - resource: ../../../libraries/sandboxidentity/runtime_test.go
    title: 固定信任根与证书身份回归
  - resource: ../../../components/control-plane/internal/bootstrap/application/sandbox_diagnostics_flow_test.go
    title: 控制面诊断组合回归
---

# 平台助手委托 Sandbox 原生诊断

目标：落实[平台助手通过内部 A2A 委托 Sandbox 诊断](../../technical/adr/platform-sandbox-diagnostic-a2a.md)。用户询问资源现场问题时，平台助手能够向可信 Sandbox 发起一次只读诊断委托，保留证据、范围和未知项。真实模型、镜像与集群业务验收尚未执行，不能用协议 fixture 代替。

适用范围：云端个人开发机的项目及会话、Task 当前工作节点与 Attempt、Automation 当前节点与 Attempt；本地 Connector 和群共享 Sandbox 不在本次接线范围。

## 前置条件与步骤

准备当前用户可访问的 Workspace、资源权威状态和平台模型配置。控制面保留持久 CA；Sandbox 从 SecretLease 接收固定根和引导密钥，并先生成本地私钥与 CSR。向平台助手提交诊断问题，检查诊断工具的 running 回执先于执行保存，随后检查终态报告与原始目标。

旧 Sandbox 没有完整身份注入时不启用诊断 listener；升级镜像本身不能补齐已创建实例的启动材料。验收应使用按新流程启动的实例，不能自动删除或重建存量环境。原生执行器须支持冻结模型协议及可验证的只读模式。独立 home 与可信 cwd 只表达会话和取证目标，[Sandbox 仍是执行边界](../../technical/adr/sandbox-agent-execution-boundary.md)，不承诺同一 Sandbox 内会话间的文件、进程或凭据隔离。

| Case ID | 输入或边界变体 | 预期结果 | 自动化映射 |
| --- | --- | --- | --- |
| SD-01 | 正常开发机会话或尚无会话的项目 | 身份绑定本人环境及当前代次；冻结模型；现场报告带持久化回执 | `TestSandboxDiagnosticFlowFreezesModelAndBindsProjectOrConversation` |
| SD-02 | 其他用户、本地机器、跨 Workspace、未知资源 | 拒绝，诊断传输调用次数为零；离线目标仍先校验资源归属 | `TestSandboxDiagnosticFlowRejectsChangedEndpointAndUnauthorizedTargets` |
| SD-03 | 签发前 IP 变化 | 拒绝冲突；不把新 IP 当作旧现场 | 同 SD-02 |
| SD-04 | CA、IP SAN、身份或代次不符；明文请求 | TLS 或服务端授权拒绝；禁止跳过默认链/IP 校验 | `libraries/sandboxidentity/*_test.go`、`sandbox/diagnostics/*_test.go`、Runner `bootstrap/sandboxdiagnostic/server_test.go` |
| SD-05 | 从 HTTP 引导替换根、私钥不匹配、损坏或宽权限 CA 文件 | 固定根不变；拒绝无效安装；损坏文件不覆盖 | `libraries/sandboxidentity/*_test.go` |
| SD-06 | 开发机、Task、Automation 新建 | 公共 Runtime Env 不含根 PEM/引导密钥；材料经一次性 SecretLease；17690 只允许内部访问 | 三类 `diagnostic_identity_test.go`、`sandbox_diagnostics_identity_test.go` |
| SD-07 | Task 旧 runtime/execution 代次、旧 Attempt、多节点无指定 | 不自动扩大或替换现场；持久记录明确当前状态与请求范围 | Task `diagnostic_target_test.go`、Runner workflow `diagnostic_test.go` |
| SD-08 | Automation 旧代次、旧 Attempt、回收实例 | 读取匹配 journal/工具轨迹元数据，不创建或恢复 Sandbox | `TestAutomationDiagnosticAfterReclamationUsesJournalWithoutModelOrRestart`、Runner automation scope tests |
| SD-09 | 只有 Automation 元数据读取权的同 Workspace 成员 | 不允许原生诊断读取文件正文 | 同 SD-08 中内容权限负例 |
| SD-10 | 正常回执、追问、外会话 ID、Context Reset、未来 Turn | 先保存 running；追问只恢复已保存原始报告，遵守会话历史边界 | Chat `sandbox_diagnostic_tool_test.go`、`sandbox_diagnostic_history_test.go` |
| SD-11 | 连接失败、证书失败、父轮次取消 | 安全 failed 回执保留已存证据；不回退明文；取消传播并清理临时进程/home | `TestSandboxDiagnosticFlowPreservesEvidenceOnTLSFailureAndCancellation`、Runner `agentsession/diagnostic_test.go` |
| SD-12 | 超长中文证据与报告 | 有界 UTF-8 报告可持久化；明确标注截断，并将 JSON 转义计入限额 | `TestSandboxDiagnosticBoundsLargeEvidenceAndKeepsUTF8`、`TestSandboxDiagnosticReceiptBudgetIncludesJSONEscaping` |
| SD-13 | 冻结模型、confirm_each 或 plan 配置失败 | 不调用 Prompt；停止后续配置；真实 fixture 进程、临时 home 和容量全部回收 | Runner `agentsession/diagnostic_lifecycle_failures_test.go` |
| SD-14 | Start/Open 失败、启动中 Manager.Close、重复 RequestID | 失败无进程、目录或容量泄漏；碰撞请求不能删除仍活动的第一个会话 | 同 SD-13 |
| SD-15 | 控制面 Task 分派为 live/saved/forbidden/unconfigured | 透传可信身份与精确执行范围；签发前双解析；拒绝和历史路径不调用现场传输 | `TestSandboxDiagnosticTaskDispatchKeepsAuthoritativeScopeAndEvidence` |
| SD-16 | 请求预取消、保存 running 期间取消、执行中取消 | 前两者不委托；预取消不保存回执；执行中传播取消且不发布终态成功回执 | `TestSandboxDiagnosticRejectsInvalidScopeBeforeExecution`、`TestSandboxDiagnosticCancellationDuringPersistenceOrExecution` |

Task 的公开 `DiagnosticTarget` 入口另覆盖匿名、Workspace/kind 拒绝、Snapshot 失败、历史/回收降级与活动路由，见 `diagnostic_target_test.go`；拒绝路径必须在 Snapshot 或原生委托前结束，不能靠执行后回执校验抵消已发生的委托。

## 覆盖状态与证据

2026-11-04：上述自动化映射已随共享库与全部 Go 消费模块的完整竞态回归通过，`scripts/quality/go-check.sh test HEAD`、`build HEAD` 均退出 0；完整本地门禁中的 Go 增量 lint、race/build 通过。全改动包及跨包调用采集后，diff-cover 10.6.0 对包含未跟踪 Go 文件的最终任务补丁统计为 2369 行、2010 行覆盖（84%），包括执行前取消围栏及其回归。真实 mTLS → A2A → 独立 Manager → Python ACP fixture 已验证证据返回及临时 home 清理；这只证明接线、协议和生命周期，不证明真实原生 CLI 的全部只读行为。

独立安全审查按现有 Sandbox 执行边界完成，未发现已核实的新增阻断绕过。专项组件边界检查仍有任务基线中已存在的 `main_input_configuration.go:9` Pi 特判，未混入本次修复。

未验证：真实原生 CLI 与模型完成有效取证、OrbStack 镜像启动、内部 NetworkPolicy 的实际连通、三类业务现场问题与取消的认证 E2E。验收时需使用真实资源和新镜像，核对文件引用、权限与证书；不得为了验证而自动重试原业务或恢复已回收现场。
