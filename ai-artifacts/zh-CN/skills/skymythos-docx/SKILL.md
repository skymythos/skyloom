---
name: skymythos-docx
version: 1.0.0
description: "每当需要创建、读取、编辑或处理 Word 文档（.docx）或模板（.dotx）时使用本技能，覆盖带目录/标题/页码/页眉的专业排版文档生成、内容抽取与重组、图片插替、查找替换、修订（Tracked Changes）与批注处理，以及将内容输出为报告、备忘录或函件类 .docx 文档。不用于 PDF、表格或谷歌文档。"
license: Apache-2.0 (see LICENSE.txt)
---

> **Fusion 运行环境说明**：本技能基于 `anthropics/skills` 改编（详见 `references/upstream-source.md`），遵循 Apache-2.0 协议。所需工具（`docx` 全局 npm 包、`pandoc`、LibreOffice `soffice`、`pdftoppm`、`zip` 及 `defusedxml`/`lxml`）已预装在 Fusion 运行时镜像中，请使用 `python3` 运行相关脚本。

# DOCX 创建、编辑与分析

`.docx` 本质上是包含 XML 文件的 ZIP 压缩包。按任务场景选择方式：

| 任务 | 做法 |
|---|---|
| **新建文档** | 编写 `docx`（npm）脚本——务必先看下方踩坑清单 |
| **编辑现有文档** | 解包 → 编辑 `word/document.xml` → 重新 `zip`（`docx-js` 不能打开已有文件） |
| **读取内容** | `pandoc -t markdown file.docx` |

> 下方脚本路径均相对于本技能所在目录。

## 使用 `docx-js` 创建文档——关键注意事项

运行环境已预装 `docx`——无需先执行 `npm install`，直接编写脚本并 `require('docx')`（全局包通过 `NODE_PATH` 自动解析）；仅当 `require` 失败时才执行 `npm install docx`。常见易错点：

- **页面尺寸默认为 A4。** 若需 US Letter，设置 `page: { size: { width: 12240, height: 15840 } }`（单位 DXA；1440 = 1 英寸）。
- **横向页面（Landscape）：** 传入竖向尺寸数值并设置 `orientation: PageOrientation.LANDSCAPE`——`docx-js` 会在内部自动对调宽高。
- **表格需要双重宽度声明：** 在表格上设置 `columnWidths`，同时在每个单元格上设置 `width`，两者单位均须为 `WidthType.DXA`（`PERCENTAGE` 在 Google Docs 等阅读器中会破坏布局）。各列宽度之和必须等于表格总宽。
- **表格底纹：** 使用 `ShadingType.CLEAR`，切勿用 `SOLID`（会渲染为纯黑）。
- **列表：** 切勿字面插入 `•`；应配置带 `LevelFormat.BULLET` 的 `numbering` 规则。
- **`ImageRun` 必须显式指定 `type:`**（如 `"png"`、`"jpg"` 等）。
- **`PageBreak` 必须放在 `Paragraph` 内部。**
- **不要在文本中写 `\n`**——换行必须拆成多个 `Paragraph` 元素。
- **标题样式：** 在 `styles.default` 中为你用到的每一级标题都显式配置样式（`title`、`heading1`、`heading2`……），例如：`heading1: { run: { font: "Arial", size: 32, bold: true }, paragraph: { spacing: { before: 240, after: 120 }, keepNext: true } }`。即使设置了文档默认样式，每一级标题也必须各自写明字体、`before`/`after`（哪怕是 `0`）以及 `keepNext`，因为内置样式默认都不带这些属性。
- **目录（TOC）：** 标题必须使用内置 `HeadingLevel.*`；自定义标题样式需要设置 `outlineLevel`，否则不会进入目录。
- **不要用表格模拟水平分割线**——请使用段落底部边框（bottom border）。
- **右对齐/点线引导符（Dot-leader）：** 在 `TextRun` 中使用 `PositionalTab`（`alignment: PositionalTabAlignment.RIGHT`, `leader: PositionalTabLeader.DOT`），不要手工拼 `.` 或空格对齐。

## 渲染与输出校验

生成 `.docx` 后，务必清除目录条目、转 PDF 再转图片检查版面：

```bash
zip -d output.docx '*/' >/dev/null || true   # 移除 ZIP 中的目录条目：部分云端协同编辑服务会拒绝带目录条目的 docx
python3 scripts/office/soffice.py --headless --convert-to pdf output.docx
pdftoppm -jpeg -r 100 output.pdf page
ls page-*.jpg   # 若当前模型支持图片输入，请直接查看生成的页面图片
```

