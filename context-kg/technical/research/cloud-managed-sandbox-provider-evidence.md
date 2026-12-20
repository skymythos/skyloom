---
type: Technical Research
title: 云托管 Sandbox Provider 能力证据
description: 云托管执行环境的资源、会话、存储和访问合同调研。
status: draft
tags: [sandbox, provider, cloud, aws, azure, alibaba, tencent, google]
updated: 2026-10-28
sources:
  - id: aws-runtime
    resource: https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/runtime-sessions.html
    title: AWS Runtime sessions
  - id: azure-sandboxes
    resource: https://learn.microsoft.com/en-us/azure/container-apps/sandboxes-overview
    title: Azure Sandboxes，区别于 Dynamic Sessions
  - id: alibaba-agent-sandbox
    resource: https://www.alibabacloud.com/help/en/agent-sandbox/product-overview/agent-sandbox-overview
    title: 阿里云 Agent Sandbox 产品与版本
  - id: tencent-sandbox
    resource: https://cloud.tencent.com/document/product/1814/123820
    title: 腾讯云沙箱工具与实例
  - id: google-ace
    resource: https://cloud.google.com/blog/topics/ai-infrastructure/agent-compute-engine-deep-dive/
    title: Google ACE 架构说明，非完整 API 合同
---

# 云托管 Sandbox Provider 能力证据

本文记录官方文档事实和对 Fusion 统一 Provider 的设计推断；尚未进行云端部署、真实运行或三场景验收。能力随产品版本、区域、配置和配额变化，准入须固定实际环境重新验证。

调研日期为 2026-10-28。覆盖产品是代表性样本，不是可采购清单；不根据“大厂产品”或官网存在就判断 GA/SLA/当前账号可用。特别标明白名单、预览、文档未核实的能力，不把产品宣传的毫秒启动与本地固定版本实测等同。现行外部云沙箱接入架构见 [Managed Agents 与标准 E2B 沙箱架构](/technical/adr/managed-agents-e2b-architecture.md)。

## AWS Bedrock AgentCore Runtime

Runtime 是部署级资源，会话使用独立执行环境；首次调用使用新 session ID 建立会话。空闲或达到计算最长生命周期时计算可终止，而会话可在后续调用时重新分配计算。因此会话身份、计算实例身份和各自生命周期不能合并。微型虚拟机和 Instances 的时间上限不同，具体范围见[生命周期配置](https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/runtime-lifecycle-settings.html)和[会话管理](https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/runtime-sessions.html)。

默认计算文件系统是临时的；配置 session storage 后指定目录可跨计算停止保留。Instances 文档说明删除 session 会同时删除其持久卷，故不能直接把这种卷视为独立于会话删除的个人数据资产。[会话管理](https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/runtime-sessions.html)、[Instances](https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/runtime-instances-how-it-works.html)

Runtime 提供特定 WebSocket 入口，消息活动会重置空闲计时；这不证明任意端口、通用 gRPC 或 Fusion 现有服务协议可直接透传。[WebSocket 文档](https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/runtime-get-started-websocket.html)

## AWS Bedrock AgentCore Code Interpreter

