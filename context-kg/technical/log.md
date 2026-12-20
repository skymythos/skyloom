## 2026-12-19

### 多 Managed Agent 驻群协作、群定时任务与 IM 全场景架构提案（草案）

- 新增定稿待实施技术提案 [基于 GroupChat 共享总线的多 Managed Agent 驻群协作与群定时任务技术方案](proposals/group-managed-agent-collaboration-and-schedule-design.md)（`status: draft`），并同步更新 [技术提案索引](proposals/index.md)。
- 明确平台级 IM Bot（保留私聊总入口 + 群聊默认主采集与内置管家 `builtin-platform-assistant`）与独立 Managed Agent Bot 的双层协同模型：物理群按组织租户归并至唯一 `GroupChat`（补齐 `bound_workspace_id`、`GroupLifecycle` 退群软解绑与群解散写屏障），工具协议经独立 `components/mcp-gateway` `BuiltinURL` 与无状态 `Bearer v4.` `GroupRuntimeScope` 投影 `skymythos_group_*` 工具集，闭环 2×2×3「信息 · 资料 · 记忆」全场景设计（封堵沙箱磁盘快照与 `platformcli` 的 `Personal Base` 旁路、跨 Bot 共享 `groupmaterials` 消除飞书跨 App 下载 403、补齐普通群引用回复续答与 `P2MessageRecalledV1` 撤回联动、免个人 OBO 群云文档授权）及三梯队历史遗留代码退役路线。当前未修改业务代码或执行部署验收。

## 2026-12-16

### Lark CLI 转独立 lark-mcp Server 与 mcp-gateway 按需启用方案（草案）

- 新增合并后的草案技术提案 [Lark CLI 转独立 lark-mcp Server 与 mcp-gateway 按需启用方案](proposals/lark-mcp-gateway-on-demand-design.md)（`status: draft`），统一沉淀架构决策取舍与完整技术设计。
- 明确拆分为独立无状态 `components/lark-mcp` 服务：采用 `larksuite/cli v1.0.98` Server Mode 纯 Go 进程内直调（零子进程）与 `shortcuts` 自动编译结构化平铺 MCP Tools，按企业 Lark App 开通权限（`lark_application_scopes.go`）自适应暴露并叠加运维域剔除、共享群只读与 128 工具数上限三道护栏；由 `mcp-gateway` 前置代理并接入个人连接 `ContentConnection` 单一授权事实源；从 `control-plane` 与 `runtime` 双镜像均移除 `fusion-lark-cli`，结合 SEP-2640、`localconnector` 分块隧道与控制面 `File Bridge`（`SandboxProvider` / `LocalConnectorProvider` / `S3Provider`）实现按需启用。保留现行 `stable` 文档不变，未修改业务代码或执行部署验收。

## 2026-12-07

### Fusion Agent Memory 原生虚文件记忆引擎与 Mem0 退役

- 落地 [Fusion Agent Memory 技术方案](proposals/fusion-agent-memory.md) 与 [ADR](adr/fusion-agent-memory.md)，在控制面同进程实现零向量 Go 引擎、`fusion_agent_memory` schema、Base Share 三层防火墙、三段式无锁慢压缩、`skymythos memory` CLI、Sandbox `.fusion/memory/` 快照及策略 B 迁移工具。
- 物理移除 `libraries/memory/mem0`、`deploy/mem0`、`deploy/control-plane/supervisor.py` 与 `FUSION_MEM0_*` / `mem0-token` 配置；同步更新 [运行合同](memory-runtime-contract.md) 与 [运维手册](operations/agent-memory-runtime.md)。
- 清理已退役 Mem0 墓碑文档（`adr/mem0-postgres-memory.md`、`operations/mem0-memory-runtime.md`、`../quality/mem0-memory-runtime.md`）与索引残留，保留历史日志可追溯性。

## 2026-11-02

### 项目主会话持续输入