`pdftoppm` 会按总页数位数对页码补零（如 `page-01.jpg`…`page-12.jpg`）。

## 编辑现有文档

老式 `.doc` 二进制文件须先转换格式：`python3 scripts/office/soffice.py --headless --convert-to docx file.doc`。

```bash
python3 -c "import sys,zipfile; zipfile.ZipFile(sys.argv[1]).extractall('unpacked')" doc.docx   # 不要用 unzip，以免外部不可信 docx 中的符号链接被还原
python3 scripts/merge_runs.py unpacked/   # 合并相邻同样式 <w:r> 片段，避免文本被拆碎而搜不到
# 就地编辑 unpacked/word/document.xml —— 切勿格式化或 pretty-print XML
(cd unpacked && rm -f ../out.docx && zip -XrDy ../out.docx .)
python3 scripts/office/validate.py out.docx --original doc.docx   # XSD 校验；可加 --auto-repair 自动修复常见结构问题
# 若做了修订（redlining），加 --author "<你的修订署名>" 检查所有改动均带修订标记
```

Word 常把连续文本切分进多个 `<w:r>` 节点（例如夹杂修订 ID 或拼写检查标记），导致在 XML 中按整词搜索不到。`merge_runs.py` 会合并相邻且格式相同的 run 而不改变内容或渲染；它也支持直接传入 `.docx`（`python3 scripts/merge_runs.py doc.docx -o merged.docx`）。

**修订模式（Tracked Changes）：** 做留痕修订时，请用 `--author "<你的修订署名>"`（同时传 `--original`）校验——它能找出未包裹 `<w:ins>` / `<w:del>` 的漏改文本（接受视角下看不出来但实际破环留痕）。将新增/删除 run 分别包裹在带 `w:id`、`w:author`、`w:date` 属性的 `<w:ins>` / `<w:del>` 中；在 `<w:del>` 内必须使用 `<w:delText>` 而非 `<w:t>`。删除段落标记（`<w:pPr><w:rPr><w:del w:id=".." w:author=".." w:date=".."/></w:rPr></w:pPr>`）表示“把当前段落合并到下一段”——因此彻底删除整段时，除包裹所有 run 为 `<w:del>` 外，还需删除段落标记。且 `<w:del/>` 必须放在 `rPr` 其他子节点之前，XSD 严格校验子节点顺序。

若要输出接受全部修订后的干净副本：`python3 scripts/accept_changes.py in.docx out.docx`。

接受被删除的段落标记时应将该段与下一段合并，从而使所有 run 均被删除的段落彻底消失。Word 会这样处理，但 `accept_changes.py` 与 `pandoc --track-changes=accept` 不总是如此——两者都会留下一个空段落（若是自动编号列表，就会出现多余空项目符号）：

- `pandoc --track-changes=accept` 永远不会合并段落；
- `accept_changes.py`（基于 LibreOffice）通常能正确合并，除非被删段落后面紧跟一个空占位段落。

遇到这两种工具产出的空列表符，请直接核对 XML 中的段落删除标记以确认文档本体是否正常。

## 批注（Comments）

Word 批注涉及六个互相交叉引用的 XML/关系文件，请直接调用辅助脚本。若后续还需编辑 `document.xml`，推荐用已解包目录模式（省一次解压/打包）；否则可直接操作 `.docx`：

```bash
# 对已解包目录执行（推荐，便于紧接着放置锚点标记）
python3 scripts/comment.py unpacked/ "Fees & expenses cap is too low"
python3 scripts/comment.py unpacked/ "Agreed" --parent 0

# 直接对 .docx 执行
python3 scripts/comment.py contract.docx "This cap is too low" -o annotated.docx
```

脚本会自动更新 `comments.xml`、`commentsExtended.xml`、`commentsIds.xml`、`commentsExtensible.xml`、关系文件以及 Content Types 覆盖声明，自动分配批注 ID，并打印应插入 `word/document.xml` 的 `<w:commentRangeStart>`/`<w:commentRangeEnd>`/`<w:commentReference>` 片段——只有把锚点放进正文目标位置，批注才会显示出来。

## 运行依赖

`docx`（全局 npm 已预装，仅当 `require('docx')` 失败时安装） · `pandoc` · LibreOffice（`soffice`，沙箱内请通过 `scripts/office/soffice.py` 调用） · `pdftoppm`（Poppler） · `zip` · `defusedxml`、`lxml`（Python）
