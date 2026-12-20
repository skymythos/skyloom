---
type: Technical Research
title: Knowledge Markdown 富文本编辑器选型
description: 基于官方资料比较可与 React、Tailwind CSS 和 shadcn/ui 搭配的 Markdown 富文本编辑器，并确定 Fusion Knowledge 的首选集成边界。
tags: [knowledge, markdown, rich-text-editor, plate, shadcn]
status: stable
generated: { by: codex, at: 2026-08-28T20:30:00+08:00 }
verified:
  - by: codex
    at: 2026-08-28T20:30:00+08:00
sources:
  - id: plate-markdown
    resource: https://platejs.org/docs/markdown
    title: Plate Markdown 官方文档
  - id: plate-ui
    resource: https://platejs.org/docs/installation/plate-ui
    title: Plate UI 与 shadcn/ui 官方安装文档
  - id: blocknote-formats
    resource: https://www.blocknotejs.org/docs/foundations/supported-formats
    title: BlockNote 格式互操作官方文档
  - id: mdxeditor-diff-source
    resource: https://mdxeditor.dev/editor/docs/diff-source
    title: MDXEditor Diff/source 官方文档
  - id: tiptap-markdown
    resource: https://tiptap.dev/docs/editor/markdown
    title: Tiptap Markdown 官方文档
---

# 结论

