# 测试用例

* [平台全模块端到端验收用例集](e2e-suite/) - 覆盖 Marketplace、Knowledge、Employee、SkyBot/Projects 与 Task/Automations 的登录态全链路验收用例集、前置编排与实测证据。

* [知识库导入进度与正文权限隔离](knowledge-index-progress.md) - 普通成员全库统计、外部消费隔离、索引生效与刷新故障矩阵。

* [资源保存即用与可见性](resource-lifecycle.md) - Employee、Task Flow、Task Node、Skill、MCP 与 Knowledge 的共享编辑与三档删除权限、四种维护动作、两级可见性、CAS/重试与历史运行快照边界。

* [Git 克隆时间预算与取消清理](git-clone-budgets.md) - 四类准备入口的总时限、静默等待不得误杀、外层等待、配置传播和进程目录清理。

* [平台助手委托 Sandbox 原生诊断](sandbox-assistant-diagnostics.md) - 项目、会话、Task 与 Automation 的授权、mTLS、代次、回执和历史证据边界；真实模型与部署 E2E 待验收。

* [企微与钉钉的正式连接认证和退出屏障](im-provider-connection-verification.md) - 待认证候选、真实握手验证时间、旧持有者退出与首条消息受理。
* [IM 群共享收录、覆盖与受理回执](im-provider-group-collection.md) - 五渠道的原作者收录、订阅缺口、压缩快照、消息定位与受理回执隔离；真实租户待验收。

* [SkyBot 消息引用验收](chat-message-reference.md) - 悬浮操作、引用快照、失败恢复、草稿隔离和桌面验收。

* [Projects 会话标签工作区](project-conversation-tabs.md) - 固定主标签、Thread全宽切换、关闭重开、完整草稿及后台运行隔离。

* [SkyBot 草稿焦点与中文组合输入](skybot-composer-focus.md) - 连续输入、原生选区、资源重新准备、并行主/Thread 边界与发送准入。

* [Projects 协调与持续推进运行时](projects-coordination-runtime.md) - 主持续输入六状态、分段来源、专用停止与历史恢复，以及注意力、工作协调和受控原生/浏览器验证边界。

* [自动化通知 OAuth 与原生文本消息](automation-notification-oauth-and-messages.md) - 本人授权、目标绑定、并发续期、撤权、导出裁剪、原生消息与配置页面回归。

* [Group Sandbox 管理与项目记忆](group-owned-sandbox.md) - 群只读资产管理、IM 工作关联、项目记忆隔离/修订/停用与失败恢复；新版原型及生产待验收边界。

* [InBox 跨来源事项与后续跟进](coordination-inbox.md) - 四类来源、原动作、稳定分页、回执归属、引用跟进与桌面工作台验收。

* [SkyBot 会话优先与上下文演进](skybot-conversation-first.md) - 导航与主/子会话已验证子集，以及仓库消歧、原地项目关联、在途切换的后续验收矩阵。
* [Console 状态通知与恢复](console-state-notifications.md) - 状态变化、请求合并、持久版本恢复、权限、正文续传与生产浏览器证据。

* [SkyBot 可观测采集](skybot-observability.md) - PDE 可靠摘要、后台 Run 索引、原生调用追踪、权限与 OTLP 升级投影回归。

* [Projects 协调与持续推进运行时](projects-coordination-runtime.md) - 四类 CLI 的角色与恢复、召回及监督回归。
* [原生 Harness 回归](native-harness-unification.md) - 四种运行时与恢复行为的验证范围。
