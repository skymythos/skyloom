---
name: skymythos-xlsx
version: 1.0.0
description: "每当电子表格文件作为主要输入或输出时使用本技能，包括打开、读取、编辑或修复 .xlsx、.xlsm、.xltx、.csv、.tsv（加列、写公式、调格式、作图、清洗脏数据），从零新建工作簿，或在表格格式间转换；适用于交付物本身就是电子表格的任务，不用于 Word、HTML 报告或纯代码脚本。"
license: Apache-2.0 (see LICENSE.txt)
---

> **Fusion 运行环境说明**：本技能基于 `anthropics/skills` 改编（详见 `references/upstream-source.md`），遵循 Apache-2.0 协议。所需工具（`openpyxl`、`pandas`、`markitdown`、`defusedxml`、LibreOffice `soffice`）已预装在 Fusion 运行时镜像中，请直接使用 `python3` 与 `markitdown`。

# XLSX 创建、编辑与分析

| 任务 | 做法 |
|---|---|
| **新建**或**编辑**（含公式/格式） | `openpyxl` —— 务必看下方踩坑清单 |
| **大批量数据**读写 | `pandas`（`read_excel`、`to_excel`） |
| **快速预览**工作表 | `markitdown file.xlsx` —— 按 `## SheetName` 输出，也支持 `.xlsm`（不含单元格坐标，不要据其定位编辑） |
| **读取**模型（公式*及*计算值） | 两次 `load_workbook` —— 见下文踩坑清单 |

> 运行环境已预装 `openpyxl`、`pandas` 与 `markitdown`——无需先 `pip install`，直接编写脚本导入或运行命令；仅当导入失败或命令缺失时再安装缺失包。

> 下方脚本路径均相对于本技能所在目录。

## 所有输出的基础要求

- **专业字体**（如 Arial、Times New Roman），除非用户另有指定。
- **零公式错误。** 只要 `recalc.py` 报告 `errors_found` 就不应交付（下文 `not_computed` 所列情况除外）。若怀疑错误是原表自带，请用 `data_only=True` 读取原文件核对——你引入的公式错误和遗留错误在报错上长得完全一样。
- **必须用公式，禁止写死计算结果。** 应写入 `sheet['B10'] = '=SUM(B2:B9)'`，而不是在 Python 中算出总数后填入数值，确保修改输入后表格会自动重算。
- **严格按用户口径交付。** 工作表名称、列头、指定的公式均不能擅自“优化改写”。
- **显式标注所有假设与硬编码数值**：放在单元格批注或表尾说明列中；有明确来源时标明出处（如 `Source: ...`），数值来自用户输入时如实说明。
- **若创建供他人填写的模板工作簿**：加一小段填表图例说明哪些单元格可编辑，并给出 1 行逼真示例值；若是修改已有文件，**绝不要**擅自添加此类示例行。
- **编辑现有文件时，严格延续原表规范：** 原表约定优先级高于本指南一切规则。先识别既定的输入单元格风格（如特定字体颜色或填充底纹），只修改输入区，保留所有既有公式不被破坏。

## 公式重算（含公式文件的必选步骤）

`openpyxl` 写入公式时**不会附带缓存计算结果**。在重新计算之前，凡读取缓存值的工具（`pandas`、`load_workbook(data_only=True)` 及绝大多数预览器）读出的公式单元格全是 `None`。

```bash
python3 scripts/recalc.py output.xlsx [timeout_seconds]   # 默认 30 秒
```

脚本会在副本上用 LibreOffice 计算公式并将缓存结果写回你的文件，同时输出 JSON：
包含 `status`（`success` | `errors_found`）、`total_formulas`、`total_errors` 以及 `error_summary`（每类错误最多列出 100 个单元格，`locations_truncated` 指示是否截断——请以 `total_errors` 为准）。根据报告修复公式后重新运行。**若返回的 JSON 含 `error` 键而非 `status`，说明根本没有执行重算**，且只有这种情况会返回非零退出码——`errors_found` 本身退出码仍为 0，切勿把进程退出码 0 当成校验通过。

**`recalc.py` 绿灯只证明公式“能算通”，不证明业务逻辑正确。** 多算或漏算一行依然能无错通过。建大表前先写 2–3 个公式并核对结果。

**`not_computed` 列出即使 `success` 也无法由 LibreOffice 求值的公式：** 如 LibreOffice 缺失的函数（`_xlfn.XLOOKUP`、`_xlfn.LET` 等）或跨工作簿链接（`='[1]Returns Analysis'!$B$2`）。这些公式会保留原有状态：`openpyxl` 新建保存后为空，直到 Excel 打开；需要提前看原值时可用 `data_only=True` 读取原件（注意保留公式本身）。若其他有效公式直接或间接引用了 `not_computed` 单元格，重算会报 `#NAME?`，请保留并向用户说明；若使用 `IFERROR(B1,0)` 包裹，LibreOffice 会走回退值，保留的旧缓存值可能过期，需如实提示。若直接修改了工作表 XML，请删掉对应已修改公式单元格的 `<v>` 缓存，避免保留过期旧值且仅被列入 `not_computed`。