Knowledge 应选 **Plate（开源核心 + 复制到项目内的 Plate UI）** 作为首选富文本编辑器，并将现有 Monaco 保留为 Markdown 源码模式；不把编辑器 JSON、HTML 或渲染图作为持久化权威。Plate 是本轮候选中唯一把 shadcn/ui 的 CLI 与“复制代码、由应用拥有并持续修改”的模型直接作为官方集成路径的方案。[Plate UI](https://platejs.org/docs/installation/plate-ui)

首期采用“受支持 Markdown 的语义往返”而不是“任意输入的逐字节回写”：GFM、Mermaid 围栏、LaTex 公式、代码围栏、图片和受控附件引用必须有 parse → edit → serialize 回归集；无法安全解析或未注册的扩展一律在源码模式保留并显示可读降级，不能在所见即所得保存时静默丢失。Plate 官方提供 Markdown ↔ Plate 的双向转换、`remark-gfm`、`remark-math` 和以 MDX 表示自定义元素的往返规则；这足以建立该受控子集，但不是任意 Markdown 方言的字节保真承诺。[Plate Markdown](https://platejs.org/docs/markdown)

**MDXEditor 是强备选**：它原生提供富文本、源码、差异和只读模式，若“版本差异 + Markdown 源码编辑”比 shadcn 外观一致性更优先，可替代 Plate。它没有官方 shadcn/ui 分发路径，工具栏与主题需要适配 Fusion 自己的 Tailwind/Radix 组件；Mermaid、Draw.io 和 Excalidraw 仍需自行实现自定义块。[MDXEditor Diff/source](https://mdxeditor.dev/editor/docs/diff-source)

## 已确认的产品与技术约束

- Console 是 React 19.2、Tailwind CSS 4、Radix primitives 与 Lucide 的 Vite 应用；已依赖 `@monaco-editor/react` / `monaco-editor`，但尚无可复用的富 Markdown 编辑器。见 [Console package.json](../../../components/console/web/package.json)。
- 文档正文是版本化 Markdown；OKF frontmatter、目录、标准链接和附件路径是持久化合同。编辑器内部树、HTML 与 Mermaid/SVG 预览均是派生物。
- 首批能力为 GFM、Mermaid、SVG/PNG/WebP、Draw.io/Excalidraw 附件、数学公式和代码高亮。安全边界禁止任意 HTML、JavaScript 或远程脚本执行。
- Draw.io / Excalidraw 的可编辑源文件必须继续作为版本化附件；预览图只是派生物。没有本轮候选对这两个格式提供可直接采用的官方节点。

## 候选对比

| 候选 | shadcn / Tailwind 贴合度 | Markdown 是权威源的适配度 | 富文本、源码、预览 / 差异 | 首期能力与扩展 | 许可证与生产判断 |
| --- | --- | --- | --- | --- | --- |
| **Plate（首选）** | **最高**。Plate UI 官方通过 shadcn CLI 安装，组件代码复制到应用内；适合直接换成 Fusion 的 Button、Popover、Dialog 和 token。 | **高**。官方双向序列化，支持 remark 插件、GFM、数学和 MDX 自定义元素；需以回归集约束为“语义保真”，不可承诺字节保真。 | 富文本与只读渲染有官方路径；源码 / 版本 diff 需用现有 Monaco 和版本服务自建。 | GFM / `remark-math` / 代码、图片、表格为插件组合；Mermaid 和绘图附件需自定义 Plate element + Markdown 规则。 | MIT；活跃但迭代快，必须锁定版本和 copied UI 的升级基线。 |
| **MDXEditor（强备选）** | 中。React 组件可嵌入 Tailwind 页面，但无官方 shadcn registry；默认 UI / CSS 需要样式适配。 | 高（面向 Markdown / MDX），但图片尺寸会输出 HTML `img`，需明确是否允许该受控扩展。 | **最高**。官方 `diffSourcePlugin` 同时提供富文本、source、diff；可将历史 Markdown 传入只读差异。 | 内建 GFM、CodeMirror 代码编辑、图片拖放上传、前置元数据；Mermaid / 绘图附件需自定义 code block、directive 或 JSX。 | MIT；活跃且可生产评估，但 Lexical/MDX 生态和自定义节点的 Markdown visitors 是维护面。 |
| BlockNote | 低到中。默认集成包与其 UI 体系绑定，虽可自定义 React schema，但不是 shadcn 方案。 | **不合格**。官方明确 Markdown import/export 为 lossy，且建议非丢失存储使用 Block JSON。 | 强 WYSIWYG；有自定义 source-with-preview、Mermaid 与数学块，但不改变其 Markdown lossy 边界。 | 官方 Mermaid、KaTeX、Shiki 代码高亮和图片齐备；可自定义预览块。 | 核心 MPL-2.0，部分 XL 包另有 GPL / 商业条款；许可与 Markdown 存储模型均不适合本目标。 |
| Milkdown | 中低。Markdown-first、插件化 WYSIWYG，可自行用 React/Tailwind 包壳；没有官方 shadcn 集成。 | 中高。CommonMark / GFM preset 是自然起点，但自定义节点、附件、源码模式与版本差异都需自行构建与测试。 | 有 WYSIWYG；源码模式、历史 diff、上传交互没有同级成品。 | CommonMark + GFM preset；数学、Mermaid、附件和 Draw.io/Excalidraw 需组合或自定义插件。 | MIT；活跃。适合团队愿意深度拥有 ProseMirror / remark 层的场景，不是本轮最快落地。 |
| Tiptap | 中。headless React 框架便于用 shadcn 自建 UI，但没有 Plate 一样的官方 shadcn 复制式编辑器层。 | 中。官方 Markdown 扩展可双向转换并支持 custom tokenizer / handler，**但仍标记 Beta**，自定义内容必须补全 parse / render。 | WYSIWYG、readonly 与自定义 NodeView 强；源码和 diff 需自行组合。 | GFM、KaTeX、CodeBlockLowlight、图片及自定义节点可实现；Mermaid / 绘图附件均自建。 | 核心 MIT；部分协作、转换、AI 或 Cloud 能力有独立商业边界，采购前逐包核对。 |

### 逐项证据与限制

- **Plate**：官方说明 `@platejs/markdown` 将 Markdown 与 Plate 内容结构双向转换，支持 `remark-gfm`、`remark-math` 和 MDX 自定义元素；只读显示同样有 `PlateContent readOnly` 路径。[Markdown 文档](https://platejs.org/docs/markdown) Plate UI 直接使用 shadcn CLI，并强调 UI 代码会复制到应用中而不是封装为不可改组件。[Plate UI 文档](https://platejs.org/docs/installation/plate-ui) 自定义绘图块仍需定义 Markdown 规则及节点 renderer，属于本项目工作。
- **MDXEditor**：`diffSourcePlugin` 支持 rich-text/source/diff 三种模式，`readOnly` 与 `readOnlyDiff` 可分别限制阅读历史版本。[Diff/source](https://mdxeditor.dev/editor/docs/diff-source) CodeMirror 插件提供围栏代码编辑、语法高亮、缩进和括号匹配，且支持自定义 code-block editor descriptor。[Code blocks](https://mdxeditor.dev/editor/docs/code-blocks) 图片插件处理本地上传、粘贴和拖放，但调整尺寸时会输出 HTML `img`，这是需要安全策略明确允许或禁用的格式变化。[Images](https://mdxeditor.dev/editor/docs/images)
- **BlockNote**：官方直言 Markdown 转换是 lossy，仅目标 CommonMark + GFM 常见子集，且导出 API 命名为 `blocksToMarkdownLossy()`；因此不应把它的 blocks JSON 与 Markdown 的相互转换放在 Knowledge 的写入主链路。[格式互操作](https://www.blocknotejs.org/docs/foundations/supported-formats) 它的 Mermaid 图块确实能导出为 `mermaid` fenced block，也能作为“源码 + 预览”自定义块的参考实现。[Diagrams](https://www.blocknotejs.org/docs/features/blocks/diagrams)
- **Milkdown**：官方 CommonMark 与 GFM preset 说明了标准 Markdown / GFM 的基础能力，但没有等价的 shadcn、版本 diff 或附件产品层。[CommonMark preset](https://milkdown.dev/docs/api/preset-commonmark) [GFM preset](https://milkdown.dev/docs/api/preset-gfm) 其官方仓库将自己定义为插件驱动的 WYSIWYG Markdown framework；这意味着自由度高，也意味着更多 UI 与持久化契约由 Fusion 维护。[Milkdown repository](https://github.com/Milkdown/milkdown)
- **Tiptap**：Markdown 扩展提供 Markdown ↔ Tiptap JSON 双向转换、GFM 配置与为自定义 extension 定义 parse/render/tokenizer 的机制，但官方显式标记为 Beta 并列出评论、复杂表格等限制。[Markdown introduction](https://tiptap.dev/docs/editor/markdown) [Basic usage](https://tiptap.dev/docs/editor/markdown/getting-started/basic-usage) KaTeX 公式和 code-block highlight 有官方 extension；其余图形能力仍是 NodeView / 自定义 Markdown handler 工作。[Mathematics](https://tiptap.dev/docs/editor/extensions/nodes/mathematics) [Custom Markdown integration](https://tiptap.dev/docs/editor/markdown/guides/integrate-markdown-in-your-extension)

## 推荐集成边界

```text
Markdown + frontmatter + attachment manifest  ← 唯一写入和版本化对象
          │ parse / validate
          ├── Monaco 源码模式 ──> 安全 Markdown 预览（只读）
          └── Plate WYSIWYG ────> Plate transient value
                                      │ serialize / conformance check
                                      └── canonical Markdown（仅支持子集）

Mermaid / KaTeX / code → 受限渲染器或源码降级
Draw.io / Excalidraw → 附件 source + 校验过的引用节点 + 派生预览
```

1. 引入 Plate 的最小 Markdown / 基础节点 / 表格 / 任务列表 / code / image plugin 集，UI 只采用需要的 registry 项并改为本地 shadcn 风格组件；不要直接带入 AI、协作或云端功能。
2. 将原始 Markdown 放在服务端编辑会话与版本中；加载时 parse，富文本变更只在保存前 serialize。保存时执行 allow-list、frontmatter/附件引用校验、parse → serialize → parse 语义回归；失败则阻止富文本保存并引导源码模式处理。
3. 三种表面共用同一 Markdown：写作（Plate）、源码（Monaco）和阅读预览。版本页使用服务端 Markdown diff；首期不依赖富文本 JSON diff。
4. 用 fenced `mermaid` 和 `$…$` / `$$…$$` 保持 Mermaid / 数学源码；在渲染失败、超时或内容被策略拒绝时显示原始围栏，不执行客户端任意 HTML 或脚本。
5. 为 Draw.io / Excalidraw 建立项目受控的附件引用语法与 Plate element，例如只记录 bundle-relative source、预览派生物和 alt/说明；编辑弹窗由对应 SDK 承载，但保存只更新附件与 Markdown 引用。不要把编辑器私有 JSON 内联为正文权威。

## 验收与风险控制

| 门禁 | 通过条件 |
| --- | --- |
| Markdown 往返 | GFM、frontmatter、Mermaid、公式、代码 fence、图片、附件引用和未知扩展的 fixture 全部无静默丢失；可规范化的差异需有明确 snapshot。 |
| 自定义附件 | Draw.io / Excalidraw 的源文件摘要与版本被固定；预览损坏时仍能下载/查看源码引用。 |
| 只读与权限 | `readOnly` 内容不能进入编辑命令；历史 diff 不可修改；服务端继续是版本和访问控制权威。 |
| 安全 | 禁止 HTML/脚本直出；图表、公式、图片 URL、上传 MIME / 大小和附件路径全部经服务端校验。 |
| 升级 | 锁定编辑器和 remark 版本；升级先运行 fixture、Playwright 编辑/源码/预览和渲染失败降级回归，再更新 copied UI。 |

## 维护活跃度与许可快照

以下为 2026-08-28 从各官方 GitHub 仓库 / Releases 读取的快照，不是长期承诺；实际引入时应再次核对锁定版本、许可证文本和依赖树。

| 项目 | 最新公开 release（当日） | 许可结论 |
| --- | --- | --- |
| Plate | [v53.3.9](https://github.com/udecode/plate/releases/tag/v53.3.9) | [MIT](https://github.com/udecode/plate/blob/main/LICENSE) |
| MDXEditor | [v4.2.3](https://github.com/mdx-editor/editor/releases/tag/v4.2.3) | [MIT](https://github.com/mdx-editor/editor/blob/main/LICENSE) |
| BlockNote | [v0.54.0](https://github.com/TypeCellOS/BlockNote/releases/tag/v0.54.0) | 核心 [MPL-2.0](https://github.com/TypeCellOS/BlockNote/blob/main/LICENSE.txt)，XL 包需逐项复核 GPL / 商业条款。 |
| Milkdown | [v7.22.1](https://github.com/Milkdown/milkdown/releases/tag/v7.22.1) | [MIT](https://github.com/Milkdown/milkdown/blob/main/LICENSE) |
| Tiptap | [v3.30.5](https://github.com/ueberdosis/tiptap/releases/tag/v3.30.5) | [MIT core](https://github.com/ueberdosis/tiptap/blob/main/LICENSE)，付费扩展另行评审。 |

## 不选的理由与后续决策

- 不用 BlockNote 做主编辑器：它的 Markdown lossy 边界与 Knowledge 的权威存储合同直接冲突，即使其 Mermaid / 数学体验很完整。
- 暂不直接选 Milkdown / Tiptap：两者不是能力不足，而是需要同时自建 shadcn UI、源码 / diff、附件和 Markdown custom mapping；Tiptap 的官方 Markdown 扩展仍处 Beta。若未来编辑需求转向复杂协作、评论或大量 ProseMirror 自定义行为，可重新评估 Tiptap。
- 需要在实现前确认的唯一产品选择是：是否将“源码 / diff”作为首期必须项。若是，保留 Plate + Monaco；若希望用单个组件尽快完成这三种模式，则在可接受 shadcn 适配成本的前提下采用 MDXEditor。
