---
type: Product Specification
title: Skill Marketplace 产品能力
description: 说明 Skill 的 Git、ZIP、平台文件来源、保存即用与内部 Bundle 物化边界。
tags: [product, marketplace, skill, supply-chain]
status: stable
updated: 2026-11-05
---

# Skill Marketplace 产品能力

## 产品目标

Skill Marketplace 是 Fusion 内的 Skill 来源与文件管理工作台。用户可以从 Git、ZIP 或平台文件工作区创建 Skill，维护动作与两级可见性统一遵循[资源保存与可见性](/business/resource-lifecycle.md)。2026-11-05 起不再向用户提供版本输入、发布、下架或草稿晋升。

## 三种来源

### Git-linked Skill

- Git Repository、Ref 与目录路径是内容权威；平台不向 Git 回写。
- 保留发现、预览、手动或定时同步、内容校验，以及 Discovery Root、Include Paths 和 Exclude Patterns 批量发现。
- 同步成功更新当前可用内容；用户不执行额外发布。
- Git 路径消失保留来源缺失信息与历史运行证据，不删除已有运行快照。

### ZIP 上传

- 上传保留原始 ZIP 摘要作为来源证据。
- 合法 ZIP 导入后成为当前可用的 Skill，可在统一文件工作区继续编辑和保存。
- 上传不是持续外部权威，不提供反向同步。

### Platform-owned Skill

- 平台文件是内容权威；统一保存动作提交文件与可见性，使用 revision CAS 防止静默覆盖。
- 支持 `SKILL.md`、`references/`、`scripts/`、UTF-8 文本、二进制文件和安全自定义目录。
- 编辑中的中间内容可以保留，最终保存必须校验完整 Bundle；校验失败不能反馈为可用资源已保存。

## 内部物化边界

所有来源共享 Skill Bundle Contract。根目录要求 `SKILL.md`，兼容旧 `manifest.yaml`，并可选 `fusion.yaml`。内容 SHA-256、来源快照和审计信息用于内部一致性与执行冻结，不作为用户版本。

Task 使用内部精确快照与摘要，Sandbox 不在运行时重新拉取 Git。资源后续修改或删除不能使既有运行所锁定的 Bundle 丢失。PostgreSQL、Bundle 存储与来源调度继续保留存量数据。

## 权限与凭据

Skill 仅工作区或公开可见；公开 Skill 保留来源工作区和固定作者。公开可见不授予维护权限，具体维护授权由后端校验并与前端一致。平台 Git Token 不回显，不进入浏览器、Task Snapshot、Sandbox 或日志。

## 验收边界

必须覆盖 Git、ZIP、平台文件三种来源，单项或批量失败、CAS、保存后发现与引用、删除后新解析拒绝及历史 Bundle 保留。UI 的隔离接口浏览器验收不能代替真实 Git 凭据或 Sandbox 物化验收；实际通过范围见[任务 Review](/tasks/todo.md)。

历史技术取舍见 [Skill Marketplace 多来源供应链](/technical/adr/skill-marketplace-supply-chain.md)。其中用户发布体验以本页及资源生命周期要求为准，内部快照与存储取舍仍按适用实现核实。
