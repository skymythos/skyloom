---
type: Test Case
title: Group Sandbox 管理与项目记忆验收
description: 验证 Web 群只读管理、IM 个人工作关联，以及 Projects 记忆维护、作用域与失败恢复。
tags: [groupchat, sandbox, project, memory, readonly, prototype, acceptance]
status: draft
updated: 2026-10-28
---

# Group Sandbox 管理与项目记忆验收

需求：[当前产品方案](../../technical/proposals/group-owned-sandbox.md)。前置：两群具有不同记忆、成员和关联工作；同一演示用户/Workspace 下有 Fusion 与 ReFrame 两个独立项目。数据与权限均为本地模拟。

2026-10-28 用户收敛 Web 范围，前版群时间线、消息勾选、Web 个人/Task 交接用例退出当前验收；其旧 verified 不继承到新版。编号新增为 GSM/PM，避免复用原有语义。

| ID | 步骤 | 预期 | 状态 |
| --- | --- | --- | --- |
| GSM-01 | 点击左下Group Sandbox、搜索群名、清除搜索、打开群 | 入口与会话列表分离且底部可达，打开独立管理页；卡片目录进入Employee式概览；主栏工作与记忆、右栏群资料与成员，按需进入完整只读明细 | 原型 verified |
| GSM-02 | 检查群详情、查看记忆来源 | 群内容只读；没有会话时间线/群输入框/消息移交/新建任务；来源为受限摘录 | 原型 verified |
| GSM-03 | 查看关联工作 | 区分个人 Sandbox 工作与显式 Task；本人可看自己的详情，其他人只公开摘要 | 原型 verified |
| GSM-04 | 群A→B→A、来源弹窗打开关闭 | 不串群、来源属于原对象、Escape正确回焦 | 原型 verified |
| GSM-05 | 模拟成员校验失败、退出群；再打开个人Project | 群数据与操作关闭，个人Project仍可使用 | 原型 verified |
| PM-01 | 打开项目、点击项目记忆、关闭辅助面板 | 固定主会话仍在；记忆不在项目设置；界面说明仅本项目使用 | 原型 verified |
| PM-02 | 编辑条目后取消；再次编辑保存；刷新 | 取消不写，保存更新版本/正文，刷新恢复 | 原型 verified |
| PM-03 | 编辑Fusion期间切换ReFrame再返回 | 草稿隔离保留或明确取消；不可将Fusion条目保存到ReFrame | 原型 verified |
| PM-04 | 停用、查看停用条目、重新启用 | 状态与有效记忆集合一致；说明后续轮次生效、不修改在途输入 | 原型 verified |
| PM-05 | 保存失败后重试；模拟版本冲突后读取当前版本 | 失败保留草稿；冲突不覆盖当前内容，明确刷新后重新编辑 | 原型 verified |
| PM-06 | 查看项目来源与群记忆 | 项目来源为对应会话/轮次；个人修订不改变群记忆 | 原型 verified |
| UI-01 | 列表、详情、项目辅助面板和编辑态的桌面尺寸/短窗 | 1024/1440/1920/2300与600/400短窗主要动作可达，无整页横向溢出 | 原型 verified |
| E2E-01 | 真实群同步/撤权、旧链接/检索/来源读取 | 后端按当前成员与历史范围强制拒绝，无缓存越权 | 生产 planned |
| E2E-02 | 同用户跨项目、跨Workspace、跨用户记忆召回与编辑 | 严格按真实scope授权，未授权群来源不能借项目记忆旁路 | 生产 planned |
| E2E-03 | 两会话提炼/修订、后台重试与在途Turn | 来源可追溯、版本冲突不覆盖、停用删除不复活、在途输入不变 | 生产 planned |
| E2E-04 | IM发起本人工作、个人环境继续、群卡投影与报告发布 | 同一工作身份和原授权公开范围，不因Web导航创建另一任务 | 生产 planned |

2026-11-15 已移除原型浏览器脚本与原型模型测试。历史结果仍位于本地 `output/playwright/group-sandbox-demo-v2/` 归档，原型来源可由 Git 追溯；这些结果不能证明正式业务验收。下方后端合同与正式测试映射继续保留。

