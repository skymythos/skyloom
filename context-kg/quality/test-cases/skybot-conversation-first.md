---
type: Test Case
title: SkyBot 会话优先与上下文演进
description: 定义统一入口、仓库消歧、原地项目关联、在途切换及渐进协作的分阶段验收矩阵。
tags: [skybot, conversation, project, repository, regression, interaction]
status: draft
updated: 2026-11-03
sources:
  - id: requirement
    resource: ../../technical/proposals/skybot-conversation-first-interaction.md
    title: 用户认可的会话优先交互目标
---

# SkyBot 会话优先与上下文演进

## 范围与前置条件

适用 SkyBot 用户主会话、项目集合、受管仓库上下文与项目标签工作区。导航及主/子会话生命周期已完成本地自动化与生产构建 fixture 验证；下表涉及原地迁移、真实模型/环境的复合场景仍保留 planned，分项通过范围见后文，不能用局部通过替代整项业务验收。

准备同一用户下无关联会话、仅仓库会话、已有项目会话、历史 repository 类型对象及其会话；至少两个同名仓库、一个多仓库项目、一个无仓库项目、归档项目和无权目标。准备有消息、草稿、附件、修改文件与运行中/排队 Turn 的原会话，并记录所有稳定 ID、文件 hash、流游标、原生执行与目录身份。

## 验收矩阵