## 选用可被校验的兼容公式

LibreOffice 支持的函数少于最新版 Excel，不能重算的公式在 Excel 打开前不会有缓存值：

- **优先使用 Excel 2007 时代通用函数**：`SUMIFS`、`INDEX`、`MATCH`、`IFERROR`、`SUMPRODUCT`（无需前缀）。
- **六个 2007 之后的新函数仅在带 `_xlfn.` 前缀时生效**（因 `openpyxl` 原样写公式文本，Excel UI 隐藏了前缀）：`_xlfn.TEXTJOIN`、`_xlfn.CONCAT`、`_xlfn.IFS`、`_xlfn.SWITCH`、`_xlfn.MAXIFS`、`_xlfn.MINIFS`。不带前缀直接写会报 `#NAME?`。
- **禁止使用 `XLOOKUP`、`XMATCH`、`SORT`、`FILTER`、`UNIQUE`、`SEQUENCE`。** 运行时里的 LibreOffice 不支持求值，且动态数组公式在无 spill 元数据时在支持端也只会填进左上角一格。查找请改用 `INDEX`/`MATCH`，排序、筛选、去重在 Python 中处理后再写入单元格。
- 缺少 `)` 会报 `unbalanced brackets`；参数过少（如 `=ROUND(A1)`）虽能返回值但可能导致 Excel 提示修复。

## openpyxl 常见陷阱

- **完整读取模型需要加载两次**：`data_only=True` 只读缓存值（公式会丢失）；默认模式只读公式字符串（无计算结果）。单次加载无法兼得。
- **以 `data_only=True` 加载后直接保存会摧毁全部公式**：所有公式会被永久替换成字面值。
- **刚用 `openpyxl` 写完的文件，用 `data_only=True` 读全为 `None`**——务必先跑 `scripts/recalc.py`。（结果为 `""` 的公式同样读出 `None`。）
- **合并单元格（Merged cells）：只能给左上角锚点赋值**，同区域其余单元格均为只读 `MergedCell`。
- **处理 `.xlsm` 宏工作簿必须传 `keep_vba=True`** 给 `load_workbook`，否则会丢失宏代码。
- **带空格的工作表名在跨表引用中必须加单引号**：`='Assumptions Inputs'!$B$5`，不加引号求值为 `#VALUE!`。
- **保存外部上传的工作簿会丢失文本框、图形和切片器**：保存前先检查 `xl/drawings/` 中是否含 `<xdr:sp `（注意带空格）以及是否存在 `xl/slicers/`；若存在，提示用户或直接修改工作表 XML。
- **`openpyxl` 不会自动修正损坏格式**：未闭合数字格式引号（`'0.00 "USD'`）、以 `=` 开头的自定义名称、重复或空白的表格表头会被原样写入，导致 Excel 打开报错修复。
- **单元格局部加粗/斜体富文本会被拍平**，除非使用 `load_workbook(rich_text=True)`（此时 `.value` 为 `CellRichText` 而非 `str`）。
- **每个新建公式都要显式设置 `number_format`**（日期、百分比、货币），否则日期会显示成 `45337`、30% 会显示成 `0.3`。
- **每个新建图表都应显式设置**：`chart.roundedCorners = False`、图例及所有标题（`chart.legend`、`chart.title`、`chart.x_axis.title` 等）设为 `.overlay = False`；非饼图/圆环图时显式设置 `chart.x_axis.delete = False` 与 `chart.y_axis.delete = False`，否则 Excel 可能把标题/图例盖到绘图区、加圆角或隐藏坐标轴。
- **使用 `DateAxis` 时，须设置 `chart.y_axis.crossAx = 500`**，否则 Excel 可能提示修复。

## 财务模型默认规范（用户另有约定或沿用原表规则时除外）

- **颜色规范**：蓝色文字（`0,0,255`）表示硬编码输入与假设调节项；黑色表示公式；绿色（`0,128,0`）表示跨工作表链接；红色（`255,0,0`）表示跨文件链接；黄色填充（`255,255,0`）标注关键假设与待用户输入单元格。
- **数值格式**：货币 `$#,##0` 并在表头注明单位（如 `Revenue ($mm)`）；零值显示为 `-`（含百分比，`$#,##0;($#,##0);-`）；负数用括号；百分比 `0.0%` 且以**小数存储**（存 `0.15` 显示 `15.0%`，存 `15` 会显示成 `1500.0%`）；估值倍数 `0.0x`；年份写为文本（`"2024"`，避免显示成 `2,024`）。
- **结构纪律**：每项假设独立建格标注并由公式引用（`=B5*(1+$B$6)`，禁止写成 `=B5*1.05`）；同一行跨期公式保持一致；注意防范分母为零。

## 运行依赖

`openpyxl`、`pandas`、`markitdown`、`defusedxml`（Python 已预装，仅当导入或命令缺失时再安装） · LibreOffice（`soffice`，沙箱环境请通过 `scripts/office/soffice.py` 调用）
