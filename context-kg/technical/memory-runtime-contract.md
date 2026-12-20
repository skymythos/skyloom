---
type: Runtime Contract
title: Fusion Agent Memory 运行合同
description: 规定原生虚文件记忆后端、Base Share 隐私防火墙、人工修订、执行冻结与管理分页边界。
tags: [memory, fusion-agent-memory, postgres]
status: stable
updated: 2026-12-07
---

# Fusion Agent Memory 运行合同

存储决策见 [Agent Memory ADR](/technical/adr/fusion-agent-memory.md)。记忆正文、历史版本链表、L0/L1 分层索引和分词全文索引全部使用控制面 PostgreSQL `fusion_agent_memory` schema。业务域不另存一套可编辑记忆正文；用户画像、项目配置、来源业务记录和实际执行快照仍由原业务域负责。

系统按作用域元组与虚拟路径（L0 摘要 / `index.md` / L2 完整文档）组织记忆，并在控制面入口强制执行 Base Share 三层隐私隔离：用户不能通过 API 越权读取或提升 `personal` / `groupchat` 作用域。项目 Runner 使用用户绑定的内部访问凭据访问控制面 `:8085`；Task Sandbox 消费控制面预冻结并物化到工作区的 `.fusion/memory/` 快照以及 `skymythos memory ls|read|search` 受权只读接口，并经 Outbox 回写贡献。

聊天沉淀与记忆分工明确：Workspace 共享规范、手册与长文档通过知识库工具写入 [Knowledge 保存即发布](/technical/adr/knowledge-save-and-chat-capture.md)，仅限当前个人项目的简短约定使用 `project_memory_remember`，跨项目个人偏好留给个人记忆，同一轮不向三处重复写入相同事实。

手动保存经 fast-write 即刻落库并生成分词索引；自动提取结果先保存为不可召回的 pending，经权限与证据溯源校验后启用。全局运维暂停阻止新自动提取与慢压缩，已完成业务任务不因此改为失败。

人工编辑、历史恢复与开关携带 `expectedRevision` 与乐观锁校验；唯一写入口是控制面。慢压缩使用三段式无锁模式（短事务读取 + PG Advisory Lock -> 释放连接调平台模型 -> 短事务 CAS 提交），不长时间持有数据库锁。执行召回优先结合核心树缓存与多路检索，保存实际选中的条目与版本快照。

界面在“我的 AI”提供个人与员工记忆范围选择；项目菜单提供项目记忆管理；角色配置保留角色范围管理。所有管理与检索接口经受权 Fusion API 触发，存量旧库可通过 `fusion-migrate-agent-memory` 执行策略 B 只读导入。