- 更新[协作运行合同](projects-coordination-runtime.md)及[分层用例](../quality/test-cases/projects-coordination-runtime.md)，补普通新输入、真实消费状态、分段与来源冻结、主轮专用停止、历史暂停显式恢复，以及固定主运行器与旧渠道兼容。
- 新增[持续输入与独立停止决策](adr/project-main-continuous-input.md)，保持既有协调/执行与个人项目并行边界。受控真实Pi和隔离production浏览器分别记录，当前分支尚未部署，不据此宣称外部模型业务效果或线上生效。

## 2026-10-29

- main续作完成各聊天入口完整UI载体、只读生产工具与双层MCP身份透传；仅本任务代码提交并部署本地OrbStack revision 61，真实模型生成、持久化和刷新历史单卡回放通过。干净发布版4967项前端测试及Go门禁通过；91路由完整业务矩阵和资源缺口仍分开记录，见[续作验收](research/tdesign-main-completion.md)。未推送远端。

## 2026-10-28

- 根据用户确认路线收敛[统一前端技术方案](proposals/tdesign-console-migration.md)及[生成式UI专项](proposals/assistant-ui-generative-ui.md)，补展示Envelope、组件目录、稳定身份、动作与失败合同、G0–G4阶段；设计完成状态与运行验证分开。

- 按用户新方向调整为全站基础控件采用 TDesign、对话保留 assistant-ui；补充[生成式 UI 接入方案](proposals/assistant-ui-generative-ui.md)，核对0.15.31公开导出，区分原生Part、Tool UI与present前端工具循环，尚未接入。

- 整理 [全站 TDesign 迁移技术方案](proposals/tdesign-console-migration.md)，给出自有消息权威、原树业务卡、富输入分阶段接入、完整浮层子树迁移和 P0–P6 验收/回滚合同；尚未实施。

- 新增 [TDesign React 与 Agent Chat 迁移可行性](research/tdesign-react-feasibility.md)，核对固定 npm 发布包与五个聊天入口；仅调研，未替换现行设计规范或业务组件。

### 统一 Sandbox Provider proposal 转入 TODO