| ID | 输入与步骤 | 预期结果 | 覆盖状态 |
| --- | --- | --- | --- |
| CHATFIRST-01 | 打开新会话，输入中文、选文件和项目后取消；浏览项目集合 | 可直接输入；无会话、项目或执行记录增生；全局新会话不继承上一会话范围 | planned |
| CHATFIRST-02 | 首次发送时环境准备慢、投递超时；用原请求重试并刷新 | 输入与附件保留；仅一个会话和一次受理；真实失败和准备状态可见 | planned |
| CHATFIRST-03 | 点击项目名称与子Thread、再点项目；Quick Chat创建/加入项目；从旧本地状态刷新 | 项目固定进入mainConversationId，主会话不混入子列表；讨论/Agent来源可识别；ID、草稿、历史保留；空项目先主会话草稿，不增生记录 | planned |
| CHATFIRST-04 | 明确操作唯一仓库、同名歧义、仅讨论名称、未准备、离线及无权仓库 | 分别直接关联、就地选择、保持范围和显示不可用；标签只表达实际生效状态 | planned |
| CHATFIRST-05 | 多仓库追加、移除、准备部分失败；选择分支参考 | 不扩大为全部仓库；逐项反馈；不隐式checkout、克隆或覆盖文件；准备取消保留草稿 | planned |
| CHATFIRST-06 | 有历史/草稿/附件/修改文件的会话创建项目并加入；项目说明留空 | conversation/message/产物来源ID、深链、文件hash、目录和草稿保留；空说明可保存重开 | planned |
| CHATFIRST-07 | 加入已有项目；项目已有协调主会话和活动工作；用项目菜单新建讨论Thread快速讨论 | 不覆盖mainConversationId；新Thread发前无记录、发后独立ID并预选项目仓库；普通讨论不自动执行；不合并其他会话全文或扩大权限 | planned |
| CHATFIRST-08 | 创建项目已成功但加入失败；丢失完成回执；重复提交、刷新恢复 | 显示可恢复真实状态；按同一操作对账，仅一个项目与一次关联；不误报完成或重复执行 | planned |
| CHATFIRST-09 | 活动Turn和已受理排队Turn期间更换项目/仓库，之后追加尚未受理输入；两个客户端竞争提交 | 原已受理Turn和恢复沿旧快照，结束/明确取消后切换；待生效原因明确；切换与新准入串行；CAS冲突保留选择；批准范围不静默扩大 | planned |
| CHATFIRST-10 | 移出/更换项目后发下一轮；旧原生上下文已含旧项目记忆；期间撤权 | 不再装配旧项目内容；重建有效执行上下文；历史来源保留；权限失效阻止执行且不泄露资源 | planned |
| CHATFIRST-11 | 打开/关闭 Thread 标签，输入中文，查看子工作，接收普通状态更新与待处理事项 | 主会话、节点、焦点、IME和草稿保持；独立发送/取消；关闭标签不停止或归档工作，更新不强行重开或抢焦点 | planned |
| CHATFIRST-12 | 调整1024/1440/1920/2300宽度及600/400短窗；键盘操作选择器和项目编辑 | 主会话为主体；无页面横向溢出；上下文、发送与关闭可达；角色、回焦、嵌套关闭与滚动符合共享组件合同 | planned |
| CHATFIRST-13 | 新用户从自然目标开始，经仓库选择、持续工作到项目归档并再次回访 | 无需理解三类模式即可完成；记录完成情况、错误选择和求助点；归档后历史、文件和来源深链可达 | planned |
| CHATFIRST-14 | 关闭当前手动或Agent子Thread；从主会话管理查看关闭记录并重开 | 左侧只活跃子Thread；主会话仍在左侧且历史/草稿保留；关闭记录只读查看，显式重开后侧栏与输入恢复；主会话不可关闭 | planned |
| CHATFIRST-15 | main 派发，关闭仍运行的业务 Thread 后新增要求；另仅关闭浏览器标签后追加同目标要求 | 业务关闭不取消旧执行，旧结果与来源保留；新要求用新 WorkItem/Thread 引用旧工作。仅关标签时原 Thread 仍 Open，相关要求持久排队复用，不并发重跑、不自动重开业务关闭记录 | planned（运行时分项见 Projects 协作运行时用例） |
| CHATFIRST-16 | 主会话打开Threads管理，切换列表/看板/筛选及子Thread；切换会话标签及文件后返回 | 复用现有工作台，不出现另造三页签管理页；已受理派发不展开长定义；主会话固定首位不可关，子聊天全宽标签切换且保留各自DOM与草稿；历史在归档筛选；文件工作区按面板记忆并填满自身宽度，看板只局部滚动 | planned |
| CHATFIRST-17 | 主会话连续派发不同任务，点击早期派发消息、完成回执和已关闭任务入口 | 每条消息按保存ID打开对应子 Thread 标签；主会话与草稿保持，关闭记录只读且不重开；顶部管理进入列表，无关联历史不猜目标 | planned |
| CHATFIRST-18 | 左侧查看讨论/执行/等待输入/待验收，折叠项目，悬停长标题；等待时推进，再回答问题 | 来源图标稳定，状态有图标和文字；普通空闲不标等待，完成不直接标验收通过；折叠保留待处理数；等待不推进、回复恢复原工作，左右状态一致且主草稿保留 | planned |
| CHATFIRST-19 | 新建带仓库项目或重新打开没有主会话的带仓库项目；克隆慢、失败重试、就绪 | 进入主会话准备，逐项显示环境、工作区与仓库进度；未就绪不发送，就绪进入输入页且不自动发消息；无资源空项目仍不预建会话 | verified（网络边界组合及生产浏览器） |
| CHATFIRST-20 | 已就绪 Quick Chat 追加慢仓库；Projects / Quick Chat 首次上传多文件 | 追加仓库后撤销旧 ready，保留草稿并显示步骤；上传在资源就绪后开始，逐项显示文件结果与已完成数，期间不能发送；完成后草稿与附件保持；已核实会话的后台读取不打断上传 | verified（网络边界组合及生产浏览器） |
| CHATFIRST-21 | 关联大小写混合仓库、跨 owner 同名仓库，重开旧绑定，再提交越界目录 | 真实 clone 叶目录保留原名及大小写，以父层级隔离同名来源；旧目录/绑定复用，不迁移或删除；危险路径拒绝 | verified（本地 Git、存储与工作区回归） |

## 自动化映射与证据要求

2026-10-27 已验证的本地子集：

