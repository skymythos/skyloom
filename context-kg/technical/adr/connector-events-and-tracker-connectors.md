---
type: Architecture Decision
title: Connector 事件与 tracker Connector
description: 记录 provider Webhook 复用持久事件链路、平台全局入口与独立监听、事件触发多订阅表达，以及 Linear/Jira tracker Connector 的认证、事件入口与首期边界。
tags: [architecture, connector, automation, event, tracker]
status: draft
updated: 2026-11-11
sources:
  - id: automation-trigger
    resource: /contracts/automation/v1/policy.go
    title: Automation Trigger 合同（event kind 与精确事件类型）
  - id: automation-subscription
    resource: /contracts/automation/v1/events.go
    title: 事件订阅合同（单值 type 与 derived 标记）
  - id: connector-event-entry
    resource: /components/control-plane/internal/agents/connector_event_ingress.go
    title: Connector 原生 Webhook 入口、来源前缀与派生签名密钥
  - id: connector-event-adapters
    resource: /components/control-plane/internal/connector/event/event.go
    title: 可插拔 provider 事件适配接口与事件目录
  - id: tracker-connector
    resource: /components/control-plane/internal/connector/tracker/domain.go
    title: tracker Connector 部署级定义、个人凭据与 Issue 查询
  - id: connector-events-api
    resource: /api/openapi/paths/connector-events.yaml
    title: 事件目录、全局 Webhook 管理与就绪状态 API
  - id: tracker-connectors-api
    resource: /api/openapi/paths/tracker-connectors.yaml
    title: tracker Connector 成员与管理员 API
  - id: automation-orchestration-adr
    resource: /technical/adr/automation-task-orchestration.md
    title: Automation 的能力锁与执行边界
---

# Connector 事件与 tracker Connector

## 背景

Automation 已有持久事件队列、订阅、路由与准入链路，但此前唯一公共事件入口使用平台自有的 Cowork 信封（自有签名头 + 固定四字段 body），GitHub/Linear/Jira 的原生 Webhook 无法直接接入。GitHub Connector 是只读 Git 平面，没有事件入口；Linear/Jira 此前只有创建任务页的占位，后端零实现。

三家 provider 的签名头、事件命名与 payload 差异很大，且 Jira Cloud 有合规约束：官方不接受应用收集客户个人 API token，推荐部署级 OAuth 2.0 (3LO) app。同时，Connector 事件是"外部事实入站"，不是执行能力；若把它做成 Automation 的能力锁，会越过 [Automation 执行边界](/technical/adr/automation-task-orchestration.md) 中只有 Skill/MCP 才作为能力锁的定义。

## 决策

### 1. 事件复用既有持久事件链路

provider 原生 Webhook 统一进入既有持久事件队列、订阅、路由与准入，不新建事件总线。新增的 Connector 入口只做两件事：验证 provider 原生签名，把 payload 归一化成扁平、字段稳定的平台事件；归一后的事件写入同一队列，复用既有幂等、租户、深度与准入限制。入口不使用内部 Cowork 信封，也不让投递方决定 workspace 归属（Connector 来自路径，Workspace 由匹配的已发布订阅确定，source 由平台生成）。

### 2. 事件触发按多个精确类型派生订阅

Automation 的 event 触发器表达为 (Connector, 精确事件类型集合)，事件类型使用 provider 命名空间前缀并精确匹配。发布时为每个 (connector, 精确 type) 派生一条订阅，标 derived，由发布流程按目标集合幂等同步并停用多余项；不把订阅合同扩展为 types 数组，也不引入通配匹配。

选择原因：复用单订阅路由/准入的全部既有不变量（generation 快照、busy 策略、admission、删除定义按 definitionId 全停）；每条订阅可独立演进代次；对事件类型去重后，同一事件最多命中一条派生订阅，不会重复创建 Run。触发器只把 Connector 当作事件来源，不引入 Connector 能力锁。

### 3. Linear/Jira 作为一等 tracker Connector

tracker Connector 采用"部署级定义 + 每用户个人授权"：provider、站点/API 地址与启用状态由管理员维护并带 revision；个人凭据按既有 Connector 凭据模型加密、绑定身份与定义 revision，并在定义变化后要求重新授权。Linear 使用个人 API Key（GraphQL）；Jira Cloud 使用部署级 OAuth 2.0 (3LO) app（管理员配置 client）加个人授权（Bearer），不收集个人 API token，符合 Atlassian 合规要求。个人授权与登录身份是两个独立授权域，沿用 [企业身份与文档连接器边界](/technical/adr/enterprise-identity-document-connectors.md) 的划分。

事件侧不需要个人凭据；凭据只用于以当前用户可见范围读取 issue。Task 仍要求 Git 仓库，本期不放开"只有 tracker 需求、没有代码仓库"的任务形态。

### 4. 事件入口授权由部署根密钥派生

每个 (connector, provider) 使用平台统一入口 `POST /hooks/connectors/<connectorId>`，签名密钥从部署根密钥的独立全局域派生。平台管理员在连接器目录查看回调地址与密钥，用带 revision 的全局开关启用 Webhook，并将地址和密钥配置到 provider。普通工作区成员和管理员的 Flow 查询不返回全局签名密钥。入口先验签后解析，未知、Connector 停用、Webhook 未启用或无适配器统一按不可用处理；部署配置的静态事件来源不能使用平台保留的 Connector 来源前缀。