- 按用户要求将[统一方案](https://github.com/SkyMythos-ai/fusion-harness/blob/e030026c3382809b44094d9f670816cbdfbbed51/context-kg/technical/proposals/unified-sandbox-provider-design.md)标为TODO、暂缓推进；保留草案、调研及验收资料，待用户明确恢复。仅修改文档状态与导航，不启动实现、接入或部署。

### 自建 Sandbox 资源管理完备性调研

- 新增[当前资源需求与四底座核对](https://github.com/SkyMythos-ai/fusion-harness/blob/e030026c3382809b44094d9f670816cbdfbbed51/context-kg/technical/research/self-hosted-sandbox-resource-fit.md)，区分旧协议不足、目标合同可表达、adapter尚缺与底座保证待证实；当前备份关闭、软删恢复不是备份恢复。
- 补充[方案](https://github.com/SkyMythos-ai/fusion-harness/blob/e030026c3382809b44094d9f670816cbdfbbed51/context-kg/technical/proposals/unified-sandbox-provider-design.md)的生命周期epoch、实际资源与更新计划、容量/placement及受限诊断，并新增[R01–R06 planned用例](https://github.com/SkyMythos-ai/fusion-harness/blob/e030026c3382809b44094d9f670816cbdfbbed51/context-kg/quality/test-cases/unified-sandbox-provider.md)。仅做源码/方案调研，未编码或部署，不宣称四底座全部资源管理已兼容。

### Sandbox Provider 首期收敛为自建开源底座

- 按用户最新范围更新[统一方案](https://github.com/SkyMythos-ai/fusion-harness/blob/e030026c3382809b44094d9f670816cbdfbbed51/context-kg/technical/proposals/unified-sandbox-provider-design.md)与[验收](https://github.com/SkyMythos-ai/fusion-harness/blob/e030026c3382809b44094d9f670816cbdfbbed51/context-kg/quality/test-cases/unified-sandbox-provider.md)：SIG Agent Sandbox为基线、Kruise为首要新增目标，OpenSandbox/CubeSandbox检验服务化与模板/MicroVM差异；四底座×三用途逐格准入。
- 云调研与CL用例保留后续参考，不作为首期实现/合入门槛；Core不变量及个人持久数据要求不降低。仅调整方案与验收范围，未实现或部署。

### 云托管 Sandbox Provider 反向验证

- 新增[云产品证据](research/cloud-managed-sandbox-provider-evidence.md)，核对 AWS Runtime/Code Interpreter、Azure Sandboxes/Dynamic Sessions、阿里 Agent Sandbox/AgentBay/AgentRun、腾讯托管沙箱与 Google ACE 的官方边界；账号/地域/产品阶段和真实能力仍需准入验证。
- 更新[统一方案](https://github.com/SkyMythos-ai/fusion-harness/blob/e030026c3382809b44094d9f670816cbdfbbed51/context-kg/technical/proposals/unified-sandbox-provider-design.md)及[planned验收](https://github.com/SkyMythos-ai/fusion-harness/blob/e030026c3382809b44094d9f670816cbdfbbed51/context-kg/quality/test-cases/unified-sandbox-provider.md)：补部署/会话/计算分层、RuntimeLease、DataBinding、受管数据面、外置凭据、执行前代次屏障和能力组合限制；个人首期仅准入独立挂载卷，工具backend不冒充完整Provider。本轮未改代码或创建云资源。

### 统一 Sandbox Provider 设计与准入矩阵

- 新增[统一改造方案](https://github.com/SkyMythos-ai/fusion-harness/blob/e030026c3382809b44094d9f670816cbdfbbed51/context-kg/technical/proposals/unified-sandbox-provider-design.md)与[三场景验收](https://github.com/SkyMythos-ai/fusion-harness/blob/e030026c3382809b44094d9f670816cbdfbbed51/context-kg/quality/test-cases/unified-sandbox-provider.md)：定义个人、Task、Automation 的归属、计算/数据生命周期、异步操作、服务访问及调用链改造。
- 将 Kruise Agents、CubeSandbox、OpenSandbox、SIG Agent Sandbox 分别列出当前实现、可适配范围与准入阻塞；全部目标验收为 planned。只交付设计，未改业务接口、部署或切换 Provider。

## 2026-10-27

### SkyBot 正式导航与会话生命周期

- 同步 [会话优先方案](proposals/skybot-conversation-first-interaction.md) 和 [验收映射](../quality/test-cases/skybot-conversation-first.md)：Projects + Quick Chat、固定主会话、轻量 discussion 身份、右侧子聊天、关闭历史与执行解耦。
- 保留原地项目关联及上下文迁移为后续范围；本地组件、存储和生产 HTTP fixture 的证据不等同部署或 provider 业务验收。


### SkyBot 会话优先 HTML 交互原型

- 侧栏优化：来源图标与执行状态独立，使用执行中、等待你输入、待验收等图标/文字；项目折叠保留待处理数，悬停展示完整标题。新增可显式载入的独立状态示例，等待暂停、回答后恢复原工作；24组交互和36组布局检查通过，仅为本地原型。
- 消息入口补充：派发消息与完成回执按 Thread ID 直达右侧子聊天，顶部管理进入列表；关闭历史只读，不按最近任务猜目标。原型 22 项模型/适配测试、22 组浏览器交互、30 组布局、类型检查和构建通过。
- 按用户要求恢复既有 Threads 管理：原型直接复用正式 `ProjectThreadsPanel`、右侧详情与 `ChatWorkspaceLayout`，移除另造的三页签列表；保留主会话、双草稿与分栏宽度偏好，关闭历史沿用归档筛选。数据在 Demo 传输边界模拟，正式源码未修改；独立 HTML 依赖与 worker 内嵌。
- 再按用户主从与生命周期纠正：项目名称固定进入主会话，子Thread来源分为讨论/Agent，侧栏仅活跃子项，关闭记录保留在既有Threads管理并支持只读查看/重开；关闭不停止执行或触发重复派发。菜单替代分散加号。最终17项模型、19项浏览器交互与12组布局通过，原型与正式实现证据保持区分。
- 按截图反馈与后续决定修订为 **Projects + Quick Chat**：项目入口直达 Thread 聊天，仓库融入资源，去除独立项目首页和重复会话列表，资料进入右栏；普通项目讨论不强制执行。浏览器回归先证明旧版卸载主聊天，再验证新版15项交互与12组布局通过。
- 新增可独立打开的 Demo 与构建说明（历史原型已移除，见 Git 历史），覆盖统一会话、仓库消歧/多选、原地创建或加入项目、草稿保留、协作与待生效上下文。复用正式共享控件及主题，修正 fixture 构建遗漏共享 CVA 样式的问题；4项状态测试、类型检查、主应用与Demo构建、13项交互及12组桌面/短窗布局通过。原型仅使用本地样例，不证明正式后端迁入或真实业务执行。

### SkyBot 会话优先交互方向

- 保存用户认可的[会话优先与渐进上下文交互](proposals/skybot-conversation-first-interaction.md)：统一会话入口、按需关联仓库、原地加入项目和渐进协作；补充[待实现验收矩阵](../quality/test-cases/skybot-conversation-first.md)。源码调查确认三组导航、主会话入口及原生目录绑定差距；产品目标与建议技术安排分开，尚未实现或部署。

- 采用[Sandbox 有头浏览器与按需远程视图](adr/sandbox-agent-execution-boundary.md)：browser runtime feature 增加 headless/headed，headed 在 Sandbox 内用 Xvfb 运行完整 Chrome；人肉查看按需启动 x11vnc/noVNC。默认个人 SkyBot/开发机 runtime 镜像承载视图依赖，不新增 UI 镜像；独立 desktop runtime feature + 控制面 WS 代理按[产品化提案](proposals/sandbox-desktop-view.md)留待实施。
- 本地镜像构建加速落地：工具链按内容标签复用、Playwright 与桌面视图依赖拆层、runtime 与 Console 产物解耦、npm/apt/pnpm/pip/uv cache mount，以及本地 apt/npm/PyPI/uv 镜像参数；实测首次冷层约 6 分 4 秒、热层无改动 15 秒、只改 runtime 代码 22–32 秒。入口见 [deploy/helm/local.md](../../deploy/helm/local.md) 的“本地镜像构建加速”。

## 2026-10-23

- 新增 [上下文观测与 OTel 端到端集成设计](context-observation-otel-integration.md)：定义由现有 `llm.call/tool.call/agent.turn` 与内容平面装配统一 `ContextReport` 的合同、按 seq/时间窗的归并规则、`task-context` 接口与 Console 接入，并列出请求身份、内容关联、压缩事件、文件活动与 SkyBot 路径的补齐顺序。
- 同日落地 P0 前端切片：Console 新增上下文装配器，并把上下文观测并入执行详情第 4 个 Tab（复用页面骨架、错误横幅和 Tabs），旧 `/context` 深链重定向；补充固定数据 production build 验收夹具。复用 `runs-get`/`task-content`，未新增服务端接口与采集点，真实 OTel 后端联调与 P1 埋点仍未实施。
- 补充上下文 Tab 的深链状态（`request`/`panel`/`tab`）和正文权限失败态；随后完成 P1 第一批：ACP usage 事件生成 `sessionId:sequence` 的 `ModelCallID` 并贯通到 OTel `fusion.gen_ai.call_id`；工具内容日志改用 `tool.call` span 的 context、消息内容优先用 `agent.turn` context，使内容表的 trace/span 关联到真实调用。消息级 callId 已贯通；服务端 `task-context` 聚合/分页已实施，Console 已接入并保留 trace 回退；真实压缩 span event 已由 recorder/projector 在 summaries 增长时产生；SkyBot Inspector 上下文 Tab、文件活动与 Agent 使用聚合已实施；真实 OTel 后端联调仍未实施。随后补齐 projector 内容的 SpanID 归属和客户端按 `agent.turn` 关联消息内容；消息级 `ModelCallID` 已贯通 ACP assistant message、content pipeline、内容表查询与客户端装配，已有环境需执行内容表迁移。

## 2026-10-22

- 按代码复核结果修订 [Agent Service 架构提案](proposals/agent-service-architecture-and-integration.md)：员工节点的外部等待改为"启动前停住"，纠正 journal 导出边界、预算治理关闭、委派深度 1、Turn 授权 fence 与墙钟超时传导等描述；新增 §8.4 与 §18 修订记录。提案仍为 `draft`，未据此开发。
- 同一提案补产品边界核对：Automation 委派员工落在产品基线明确排除的"定时/事件工作"范围内，且与"二级招募与横向委派暂不开放"冲突，两条列为 P3 前置产品闸门；更正 `budget_mode=none` 为已确认产品决定而非实现缺口；统一 SkyBot 与 `EmployeeInstance kind=root` 的身份；区分群内回复身份与执行身份；修正 A2A 与"独立 CLI"措辞；补充员工提问无业务超时、员工执行绕过 Run 级隔离、Projects 派发入口与读取侧复验权限等约束。

## 2026-10-21

- 按用户新决定改用[官方 Lark CLI 与 Skills](adr/lark-official-cli-skills.md)，更新[接入与授权合同](lark-cli-integration-design.md)，移除已退役的源码提取方案和三项只读 MCP 实现文档；旧连接/刷新状态保留，历史实现由 Git 追溯。

- 恢复独立语音切片，区分[当前实现](https://github.com/SkyMythos-ai/fusion-harness/blob/ef1cbfa1bde05d6aa26e9d0600ff542722d5a765/context-kg/technical/voice-session-implementation.md)与原设计目标；首版只交付追加排队与精确任务控制，不宣称真实 steer 或外部音频验收。验证入口见[语音控制验收](https://github.com/SkyMythos-ai/fusion-harness/blob/ef1cbfa1bde05d6aa26e9d0600ff542722d5a765/context-kg/quality/voice-session-acceptance.md)。

## 2026-10-20

### 聊天版本分享边界

- 按用户要求移除聊天“分享选中版本”的入口、API 与专用执行链路；保留既有历史数据和独立的群报告交付，现状边界同步至[群调研与报告交付合同](im-group-work-report-delivery-contracts.md)。

### 全 worktree 审查

按 Standards/Spec 两轴及刷新并发独立复核，修复数据库权威时间、发送前取消/claim 确认恢复、前置总预算、Slack 目录故障隔离及个人授权入口/状态兼容。完整修复与隔离证据见[实现验收](https://github.com/SkyMythos-ai/fusion-harness/blob/8a64d8ee2675e5ea7dc4cf6611e5742a53c1b4ee/context-kg/technical/lark-readonly-tools-implementation.md#全-worktree-审查与修复)。本轮授权本地提交，不推送或部署；真实租户验收后补。

### UAT 按需自动续期

复用原 Connector 的加密内容凭据、OAuth 和读取入口，增加持久刷新租约/凭据 generation，处理跨实例并发、撤权、退避、写后未知与落库失败。正常轮换不改变授权 revision，scope 只允许缩减；旧同步链路在内容返回与导入前复验当前授权。实现与隔离证据见 [只读工具实现](https://github.com/SkyMythos-ai/fusion-harness/blob/8a64d8ee2675e5ea7dc4cf6611e5742a53c1b4ee/context-kg/technical/lark-readonly-tools-implementation.md#uat-自动续期)；真实租户验收后补，未部署。

### 首批只读工具

- 实现 [Lark Connector 首批只读工具](https://github.com/SkyMythos-ai/fusion-harness/blob/8a64d8ee2675e5ea7dc4cf6611e5742a53c1b4ee/context-kg/technical/lark-readonly-tools-implementation.md)：企业三项工具开关、逐操作内容授权、官方请求映射与纯转换，接入现有 Worker/Session MCP/单角色 IM，按原执行与群范围复验权限。无 CLI runtime；本轮仅代码与隔离测试，真实租户、真实 IM/模型和部署验收后补。完整方案中的后续阶段仍保留 draft。

- 新增 [Lark Connector 企业工具治理与服务端接入技术方案](lark-cli-integration-design.md)，以 main e3839087 和官方 CLI v1.0.98 固定源码核对能力及缺口。按用户明确要求，能力、工具 schema 和业务边界归各自企业 IM Connector；Lark 内置其 SDK/OpenAPI 与既有 MCP 实现，不再定义跨 IM 企业操作能力。复用既有身份、会话、授权、交互与交付基础设施。状态为 draft；未实现、未部署、未执行真实租户验收。
- 明确 Connector 的企业托管与 tools 治理职责：企业统一管理 App、凭据和工具开放范围，MCP 负责工具暴露，服务端直接调用 SDK/OpenAPI，CLI 仅作调研与离线验证参考；按操作区分应用身份与用户委托，不要求成员安装 CLI 或创建 App。增加策略收紧后发现/调用一致性及共享 App 的 A14 验收。
- 按用户明确的运行边界移除生产 CLI 子进程、wrapper、FD 凭据及二进制发布设计；新增工具由现有服务内 handler 经 SDK/OpenAPI 执行，无需 fork 官方 CLI。同步请求/错误/构建合同与 P0、A04、A08 验收；具体 API 映射仍待 P0 核实。
- 新增[官方 CLI 源码复用核查](https://github.com/SkyMythos-ai/fusion-harness/blob/8a64d8ee2675e5ea7dc4cf6611e5742a53c1b4ee/context-kg/technical/lark-cli-source-reuse.md)：区分公开包导入、业务代码提取与 CLI 宿主；源码复用不要求生产执行 CLI，原身份、策略、账本及交付权威继续复用。SDK/API 与真实租户能力仍待 P0 验证。

## 2026-10-18

- 采用 EverOS 同容器与平台默认模型桥（`adr/mem0-postgres-memory.md`，已清理），移除独立 LLM 连接配置；按请求解析当前平台默认模型和平台凭据，调整启停次序以覆盖原生任务恢复。
- 删除旧同容器 ADR，运行约束保留在[文件记忆合同](memory-runtime-contract.md)，同步运维与恢复说明（`operations/mem0-memory-runtime.md`，已清理）。源码验证与现网发布分别记录。

## 2026-10-17

- 按用户要求实现 EverOS 与 Control Plane 同容器，统一镜像和进程监管，保留独立持久卷并明确同信任域边界。当前模型复用与监管决策见平台模型桥（`adr/mem0-postgres-memory.md`，已清理）。
- 删除旧的文件记忆 ADR，将仍有效的权威、人工修订及业务合同迁至[运行合同](memory-runtime-contract.md)，同步入链和运维手册。旧部署与真实业务验收证据保留各自时间范围。

## 2026-10-03

### 群会话入口与聊天页头纠正

更新[数字员工与群协作技术方案](https://github.com/SkyMythos-ai/fusion-harness/blob/e8ce8d87f7390f388db06bdde0ef6818e7cbc3f3/context-kg/technical/adr/digital-colleague-learning-and-formation.md)：群消息延续共同 GroupChat，个人执行容器按本人/工作区/群/员工稳定复用；准备后登记分类，个人聊天导航排除新旧群执行容器，员工历史学习保留。旧在途回执及单轮上下文屏障不变；页头职责 key 防止会话切换残留重复指令入口。验证和发布证据独立记录，真实新增 IM 消息待用户验收。

### 群聊回复位置

更新[平台 Bot 指令与持续会话](adr/lark-platform-bot-commands.md)：普通群聊与托管角色提示默认主消息流，引用不视为话题，显式 `/topic`、既有 Root `/thread` 和真实话题续聊保留；入站策略冻结贯通进度、结果与供应商重投。相关 PostgreSQL/race、SDK HTTP 合同通过，线上新 IM 消息展示待验收。
