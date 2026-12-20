---
name: skymythos-pdf
version: 1.0.0
description: "每当需要处理 PDF 文件（.pdf）时使用本技能，包括读取与提取文本或表格、合并与拆分多份 PDF、旋转页面、添加水印、生成新 PDF、填写 PDF 表单、加密/解密、提取内嵌图片，以及对扫描版 PDF 执行 OCR 或转图识别。凡涉及 .pdf 文件的读取、修改或生成均适用。"
license: Apache-2.0 (see LICENSE.txt)
---

> **Fusion 运行环境说明**：本技能基于 `anthropics/skills` 改编（详见 `references/upstream-source.md`），遵循 Apache-2.0 协议。所需工具（`poppler-utils`、`qpdf`、`tesseract-ocr`、`tesseract-ocr-chi-sim` 及 `pypdf`、`pdfplumber`、`reportlab`、`pypdfium2`、`pdf2image`、`pytesseract`）已预装在 Fusion 运行时镜像中，请直接使用 `python3` 与系统命令。

# PDF 处理指南

## 概览

本指南介绍基于 Python 库与命令行工具的常见 PDF 处理操作。高级特性、JavaScript 库与更多示例请参阅 `REFERENCE.md`；如果需要填写 PDF 表单，请先阅读 `FORMS.md` 并严格按其说明操作。

## 快速上手

```python
from pypdf import PdfReader, PdfWriter

# 读取 PDF
reader = PdfReader("document.pdf")
print(f"Pages: {len(reader.pages)}")

# 提取文本
text = ""
for page in reader.pages:
    text += page.extract_text()
```

## Python 库用法

### pypdf — 基础操作

#### 合并 PDF
```python
from pypdf import PdfWriter, PdfReader

writer = PdfWriter()
for pdf_file in ["doc1.pdf", "doc2.pdf", "doc3.pdf"]:
    reader = PdfReader(pdf_file)
    for page in reader.pages:
        writer.add_page(page)

with open("merged.pdf", "wb") as output:
    writer.write(output)
```

#### 拆分 PDF
```python
reader = PdfReader("input.pdf")
for i, page in enumerate(reader.pages):
    writer = PdfWriter()
    writer.add_page(page)
    with open(f"page_{i+1}.pdf", "wb") as output:
        writer.write(output)
```

#### 提取元数据
```python
reader = PdfReader("document.pdf")
meta = reader.metadata
print(f"Title: {meta.title}")
print(f"Author: {meta.author}")
print(f"Subject: {meta.subject}")
print(f"Creator: {meta.creator}")
```

#### 旋转页面
```python
reader = PdfReader("input.pdf")
writer = PdfWriter()

page = reader.pages[0]
page.rotate(90)  # 顺时针旋转 90 度
writer.add_page(page)

with open("rotated.pdf", "wb") as output:
    writer.write(output)
```

### pdfplumber — 文本与表格提取

#### 按版面提取文本
```python
import pdfplumber

with pdfplumber.open("document.pdf") as pdf:
    for page in pdf.pages:
        text = page.extract_text()
        print(text)
```

#### 提取表格
```python
with pdfplumber.open("document.pdf") as pdf:
    for i, page in enumerate(pdf.pages):
        tables = page.extract_tables()
        for j, table in enumerate(tables):
            print(f"Table {j+1} on page {i+1}:")
            for row in table:
                print(row)
```

#### 批量提取表格并导出 Excel
```python
import pandas as pd

with pdfplumber.open("document.pdf") as pdf:
    all_tables = []
    for page in pdf.pages:
        tables = page.extract_tables()
        for table in tables:
            if table:  # 跳过空表格
                df = pd.DataFrame(table[1:], columns=table[0])
                all_tables.append(df)

# 合并所有表格
if all_tables:
    combined_df = pd.concat(all_tables, ignore_index=True)
    combined_df.to_excel("extracted_tables.xlsx", index=False)
```

### reportlab — 生成 PDF

#### 创建基础 PDF
```python
from reportlab.lib.pagesizes import letter
from reportlab.pdfgen import canvas

c = canvas.Canvas("hello.pdf", pagesize=letter)
width, height = letter

# 添加文本
c.drawString(100, height - 100, "Hello World!")
c.drawString(100, height - 120, "This is a PDF created with reportlab")

# 添加线条
c.line(100, height - 140, 400, height - 140)

# 保存
c.save()
```

#### 创建多页 PDF
```python
from reportlab.lib.pagesizes import letter
from reportlab.platypus import SimpleDocTemplate, Paragraph, Spacer, PageBreak
from reportlab.lib.styles import getSampleStyleSheet

doc = SimpleDocTemplate("report.pdf", pagesize=letter)
styles = getSampleStyleSheet()
story = []

# 添加内容
title = Paragraph("Report Title", styles['Title'])
story.append(title)
story.append(Spacer(1, 12))

body = Paragraph("This is the body of the report. " * 20, styles['Normal'])
story.append(body)
story.append(PageBreak())

# 第 2 页
story.append(Paragraph("Page 2", styles['Heading1']))
story.append(Paragraph("Content for page 2", styles['Normal']))

# 生成 PDF
doc.build(story)
```

