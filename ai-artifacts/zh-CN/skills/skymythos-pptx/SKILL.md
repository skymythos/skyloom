---
name: skymythos-pptx
version: 1.0.0
description: "每当任何步骤涉及 .pptx 或 .potx 幻灯片文件（作为输入、输出或两者皆有）时使用本技能，包括创建路演/汇报/演示文稿、解析或提取文本与备注、编辑更新既有 PPT、合并拆分页面、套用母版模板（.potx），以及内容/结构/视觉渲染全链路质检。"
license: Apache-2.0 (see LICENSE.txt)
---

> **Fusion 运行环境说明**：本技能基于 `anthropics/skills` 改编（详见 `references/upstream-source.md`），遵循 Apache-2.0 协议。所需工具（`pptxgenjs` 全局 npm 包、`python-pptx`、`Pillow`、`defusedxml`、`lxml`、LibreOffice `soffice`、`pdftoppm`、`zip`）已预装在 Fusion 运行时镜像中，请使用 `python3` 与 `node` 运行相关脚本。

# PPTX 创建、编辑与分析

`.pptx` 本质上是包含 XML 文件的 ZIP 压缩包。按任务选择做法：

| 任务 | 做法 |
|---|---|
| **新建演示文稿** | 编写 `pptxgenjs` 脚本（见下方踩坑清单），默认按[结构化演示文稿](#结构化演示文稿)生成（除非用户明确只需临时草稿） |
| **编辑已有 PPT 或基于模板制作** | 解包 → 编辑 `ppt/slides/slideN.xml` → 重新打包 |
| **读取内容** | `python3 scripts/slide_text.py deck.pptx`（按 `<!-- Slide number: N -->` 分页导出）；版式缩略图网格：`python3 scripts/thumbnail.py deck.pptx <prefix>` |

## 内置脚本一览

以下路径均相对于本技能所在目录，其余依赖均为标准 Python、`node` 或 shell：

| 脚本 | 作用 |
|---|---|
| `scripts/slide_text.py deck.pptx` | 按 Markdown 提取每页标题、正文、表格、图表数据（散点/气泡图仅系列名）、图片 Alt 文本与演讲者备注；支持 `.potx` |
| `scripts/thumbnail.py deck.pptx [prefix]` | 为每页生成带标签缩略图网格，方便挑选模板版式（仅支持 `.pptx`）。务必传入 `prefix`，默认 `thumbnails` 会覆盖同目录其他文稿网格 |
| `scripts/add_slide.py unpacked/ slide2.xml [--after slideN.xml]` | 复制页面（或 `slideLayoutN.xml`）并自动登记所有包关系；也可直接操作文件并传 `-o out.pptx` |
| `scripts/clean.py unpacked/` | 删除已不再被引用的幻灯片、媒体与 rels 文件；须在 `<p:sldIdLst>` 调整定稿**之后**执行 |
| `scripts/apply_theme.js` | Node 模块：`const { applyTheme } = require("<本技能目录>/scripts/apply_theme.js")`；在 `pres.writeFile()` 之后调用 `await applyTheme("deck.pptx", THEME)` 写入主题色与主题名；也可命令行运行 `node scripts/apply_theme.js deck.pptx theme.json` |
| `scripts/office/validate.py deck.pptx [--original src.pptx]` | 校验 Schema、关系、Content-Type、图表与页面 XML 并提示修复方法；基于模板生成时务必传 `--original` 做基线对比 |
| `scripts/office/soffice.py --headless --convert-to pdf deck.pptx` | 沙箱 LibreOffice 包装器——裸跑 `soffice` 在受限环境可能挂起 |

## 使用 `pptxgenjs` 生成 PPT——关键踩坑清单

运行环境已预装 `pptxgenjs`——无需先执行 `npm install`，直接编写脚本 `require('pptxgenjs')`（仅当 `require` 失败时才安装）：

- **添加幻灯片前先设置 `pres.layout`。** 默认画布为 `LAYOUT_16x9`（`10" × 5.625"`），不是 `13.3"` 宽（`LAYOUT_WIDE` 为 `13.3" × 7.5"`）。超出画布坐标不会被自动裁剪，而是直接看不见。
- **十六进制颜色禁止加 `#`，禁止写 8 位带透明通道值：** 必须写 `color: "FF0000"`；写成 `"#FF0000"` 或 `"00000020"` 会**损坏文件**。透明度请用填充/图片的 `transparency: 0-100`，阴影用 `opacity: 0.0-1.0`——两者不能混用。
- **`pptxgenjs` 会就地修改配置对象**（首次使用即转成 EMU 单位），**切勿**在两次 `add*` 调用间复用同一个 `shadow` 或选项对象，每次必须新建对象。
- **阴影 `offset` 必须 `>= 0`**，负值会损坏文件；需要向上投射阴影请使用 `angle: 270` 配正值 `offset`。
- **`letterSpacing` 会被静默忽略**，正确属性名是 `charSpacing`。
- **列表项**：为每项传 `bullet: true`，不要直接写 `•`（会出现双重圆点）。数组除最后一项外均须设 `breakLine: true`。项目符号段落间距用 `paraSpaceAfter`，不要用 `lineSpacing`。
- **每个输出文件新建一次 `new pptxgen()`**——不要跨文件复用实例。
- **`rectRadius` 只对 `ROUNDED_RECTANGLE` 生效**，对 `RECTANGLE` 无效。
- **不支持原生渐变填充**——需要渐变背景时请改用渐变背景图。
- **所有不绑定 `placeholder` 的 `addText` 都应加 `isTextBox: true`**（无视觉变化，但可避免屏幕阅读器把文本框读成“图形”）。
- **文本框自带内边距**：需要与同 `x` 坐标的图形、线条或图标严格对齐时设 `margin: 0`。
- **演讲者备注用 `slide.addNotes("...")`**（每页一次纯文本），不要把备注塞进幻灯片正文框。
- **图表优先用原生 `addChart()`**（组合图传入 `{type, data, options}` 数组）；缺失的趋势线、误差棒等可自行计算附加序列或后处理 OOXML，仅 PowerPoint 无原生图表的类型（如桑基图、网络图、弦图）才以图片插入。
- **裸图表极其简陋**：务必配置 `showTitle` + `title`、`showValue: true` + `dataLabelPosition`、`chartColors: [...]`，并弱化网格与坐标轴线（单序列可设 `showLegend: false`）。
- **堆叠柱状/条形图上 `dataLabelPosition` 只能取 `ctr`、`inEnd` 或 `inBase`**；写 `outEnd` 会**损坏文件**。
- **组合图使用次坐标轴（`secondaryValAxis`/`secondaryCatAxis`）时，必须在图表 options 中同时声明包含两个条目的 `valAxes` 和 `catAxes`**，缺任一项都会导致 PowerPoint 丢弃图表并报文件损坏。
- **生成后立刻运行 `python3 scripts/office/validate.py deck.pptx`**：从脚本生成器里修掉报错，不要手改打包后的 XML。
- **禁止重排 `<p:presentation>` 的子节点顺序**（尤其是 `<p:sldIdLst>` 与 `<p:notesMasterIdLst>`），否则 PPT 将无法打开。
- **`defineSlideMaster()` 实际创建的是版式（`slideLayoutN.xml`）而非母版。**
- **`pres.company` 与 `defineSlideMaster()` 的 `title` 不会被自动 XML 转义**：出现 `&`（如 `"A & B"`）须写成 `&amp;`（`masterName` 同步写 `&amp;`），否则 `validate.py` 失败。

### 结构化演示文稿

除非用户只要一次性极简草稿，否则请基于主题、版式、占位符与分节来构建，便于整体换肤和后期编辑：

1. **主题先行**：定义 `const THEME = { name, headFontFace, bodyFontFace, colors: { dk1, lt1, dk2, lt2, accent1 … accent6, hlink, folHlink } }`；`pres.theme` 只配置标题和正文字体，其余地方尽量不写死字体（图表文本若需要可设 `*FontFace` 为 `"+mn-lt"` 主题正文字体或 `"+mj-lt"` 主题标题字体）。
2. **颜色一律用 `const C = pres.SchemeColor`**，例外：网格线 `valGridLine.color`/`catGridLine.color`、`shadow.color`、单序列 `invertedColors` 或多组 `chartColors` 仅支持 Hex，请从 `THEME` 取 Hex。
3. **分节（Sections）**：每节首张幻灯片前调用 `pres.addSection({ title })`，每张 `addSlide` 传对应 `sectionTitle`（自动分页表格的续页需通过 `slide.newAutoPagedSlides` 补全标题/续页信息）。
4. **每种页型一个版式**（`defineSlideMaster()`）：封面、分节页、仅标题内容页、图表+解读、表格等；占位符须指定位置、尺寸、字重与颜色（图表/图片/表格占位符也需颜色）；页脚/Logo/页码放在版式中。
5. **按名称填充占位符**：`addSlide({ masterName, sectionTitle })` 后用 `addText("...", { placeholder: "title" })`；注意 `addImage({ placeholder })` 需补 `w`/`h`，`addTable({ placeholder })` 需补 `w`，自动分页表格还应传 `x`、`y`、`autoPageSlideStartY` 并预留底部 `margin` 避开页脚。
6. **在 `pres.writeFile({ fileName: "deck.pptx" })` 之后执行 `await applyTheme("deck.pptx", THEME)`** 把真实主题色写入 PPTX 包内。

## 编辑现有文稿与模板

先用 `python3 scripts/thumbnail.py template.pptx template-thumbs`（务必传第二个参数避免覆盖 `thumbnails`）和 `python3 scripts/slide_text.py template.pptx` 看清母版版式与内容占位（`.potx` 先复制为 `.pptx` 再出缩略图）。

```bash
python3 -c "import sys,zipfile; zipfile.ZipFile(sys.argv[1]).extractall('unpacked')" deck.pptx
python3 scripts/add_slide.py unpacked/ slide2.xml --after slide2.xml
# 如需重排或删除页，修改 ppt/presentation.xml 中的 <p:sldIdLst>
python3 scripts/clean.py unpacked/
# 编辑 ppt/slides/slideN.xml 内容
(cd unpacked && rm -f ../out.pptx && zip -XrDy ../out.pptx .)
python3 scripts/office/validate.py out.pptx --original deck.pptx
```

- **先做完所有结构调整（加页、删页、调顺序），再改每页内容**；禁止手工拷贝 slide XML 文件，请统一用 `add_slide.py`（直接传 `.pptx` 时务必带 `-o out.pptx`，否则会原地覆写原文件）。
- **使用 `python-pptx` 的局限**：无法直接复制页面，向 `text_frame.text` 赋值会丢失富文本格式（应改 `run.text`），也无法读取模板中常见的 SVG/EMF 图片。
- 老式 `.ppt` 须先运行 `python3 scripts/office/soffice.py --headless --convert-to pptx file.ppt`；`.potx` 打包时保持 `.potx` 扩展名。
- 若脚本改写 OOXML，须使用 `defusedxml.minidom`（避免 `ElementTree` 重写命名空间前缀损坏文件）。
- 模板槽位多于实际项（如 4 人卡片只有 3 人）时，连同图形与文本框整组删除第 4 项；每条列表项单独一个 `<a:p>`；带前导/尾随空格的 `<a:t>` 需加 `xml:space="preserve"`。

## 内容组织与视觉设计原则

- **一页一核心结论**：常用金字塔结构（主结论前置 → 摘要导航 → 分节论证 → 结论与行动项）；现场演示页精简留白（约 1.5–2 分钟/页），纯阅读材料可适度提高信息密度并配合图表与表格。
- **配图/视觉载体先行**：避免通篇只有大白底和项目符号；每页至少搭配图表、数据大字卡、对比栏、时间线/流程图或结构化卡片。
- **配色克制且有区分度**：1 个主色占 60–70% 视觉权重，辅以 1–2 个辅助色和 1 个强调色；标题页/结论页与内容页可采用深浅对比（"三明治"结构）。
- **字号与安全字体**：
  - Office 安全字体（LibreOffice 预览宽度最接近 PowerPoint，适合正文与精准排版）：**Arial、Calibri、Cambria、Times New Roman、Courier New、Bookman Old Style、Century Schoolbook**（或中文环境下结合目标系统字体并留 ~10% 宽度余量）。切勿默认使用 **Aptos**。
  - 推荐字号：页标题 `36-44pt` 加粗 · 小节标题 `20-24pt` 加粗 · 正文 `14-16pt` · 说明标注 `10-12pt` 弱化色。
  - 边距不少于 `0.5"`，内容块间距 `0.3-0.5"`。
- **常见大忌（Avoid）**：不要页页同一版式；页标题不加句号、同页型标题位置/字号不要飘移；不要居中对齐正文段落；**绝对不要在标题下加装饰横线，也不要在卡片/页边贴“装饰色条/竖边条”**；不要默认使用米黄/奶油底色；文字溢出框体时缩减文字、放大容器或分页，正文不要跌破 14pt / 标注不要跌破 10pt。

## 质量验收（必做）

### 1. 内容检查
```bash
python3 scripts/slide_text.py output.pptx
# 使用模板时检查是否残留占位符：
python3 scripts/slide_text.py output.pptx | grep -iE "\bx{3,}\b|lorem|ipsum|\bTODO|\[insert|this.*(page|slide).*layout"
```

### 2. 文件结构检查
```bash
python3 scripts/office/validate.py output.pptx                      # 从零新建
python3 scripts/office/validate.py output.pptx --original src.pptx  # 基于模板（务必加 --original）
```

### 3. 转图并逐页视觉检查
```bash
python3 scripts/office/soffice.py --headless --convert-to pdf output.pptx
rm -f slide-*.jpg
pdftoppm -jpeg -r 150 output.pdf slide
ls -1 "$PWD"/slide-*.jpg
```

逐页检查是否存在：文字截断/溢出、元素重叠、页脚撞车、间距失衡、低对比度文字/图标、被撑成两行的标题遮挡模板装饰线、单词或数字+单位被硬拆两行（如 `26` 与 `M` 分行）以及残留占位符。修复问题后，必须**先重新转 PDF 再重新 `pdftoppm` 出图**才能复查效果。

## 运行依赖

`pptxgenjs`（全局 npm 已预装，仅当 `require('pptxgenjs')` 失败时安装） · `python-pptx`、`Pillow`、`defusedxml`、`lxml`（Python 已预装） · LibreOffice（`soffice`，沙箱内通过 `scripts/office/soffice.py` 调用） · `pdftoppm`（Poppler） · `zip`