成功验签且有效的投递在全局范围记录 provider 与密钥指纹。GitHub ping 只验证、不触发流程；根密钥轮换后旧验证失效。工作区的事件来源列表统一读取全局开关及验证状态，区分不支持、Connector 停用、Webhook 未启用、等待验证和已验证，发布与恢复执行同一就绪校验。

入口先持久化归一化事件，再确认接收；按 Connector 和 Delivery ID 去重，原始内容变化返回冲突。路由在同一事务中冻结各 Workspace 的精确事件类型、仓库、分支及标签匹配结果，并物化工作区事件与路由；同一投递可触发多个工作区，重试不重新展开订阅。PR 分支过滤针对目标分支，push 针对推送分支；标签保留完整名称边界。旧事件键冲突时回滚本次全部扇出并把入站行标记为 conflict，让后续事件继续处理。

GitHub 的事件 subject 必须选择同 Connector 的已绑定工作资料仓库；手工订阅与旧订阅在全局路由前也受此约束。仓库仍来自用户现有 Git 授权，不引入管理员维护的工作区仓库授权表，也不在执行前增加专门的 Git 权限查询；沿用原有执行身份、凭据解析与实际 Git 访问失败处理。保存草稿不修改当前订阅，发布后才生效。

首期采用手动配置，不做自动注册，也不引入 GitHub App；provider 以事件适配器可插拔接入（GitHub/Linear/Jira），新增 provider 通过适配器与事件目录扩展，不修改入口协议。

### 5. Webhook 使用独立 HTTP listener

同一 Control Plane 进程监听业务与 Webhook 两个端口，Webhook listener 只接外部事件回调，业务 listener 不再接这些回调。`--webhook-address` / `FUSION_WEBHOOK_ADDRESS` 默认 `127.0.0.1:8081`；容器部署显式监听 `0.0.0.0:8081`。平台管理员在首次初始化或连接器目录的“平台公网地址”中统一配置管理平台与 Webhook 的两个公网地址，以同一版本原子保存到数据库，修改后各实例下一次读取生效。管理平台地址用于登录授权回调和 Console 链接，Webhook 地址用于专用监听入口，两者不混用；初始化可暂留空，监听地址仍由部署管理。旧部署的 Console 地址只在字段尚未初始化时导入，后续环境变量不能覆盖管理员保存或明确清空的值。内部定时投递使用 Webhook 服务端口，不依赖公网地址。平台设置不会自动修改 DNS、TLS、代理或 provider 已登记的回调 URL，管理员仍需同步外部配置。

Ubuntu 可将 Tailscale Funnel 代理到 Webhook 专用端口，业务端口保持原有访问范围。具体服务暴露、端口转发与迁移步骤见 [Helm 运维说明](/../deploy/helm/README.md)。

### 6. 存量升级

旧工作区入口 `/hooks/connectors/<workspaceId>/<connectorId>` 停止接收，旧工作区签名密钥和验证证据不自动升级为全局证据；旧事件、工作区订阅与 Run 数据保留。新增全局开关缺省关闭。部署独立端口后，管理员需要配置新的公共基础地址，在目录启用 Webhook，将全局地址和密钥更新到 provider，并发送有效投递重新验证。旧 GitHub 流程若未明确绑定监听仓库，需要补齐绑定并重新发布；不能用空 subject 监听平台全部仓库。

## 被否方案

- **新建独立事件队列**：订阅、路由、准入、幂等与租户边界都要重做，并与 Automation 的 Run 链路断开。
- **给订阅增加 types 数组或路由通配**：需要改合同、SQL 匹配语义、旧数据兼容与全部准入路径，收益只是少几行数据；精确类型也更利于配置、映射与排障。
- **收集 Jira 个人 API token**：违反 Atlassian Cloud app 的合规红线。
- **首期引入 GitHub App 作为唯一事件接入**：需要部署方持有 App、公网回调与安装流程；自动注册的收益不足以抵消首期成本，手动 webhook 已覆盖三家 provider。
- **把 Connector 作为 Automation 能力锁**：Connector 是事件来源与只读数据入口，不是执行能力；与既有 Skill/MCP 能力锁边界冲突。

## 后果与边界

复用既有链路使事件的权限、幂等与审计和 Run 保持一致，Console 在平台目录管理全局 Webhook，在 Automation 编辑页按全局状态选择来源与精确事件目录；代价是派生订阅行数随事件类型增加，同步逻辑必须保证幂等清理且不误伤手工订阅。provider 差异（签名、事件命名、字段裁剪）收敛在事件适配器内，入口与 Automation 不感知 provider 细节。

真实外部 E2E（GitHub/Linear/Jira 租户）仍需部署后验收；本地签名投递、真实 PostgreSQL 和正式页面浏览器检查分别提供组件级证据；Jira admin webhook 的 `X-Hub-Signature` 精确形态待真实租户实测（当前兼容 WebSub `sha256=` 与裸 hex 两种常见形态）。首期不含 GitHub App、provider Webhook 自动注册、Connector 写操作（评论/改状态）与纯 tracker（无 Git 仓库）Task；这些能力需要独立立项。
