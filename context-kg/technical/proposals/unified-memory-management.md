---
type: Product Contract
title: 统一记忆管理与执行来源
description: 说明个人、员工、项目和角色页面的统一入口及记忆生效状态。
tags: [memory, fusion-agent-memory, postgres]
status: stable
updated: 2026-12-07
---

# 统一记忆管理与执行来源

统一采用 [Agent Memory 运行合同](/technical/memory-runtime-contract.md)。个人与员工在“我的 AI”使用范围选择器，项目通过项目菜单进入记忆面板，角色在角色配置中管理其自身记忆。所有管理操作经当前授权的 Fusion API，后端由控制面同进程 `fusion_agent_memory` 引擎服务。

共享正文卡片承载标题、状态、正文、来源和操作；编辑与历史恢复使用版本冲突检查。关闭单条记忆后新检索不再注入；已保存的旧执行快照保持原样。来源链接带所属 Workspace 和业务标识，不把记忆元数据当作授权凭证。

召回页读取当时实际输入，展示选中条目及文本，不用当前记忆倒推历史。员工的保存、执行采用、验证成功和 Skill 发布分别显示；运维页面只显示原生引擎状态（`source: "native"`）与配置开关，不展示自研伪队列计数或模型评分面板。