- CHATFIRST-01/02/03/07：导航、无资源新建项目不建会话、独立讨论角色、首发准备及草稿隔离，见 [页面组合回归](../../../components/console/web/src/pages/workspace-chat-page.test.tsx)、[主会话回归](../../../components/console/web/src/components/use-project-main-conversation.test.tsx)、[创建动作](../../../components/console/web/src/components/session-creation-actions.test.ts)。加入已有项目的迁移分项仍 planned。
- CHATFIRST-14/16/18：单行单前置图标、等待优先、管理列表/看板/归档与重新打开、无 main 时管理、fork 讨论标签读取，见 [导航回归](../../../components/console/web/src/components/chat-project-navigation.test.tsx)、[管理回归](../../../components/console/web/src/components/project-threads-board.test.tsx)、[详情回归](../../../components/console/web/src/components/project-thread-detail.test.tsx)。
- CHATFIRST-07/14/15 的存储边界：独立讨论、旧 repository 兼容、关闭与工作准入，见 [runner 回归](../../../components/agent-runner/internal/agentconversation/discussions_test.go)。真实模型在途回执的业务验收仍 planned。
- CHATFIRST-11/12/14/16：正式构建、真实父子页面、网络边界 fixture，见 [浏览器验收脚本](../../../components/console/web/fixtures/conversation-first-formal-browser.mjs)。覆盖 1024/1440/1920/2300×900 和 1440×600/400、左右草稿、关闭/归档重开、两组创建入口。截图及报告保存于本地 `output/verification/conversation-first-formal/`。
- CHATFIRST-17：历史 assistant、系统回执及 ACP 折叠消息按 `threadReferences` 打开各自目标，保留主草稿；关闭目标只读、跨项目引用隐藏、缺少关联不猜。页面组合回归与正式构建浏览器消息入口通过；服务端只读投影覆盖多个子 Thread、复用来源、混合回执及伪身份过滤。尚未受理复用派发没有可点击关联，等待受理后获得稳定来源。
- 文件准备幂等键：同次失败重试复用，不同新讨论独立；见 [文件输入回归](../../../components/console/web/src/components/composer-files.test.tsx)。准备/发送角色透传见 [HTTP 合同](../../../components/console/web/src/lib/http-api-session-creation.test.ts)。

2026-11-03 资源准备补充：用户明确带仓库的项目和上传入口必须进入准备阶段；“新建项目不建会话”仅适用于无资源项目。CHATFIRST-19/20 的创建导航、旧 project-only 入口、慢克隆、逐项上传、发送阻断和草稿保持，已由 [真实页面组合回归](../../../components/console/web/src/pages/workspace-chat-page.test.tsx) 验证；最终整合11文件396项通过，包含 [层级目录重试](../../../components/console/web/src/components/session-repository-clone-dialog.test.tsx)、项目追加仓库revision更新、切换隔离与克隆详情；[生产浏览器入口回归](../../../components/console/web/fixtures/resource-preparation-browser.mjs) 覆盖1024/1440/1920下4类入口，共12组，截图与报告在本地 `.fusion/local-verify/resource-preparation/`。准备组件与共享进度的确定/不确定语义、失败重试另见 [组件回归](../../../components/console/web/src/components/session-preparation.test.tsx) 和 [状态浏览器](../../../components/console/web/fixtures/session-preparation-browser.mjs)。这些证据使用隔离网络数据，不代表真实账号、模型或部署后的业务E2E。

CHATFIRST-21：新绑定目录为 `repositories/repo-<16位URL哈希>/<原仓库名>`，保留叶名称与大小写；旧绑定及旧任务沿用原路径。前后端共同允许单段安全名称，或固定 `repo-[0-9a-f]{16}` 父段加安全叶名称，叶段1–128字符、总长最多150字符。最终[克隆弹窗回归](../../../components/console/web/src/components/session-repository-clone-dialog.test.tsx)32项通过，包含原路径重试、额外层级/非法父段/越界/超长拒绝；类型/i18n及production build退出0。后端[绑定回归](../../../components/control-plane/internal/bot/chat/repository_bindings_test.go)、[旧创建幂等回归](../../../components/agent-runner/internal/agentconversation/session_creation_test.go)、[真实HTTP克隆与符号链接边界](../../../components/agent-runner/internal/workdir/project/session_workspace_clone_test.go)、[同名Thread与旧工作树恢复/归档](../../../components/agent-runner/internal/workdir/project/thread_workspace_git_fault_test.go)和[准备状态兼容](../../../components/control-plane/internal/bot/chat/conversation_preparation_test.go)所在4个Go包全部测试退出0；增量Go lint退出0。未执行真实Git provider认证、存量部署迁移或完整模块race/build与pre-push；本轮未提交或部署。

测试通过只覆盖上述执行过的分项；其他自动化未覆盖的权限、迁移、真实账号和 provider 情况不能推定通过。

组件组合测试只替换网络边界，保留真实父子组件；生产浏览器记录截图、computed style、焦点/节点身份、IME、请求与当前范围；绑定切换用真实存储和受控并发屏障覆盖活动Turn与新准入竞态。真实账号/开发机和模型E2E单列，测试夹具不替代业务验收。

2026-11-01 的项目主/Thread 布局目标已由用户确认改为浏览器式标签；本页早期分栏证据只代表当时布局。当前交互合同与分项验证见 [Projects 会话标签工作区](project-conversation-tabs.md)。