Code Interpreter 是独立工具资源，其 session 不是 Runtime session。`StartCodeInterpreterSession` 支持用于防止重复创建的 client token；会话硬时限默认 900 秒，最大 28800 秒，持续活动也不延长该时限。[StartCodeInterpreterSession API](https://docs.aws.amazon.com/bedrock-agentcore/latest/APIReference/API_StartCodeInterpreterSession.html)

默认会话文件随会话终止清理；可使用自有 EFS 或 S3 Files access point，需 VPC 和相应执行角色权限。挂载是共享存储，不能仅凭挂载推断用户隔离或独占写入。[会话管理](https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/code-interpreter-session-characteristics.html)、[文件系统配置](https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/code-interpreter-filesystem-configurations.html)

该工具用于代码与文件操作；本轮未证明它可部署 Fusion 自定义 Runner、Worker 或工作台，也未证明通用端口、gRPC 或 WebSocket 访问。不能把 Code Interpreter 的能力外推给 Runtime，或反向外推。

## Azure Container Apps Dynamic Sessions：自定义容器

Session pool 是部署级资源；按 session identifier 请求时从池分配短暂会话，空闲冷却期结束后销毁。自定义容器池使用指定镜像，并在隔离环境运行。[Dynamic Sessions](https://learn.microsoft.com/en-us/azure/container-apps/sessions)、[自定义容器](https://learn.microsoft.com/en-us/azure/container-apps/sessions-custom-container)

文档描述了自定义容器探针，并标明相应 API 版本要求；是否可用于选定环境应核对实际版本。[自定义容器](https://learn.microsoft.com/en-us/azure/container-apps/sessions-custom-container) 会话池可配置 managed identity，具体权限仍须按运行身份与目标资源配置。[使用 Dynamic Sessions](https://learn.microsoft.com/en-us/azure/container-apps/sessions-usage)

本轮未确认自定义容器的独立持久卷、创建请求原子幂等、任意端口与 gRPC/WebSocket 透传；不能以池复用或请求路由替代这些保证。

## Azure Container Apps Dynamic Sessions：Python 解释器

内置 Python 解释器与自定义容器是不同会话模式；前者提供受管代码执行，不应假定能部署任意 Fusion 服务。两者共享 session pool 与短暂会话的基本模型，但具体数据面及存储能力须分别验证。[Dynamic Sessions](https://learn.microsoft.com/en-us/azure/container-apps/sessions)、[自定义容器](https://learn.microsoft.com/en-us/azure/container-apps/sessions-custom-container)

## Azure Container Apps Sandboxes：不能遗漏的独立产品

官方将 Sandboxes 与 Dynamic Sessions 分开：SandboxGroup 是管理边界，单个 Sandbox 支持 OCI 转换的 disk image、端口、快照及卷；Dynamic Sessions 则是池路由的短暂会话。Blob 卷允许多实例挂载，Data Disk 只允许单实例挂载。不能用 Dynamic Sessions 的存储限制概括 Azure 所有沙箱。[产品模型与比较](https://learn.microsoft.com/en-us/azure/container-apps/sandboxes-overview)

更关键的是能力组合：生命周期文档明确 Data Disk 挂载时只支持 Disk suspend，不支持 Memory snapshot；“支持持久盘”与“支持内存暂停”不能仅以两个独立布尔值表示。[快照和生命周期](https://learn.microsoft.com/azure/container-apps/sandboxes-snapshots-state-management)

设计判断：这一产品比 Dynamic Sessions 更接近三个 Fusion case 的资源模型；但本轮没有核实创建原子幂等、所有网络协议透传、Region/账号准入与生产等级，仍不能标记可直接替换。Data Disk 单挂载也不自动证明故障分区下完整写 fencing。

## 阿里云 Agent Sandbox / Function Compute：版本与调用方式分别核对

Agent Sandbox 官方区分 Flash Edition 的 Developer/E2B API 和 Container Edition 的 Kubernetes API；支持范围随区域、接入方式和阶段变化。它与 AgentBay、AgentRun AIO 的名称和接口不能互换。[产品与版本边界](https://www.alibabacloud.com/help/en/agent-sandbox/product-overview/agent-sandbox-overview)

FC 文档明确 `timeout` 从创建或最近 set_timeout 连续倒计时，代码活动不自动延长；到期按 lifecycle 执行 pause/kill。pause/connect 的深休眠能力需要白名单，Pro 轻休眠由平台自动触发，不由 SDK pause 选择。文档还明确不支持 Kruise 的 `reserve-paused-sandbox-duration` 元数据，直接构成“E2B 兼容不等于扩展语义一致”的反例。[休眠与恢复](https://www.alibabacloud.com/help/en/functioncompute/hibernation-and-recovery)

设计判断：具备自定义环境和服务可达条件的版本可作为完整 Provider 候选；续租、到期动作、暂停保留期和版本/白名单必须协商。不能把保持连接当无限续租，也不能把 Container Edition 的存储能力外推 Flash Edition。

## 阿里云 AgentBay：Context 同步不等于挂载盘

AgentBay 以 session、image、ContextSync 为核心；默认会话数据随结束丢失，显式 Context 同步用于跨会话保留。该语义与始终挂载、具有独占写入和文件系统一致性的个人卷不同。[核心概念](https://www.alibabacloud.com/help/en/agentbay/developer-reference/core-concept)

官方 SDK 将 beta pause/resume 标为白名单能力。[官方 SDK 会话管理](https://github.com/agentbay-ai/wuying-agentbay-sdk/blob/main/docs/guides/common-features/basics/session-management.md)

设计判断：更适合先评估 code/browser/computer tool 的独立 backend；如要承载完整个人/Task/Automation，仍需证明自定义常驻服务、数据面、Context 同步完成屏障、排他写入与异常恢复。不能以 ContextSync 的“持久化”措辞承诺当前个人 profile 的全部语义。

## 阿里云 AgentRun AIO：Stop 不是可恢复暂停

官方描述模板控制面与实例数据面；AIO 实例最长 6 小时，idle timeout 可更早释放。创建的自定义 sandboxId 用于追踪，文档没有给出相同 ID 重试的原子幂等保证；Stop 会删除 FC session 并转 TERMINATED，不能直接降低为统一合同的 stopped 后原地 Start。[AIO API 与生命周期](https://www.alibabacloud.com/help/en/agentrun/aio-sandbox-1)

模板配置提供 image、资源、NAS/OSS 等结构，不能据此推断所有 AIO 模板都允许部署 Fusion Runner。[模板资源定义](https://www.alibabacloud.com/help/en/ros/developer-reference/aliyun-agentrun-template)

设计判断：AIO 的 code/browser/terminal API 可以先作为工具能力；完整 Provider 需另外验证自定义模板类型及应用服务通道。长任务必须在真实最长寿命内完成或有显式业务恢复，不能通过底座重建悄悄继续副作用。

## 腾讯云 Agent 沙箱：工具、实例与 Deployment 分层

官方工具配置规定实例最长生命周期默认 5 分钟、最长 24 小时，并提供公网/VPC、COS 挂载及路径隔离。该上限来自工具配置文档，不外推到所有产品版本和 Deployment。COS 路径隔离也不等于 POSIX 单写者盘。[沙箱工具配置](https://cloud.tencent.com/document/product/1814/123820)

有自定义镜像和 SDK/E2B 接入入口；API Key 只支持部分接口，与云账号签名凭据不能互换。Deployment 另提供稳定访问入口及动态实例策略，文档标为 beta，不能把稳定 URL 当固定计算身份。[自定义沙箱](https://cloud.tencent.com/document/product/1814/123819)、[API Key](https://cloud.tencent.com/document/api/1814/124822)、[Deployment](https://cloud.tencent.com/document/product/1814/137850)

Deployment 官方还区分默认不启用、优先复用、严格复用和独占会话亲和；只有配置可证明隔离的实例绑定，并在应用握手确认代次后，才能用于需要独占工作现场的 Fusion profile。共享入口的 best-effort affinity 不能作为用户/Task/Run 隔离保证。[会话亲和与动态实例](https://cloud.tencent.com/document/product/1814/137850)

设计判断：自定义镜像路径是完整 Provider 候选；工具型预置环境是工具 backend 候选。需验证具体镜像能启动 Fusion 服务、私网可达、续租/硬上限、凭据轮换、实例重分配检测和幂等。托管腾讯产品不自动继承开源 CubeSandbox 的 SDK 或保证。

## Google Agent Compute Engine：架构反例，尚非已验证适配接口

2026-10-22 官方架构文章介绍 MicroVM、snapshot/fork、共享 Cloud Storage FUSE，以及在沙箱外保管长期凭据、按会话身份代理访问的设计。这是架构级证据，本轮没有取得完整稳定控制/数据面 API、幂等合同或生产准入资料。[官方架构说明](https://cloud.google.com/blog/topics/ai-infrastructure/agent-compute-engine-deep-dive/)

设计判断：统一模型应允许 delegated/workload identity/egress credential broker，不强制所有供应商把业务秘密注入 guest env。该产品仅列为观察候选，不能据其宣传的延迟、持久性或 Google 内部使用情况判定 Fusion 已可接入。

## 对统一合同和三场景的影响（设计推断）

合同应分别表达部署资源、逻辑会话与计算实例；区分空闲超时、不可续期硬时限、实例最长寿命和重建行为。访问类型除端口和协议外需能表达受管 invoke 与受管 WebSocket，并明确认证、路由和代次。存储应表达独立资源或会话从属资源、删除传播、共享与独占约束；身份应区分云执行角色、调用者与短期凭据。创建幂等和结果不确定时的对账必须逐适配器证明。

个人场景须证明用户数据跨计算替换保留、独占写入、删除与授权边界；Task 须证明 Runner 协议、凭据和执行现场；Automation 须证明 Worker 协议、journal 恢复与旧实例围栏。若任一要求无法满足，应拒绝该 provider/profile 组合，不能凭这些文档宣称三场景已支持。

证据优先级：API/生命周期/配额文档优先于介绍文章。本文没有验证任何产品的完整创建幂等、Fusion gRPC/WS relay、真实数据恢复、商业 SLA 或部署地域；这些全部进入后续准入。全部目标 case 仍为 planned。