#### 上标与下标

**重要**：切勿在 ReportLab PDF 中直接使用 Unicode 下标/上标字符（`₀₁₂₃₄₅₆₇₈₉`、`⁰¹²³⁴⁵⁶⁷⁸⁹`）。内置字体不包含这些字形，会渲染成实心黑块。

请在 `Paragraph` 中使用 ReportLab 的 XML 标记标签：
```python
from reportlab.platypus import Paragraph
from reportlab.lib.styles import getSampleStyleSheet

styles = getSampleStyleSheet()

# 下标：使用 <sub> 标签
chemical = Paragraph("H<sub>2</sub>O", styles['Normal'])

# 上标：使用 <super> 标签
squared = Paragraph("x<super>2</super> + y<super>2</super>", styles['Normal'])
```

对于通过 Canvas 直接绘制的文本（非 `Paragraph` 对象），请手动调整字号与垂直位置，而不要使用 Unicode 上下标字符。

## 命令行工具

### pdftotext（poppler-utils）
```bash
# 提取纯文本
pdftotext input.pdf output.txt

# 保留版面布局提取
pdftotext -layout input.pdf output.txt

# 提取指定页范围
pdftotext -f 1 -l 5 input.pdf output.txt  # 第 1-5 页
```

### qpdf
```bash
# 合并 PDF
qpdf --empty --pages file1.pdf file2.pdf -- merged.pdf

# 拆分页面
qpdf input.pdf --pages . 1-5 -- pages1-5.pdf
qpdf input.pdf --pages . 6-10 -- pages6-10.pdf

# 旋转页面
qpdf input.pdf output.pdf --rotate=+90:1  # 第 1 页顺时针旋转 90 度

# 移除密码保护
qpdf --password=mypassword --decrypt encrypted.pdf decrypted.pdf
```

### pdftk（若环境可用）
```bash
# 合并
pdftk file1.pdf file2.pdf cat output merged.pdf

# 拆分为单页
pdftk input.pdf burst

# 旋转
pdftk input.pdf rotate 1east output rotated.pdf
```

## 常见任务

### 识别扫描版 PDF 文本（OCR / 视觉转图）
```python
import pytesseract
from pdf2image import convert_from_path

# 将 PDF 转为图片
images = convert_from_path('scanned.pdf')

# 逐页 OCR（中文可传入 lang='chi_sim+eng'）
text = ""
for i, image in enumerate(images):
    text += f"Page {i+1}:\n"
    text += pytesseract.image_to_string(image)
    text += "\n\n"

print(text)
```

> 若涉及复杂表格、图表或排版细节，也可以运行本技能目录中的 `python3 scripts/convert_pdf_to_images.py` 或 `pdftoppm -png -r 150 input.pdf page` 将页面转为图片后，配合具备视觉输入能力的模型直接查看图片。

### 添加水印
```python
from pypdf import PdfReader, PdfWriter

# 加载水印页
watermark = PdfReader("watermark.pdf").pages[0]

# 应用到所有页面
reader = PdfReader("document.pdf")
writer = PdfWriter()

for page in reader.pages:
    page.merge_page(watermark)
    writer.add_page(page)

with open("watermarked.pdf", "wb") as output:
    writer.write(output)
```

### 提取内嵌图片
```bash
# 使用 pdfimages（poppler-utils）
pdfimages -j input.pdf output_prefix

# 将输出为 output_prefix-000.jpg、output_prefix-001.jpg 等文件
```

### 密码保护
```python
from pypdf import PdfReader, PdfWriter

reader = PdfReader("input.pdf")
writer = PdfWriter()

for page in reader.pages:
    writer.add_page(page)

# 设置用户密码与所有者密码
writer.encrypt("userpassword", "ownerpassword")

with open("encrypted.pdf", "wb") as output:
    writer.write(output)
```

## 快速参考

| 任务 | 推荐工具 | 命令/代码示例 |
|------|----------|--------------|
| 合并 PDF | `pypdf` | `writer.add_page(page)` |
| 拆分 PDF | `pypdf` | 按页写入独立文件 |
| 提取文本 | `pdfplumber` | `page.extract_text()` |
| 提取表格 | `pdfplumber` | `page.extract_tables()` |
| 生成 PDF | `reportlab` | Canvas 或 Platypus |
| 命令行合并 | `qpdf` | `qpdf --empty --pages ...` |
| 扫描件 OCR | `pytesseract` | 先用 `convert_from_path` 转图 |
| 填写表单 | `pdf-lib` 或 `pypdf` | 见 `FORMS.md` |

## 延伸阅读

- `pypdfium2` 高级用法请参阅 `REFERENCE.md`
- JavaScript 库（`pdf-lib` 等）请参阅 `REFERENCE.md`
- 填写 PDF 表单请严格遵循 `FORMS.md`
- 常见故障排查请参阅 `REFERENCE.md`
