---
type: Technical Research
title: Knowledge 富 Markdown 编辑器选型
description: 记录 Plate、Monaco 与 Streamdown 组合及 Markdown 无损持久化边界。
tags: [knowledge, markdown, editor, console]
status: stable
updated: 2026-08-28
sources:
  - id: plate-ui
    resource: https://platejs.org/docs/installation/plate-ui
    title: Plate UI Installation
  - id: plate-markdown
    resource: https://platejs.org/docs/markdown
    title: Plate Markdown
  - id: blocknote-markdown
    resource: https://www.blocknotejs.org/docs/features/export/markdown
    title: BlockNote Markdown Export
  - id: mdxeditor-overview
    resource: https://mdxeditor.dev/editor/docs/overview
    title: MDXEditor Overview
---

# Knowledge 富 Markdown 编辑器选型

## 结论

Console 使用 Plate 构建与现有 shadcn 视觉体系一致的块编辑体验，复用 Monaco 提供 Markdown 源码和历史差异视图，复用 Streamdown 提供只读预览。三者是同一文档工作区的不同视图，不建立三份正文状态。

Markdown 字符串是唯一持久化正文。Plate 节点树只存在于浏览器编辑会话；保存前序列化为 Markdown。若 Frontmatter、Mermaid 或未知 fenced block 不能无损往返，编辑器必须保留原始块并回退到源码模式，禁止静默丢失。

## 选择依据

- Plate 提供可组合的 React/Slate 插件和可复制的 UI 组件，容易收敛到既有 Button、Dialog、Popover 与排版令牌。
- Monaco 已在 Console 内交付，适合源码编辑、版本对比和大文档降级，不增加第二套代码编辑器。
- Streamdown 已用于结果 Markdown 渲染，可继续承担只读共享态和预览；编辑器不重复实现完整渲染管线。
- BlockNote 的 Markdown 导入导出文档明确提示可能有损，不适合作为必须保留扩展块的权威转换层。
- MDXEditor 的 Markdown/MDX 体验完整，但会引入第二套样式与插件体系；当前项目不需要 MDX 运行语义。

## 首期格式合同

- GFM：标题、表格、代码块、任务列表、引用和附件。
- Mermaid：流程图、时序图、状态图、类图、ER 图和架构关系图，正文仍保存 fenced source。
- 数学公式与代码高亮。
- SVG、PNG、WebP 图片；浏览器只通过 Fusion 鉴权端点读取。
- Draw.io、Excalidraw 不属于首期格式，上传时与音视频一样在服务端失败关闭。
- 音频和视频不属于首期格式，服务端失败关闭。

## 相关页面

- [Knowledge 保存与 Agent Memory 边界](/technical/adr/knowledge-save-and-chat-capture.md)
- [SkyMythos Console 前端设计规范](/technical/adr/console-frontend-design-system.md)
