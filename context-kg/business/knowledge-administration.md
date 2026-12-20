---
type: Product Specification
title: 平台知识库管理
description: 定义全平台知识库统计、文章原文管理和最小 Embedding 服务配置的入口、权限与数据口径。
tags: [knowledge, console, platform, embedding, administration]
status: stable
updated: 2026-11-15
sources:
  - resource: ../../components/console/web/src/pages/knowledge-admin-page.tsx
    title: 正式知识库管理页面
  - resource: ../../components/control-plane/internal/knowledge/platform_admin.go
    title: 平台目录、统计和原文读取
  - resource: ../../api/openapi/paths/platform-knowledge.yaml
    title: 平台知识库 API 合同
---

# 平台知识库管理

## 入口与权限

管理控制台的“知识库管理”分组位于“模型服务”与“组织与集成”之间，入口为 `settings?section=platform-knowledge`。页面提供知识库概览和 Embedding 服务两个页签。MaaS Gateway 保持连接摘要与模型目录同屏，仅管理语言模型；不提供 Voice 或 Embedding 页签。

全平台目录包含个人、工作区和公开范围的活跃知识库，也包含空库。目录、文章、原文及配置均只允许平台 Admin；Operations、Workspace Admin 和普通成员不能借此读取其他成员私有知识。成员工作面的原有授权与共享规则保持独立。

知识库相关可见页面使用业务名称，不展示底层检索实现品牌。

## 数据口径与阅读

概览展示全平台活跃知识库数量、未归档文章数量和文章原文数据大小。文章仅包含 `kind=document`，排除附件；容量按当前保存原文的实际字节统计，文本采用 UTF-8 字节，PDF 等文件采用原始二进制字节，不包含附件、历史版本和检索索引。概览全量统计不随列表筛选或分页改变。

新保存、上传与恢复的文章记录原文字节元数据。升级前未知大小保留为 NULL，通过对象存储 HEAD 验证原文摘要后有界并发回填；零字节与未知大小不同。回填仅作用于相同 revision、对象键和摘要，不修改业务版本与更新时间，不覆盖并发更新。列表统计不下载文章全文。

目录支持名称搜索、所属工作区和范围筛选，以及名称、更新时间、容量和文章数量排序；文章列表支持搜索、排序和分页。单库详情与文章均支持直接深链，返回时保留目录及文章列表的查询上下文。索引状态读取当前发布或待处理版本的真实状态。

文本原文通过控制面的授权接口读取并核对摘要，再作为 Markdown 展示；非文本不冒充可读正文，通过同一管理员权限边界下载原文。浏览器不接触私有对象存储键或存储凭据。读取或统计失败显示错误，不以空目录或零容量代替失败。

## Embedding 服务

外部服务只配置地址、鉴权 Header Key 和 Header Value。鉴权值不回传或保存到浏览器持久存储；原地址和 Header Key 未变时可留空保留已有凭据。地址或 Header Key 改变必须重新填写鉴权值，连接和凭据各自通过 revision 检查避免覆盖他人的保存。

首次接入从服务目录发现唯一模型并实测维度；无法唯一确定、服务不可达或维度不兼容均明确失败，不增加模型和维度表单。已有索引继续保留内部模型身份与维度绑定。内置服务可用时仅展示“内置 Embedding 服务已启用”，不提供外部表单；内置不可用时不能显示假启用。

保存失败保留用户草稿；连接已提交但默认引用更新失败时重新读取最新版本，支持在相同页面重试。切换页面及账号遵守草稿保护和请求生命周期，迟到响应不能覆盖新页面。

## 相关规范

- [Embedding 由平台统一管理](/technical/adr/platform-managed-embedding.md)
- [知识库导入与索引进度可见性](/business/knowledge-index-progress.md)
- [角色化 Console 能力地图](/business/role-aware-console-capability-map.md)
