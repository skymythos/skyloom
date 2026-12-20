# 技术提案

* [基于 GroupChat 共享总线的多 Managed Agent 驻群协作与群定时任务技术方案](group-managed-agent-collaboration-and-schedule-design.md) - 路线已确认、待实施；统一平台级 IM Bot 与多 Managed Agent Bot 在单聊与群聊全景下的信息、资料与四域记忆隔离，定义跨 Bot 物理群归并、`mcp-gateway` 内置可信回源 `skymythos_group_*` 工具解耦、异步防死锁委派、群定时任务调度及三梯队存量代码退役路线。
* [Lark CLI 转独立 lark-mcp Server 与 mcp-gateway 按需启用方案](lark-mcp-gateway-on-demand-design.md) - 草案待评审；汇总独立无状态 `lark-mcp` 服务（纯 Go 进程内直调、零子进程、按 Lark App 权限自适应平铺 Tools）、`mcp-gateway` 前置代理、`control-plane` 与 `runtime` 双镜像移除 `lark-cli`、SEP-2640 按需启用、Lark OAuth 单一事实源、`localconnector` 隧道及多源加密 `FileResolver` 实施路线，尚未编码与验收。
* [Fusion 执行架构与故障恢复设计](execution-reliability-and-scale.md) - 待评审。明确会话归属、调度回执、受管运行准入、工作区发布与查询边界，给出 100 倍目标的分项验收和迁移顺序。
* [Astryx 与 TDesign 前端生成辅助方案调研](astryx-tdesign-integration.md) - 已完成无 Core 最小 integration 联调与四条路线比较；建议不接入 Astryx Core、`init` 代理指引或 `doctor --built`，优先做 Fusion 本地页面上下文查询与内容合同，薄 integration 仅作限时 PoC。
* [Assistant 诊断 Code Mode 与可执行经验学习方案](assistant-diagnostic-code-mode.md) - 路线已确认、开发中；首批已接通 TS/Node.js、诊断 MCP、受权 Task 查询和本地源码采集，完整分页、控制面受理及经验学习/Skill 形成仍待实施。

* [保留 assistant-ui 的生成式 UI 接入方案](assistant-ui-generative-ui.md) - 保留对话原语，定义工具卡、组件目录生成界面及 Go 后端适配边界。
* [Fusion Console TDesign 与 assistant-ui 统一前端技术方案](tdesign-console-migration.md) - 路线已确认、待实施；统一TDesign基础控件，保留assistant-ui，定义生成式UI、主题浮层、分批验收和回滚条件。
* [Sandbox 内层隔离清理实施记录](sandbox-execution-boundary-migration.md) - 记录代码删除、旧开发机升级兼容、验证结果与未部署边界。

* [Fusion Agent Memory 原生虚文件记忆架构（Route A）](fusion-agent-memory.md) - 采用零向量 Go 内嵌引擎与 PostgreSQL fusion_agent_memory schema，统一分层树形记忆与 Base Share 三层隐私隔离。
* [统一记忆管理与编辑生效](unified-memory-management.md) - 个人、员工、项目和角色四类记忆基于原生引擎的统一管理入口、版本冲突检查与召回生效边界。

* [Group Sandbox 管理与个人项目记忆](group-owned-sandbox.md) - Web 收敛为我加入的群、群记忆、关联任务和成员只读查看；IM 工作沿用个人环境，补齐 Projects 项目记忆入口及维护。

* [SkyBot 会话优先与渐进上下文交互](skybot-conversation-first-interaction.md) - 已落地 Projects + Quick Chat、主/子会话与关闭历史；记录尚待实现的智能上下文、原地项目关联及迁移边界。
* [SkyBot 状态变化通知与按需 Pull](skybot-state-notification-pull.md) - 已实现的协议与切换说明：共享SSE、持久版本、查询协调、开发机等待及生产者门槛；部署和真实业务验收另行记录。
* [SkyBot 按需真实浏览器预览](sandbox-desktop-view.md) - 已实现独立人工 Chrome 与 noVNC、SkyBot 入口及固定鉴权代理；记录缓存协调、中文/HTML/下载和本地验证边界，部署另行验收。
* [Agent Service 架构与既有能力衔接](agent-service-architecture-and-integration.md) - 待评审；先定义产品架构（对象模型、九类业务场景、Task 与 Automation 的执行层级、员工节点与 Automation 委派的产品语义），再定义支撑它的技术架构（分层、跨模块共同能力收敛、新增执行类型准入清单、复用门禁）。员工节点与“节点创建 Task”为本期确定能力；事件/定时触发与二级委派是默认关闭的范围开关，不阻塞开工。