2026-10-28 新版验证：fixture TypeScript、6项模型测试、独立production build与Console check/build通过。browser.mjs完成10组交互与18组桌面/短窗布局，另检查1024/1440×400编辑操作可达；来源弹窗键盘回焦、跨项目/关闭面板草稿保持、修订持久化、停用/启用、失败重试、版本冲突及群隔离通过。复查1440群详情、1024项目面板、400高编辑截图。报告report.json记录零pageerror、console error和外部/业务请求。verified只覆盖本地原型，生产E2E仍planned。

2026-10-28 导航收敛：Group Sandbox 移到左下角工具与管理区，独立页展示我加入的群；18组视口验证新增底部入口位置与命中检查，项目记忆草稿经管理页往返保留。最新证据 output/playwright/group-sandbox-demo-v3/，旧v2证据保留为上轮快照。

2026-10-28 Employee 模式修订：群列表采用资源卡片；详情为工作/记忆主栏与群资料/成员侧栏，按需进入完整记录。10组浏览器交互、18组桌面/短窗布局通过，补充400高下概览与明细切换滚动归零/焦点、成员搜索与空态检查；6项模型测试、fixture TypeScript、独立构建、Console check/build通过。最新证据为 output/playwright/group-sandbox-demo-v4/；无运行错误及外部请求。

## 群请求个人凭据与用量归属

以下是后端合同验收，与上文 HTML 原型结果分开。测试使用虚构用户和密钥，不调用付费供应商。

| ID | 验证行为 | 证据与边界 |
| --- | --- | --- |
| GC-01 | 群新请求拒绝平台或其他成员模型锁，拒绝发生在创建 Turn 前；旧回执不因重投换付费主体 | `group_personal_model_test.go`，应用与内存仓库 |
| GC-02 | 同群两位用户并发锁定与解析各自凭据，其他身份在读取密钥前被拒绝 | 同上，真实加密 Registry，本地虚构凭据 |
| GC-03 | 两位发起人的请求重投返回原 Turn，两笔模型调用费用累计到各自 OwnerUserID | `group_personal_usage_test.go`，Application/模型解析/Worker/运行记录组合，原生执行端为替身 |
| GC-04 | 缺凭据提示进入持久 outbox，调用 denied；重复处理无重复提示，新消息可执行 | `groupchat_credential_notice_test.go`，本机独立 PostgreSQL |
| GC-05 | 提示写入失败后恢复；即使执行端已可用，也只补通知、不运行旧请求；未知依赖故障保持 pending | 同上，PostgreSQL 故障注入与租约接管 |
| GC-06 | 群内不开放独立平台付费助手；直接调用亦被拒绝，模型锁定和运行次数均为零 | `platform_assistant_delegation_test.go`；个人私聊回归保留 |
| GC-07 | 真实 IM 身份绑定、真实 Runner 调用与供应商账单核对；后台群记忆服务独立费用 | 未验收，不由上述本地测试替代 |

代码入口：[群模型归属回归](../../../components/control-plane/internal/bot/chat/group_personal_model_test.go)、[用量归属组合回归](../../../components/control-plane/internal/bot/chat/group_personal_usage_test.go)、[通知与恢复回归](../../../components/control-plane/internal/bootstrap/application/groupchat_credential_notice_test.go)。

## 正式群管理与记忆验收（2026-10-28）

- `channel/groupchat/memory_test.go`：持久重启、CAS、幂等、来源精确版本/撤回、成员撤权、历史水位和对象存储失败。
- `legacy_consolidation`：已沉淀记忆的旧群保持可发现，已合并旧执行不能新增记忆到隐藏身份。
- `httpapi/groupchat/sandbox_test.go`：成员授权、持久记忆/可信名称/工作摘要响应、非成员拒绝。
- `bootstrap/application/groupchat_sandbox_works_test.go`：本人定位、其他成员最小投影与历史隔离。
- `bot/chat/group_memory_tools_test.go`：下一轮版本冻结、工具身份和固定群来源、撤权、正文预算和按ID读取。
- 正式页面与ProductShell导航组合：搜索分页、详情/来源、跨Workspace私人入口、刷新授权失败清空旧内容。
- 生产样式正式组件浏览器：1024/1440/1920/2300及600/400短窗共30布局，详情双栏几何、来源Escape回焦；本地样例网络替身。

这些检查不替代真实IM、Runner和付费模型的业务E2E；Web仍只读。
