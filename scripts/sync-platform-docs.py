#!/usr/bin/env python3
"""Sync and sanitize SkyMythos user documentation from fusion-website into builtin System Skill assets."""

from __future__ import annotations

import argparse
from dataclasses import dataclass
import difflib
import json
from pathlib import Path
import re
import subprocess
import sys
import textwrap


REPOSITORY_ROOT = Path(__file__).resolve().parent.parent
DEFAULT_SOURCE = REPOSITORY_ROOT.parent / "skymythos-website" / "content" / "docs"
DEFAULT_OUTPUT = REPOSITORY_ROOT / "libraries" / "harness" / "systemskills" / "platform-docs"
PUBLIC_DOCS_ORIGIN = "https://skymythos.ai"
SKILL_NAME = "skymythos-platform-docs"
SKILL_ID = "builtin:skymythos-platform-docs"
MAX_SKILL_MD_RUNES = 15500

FENCE_RE = re.compile(r"^\s*(```+|~~~+)")
HEADING_ANCHOR_RE = re.compile(r"^(#{1,6}\s+.+?)\s+\[#[A-Za-z0-9_.:-]+\]\s*$")
ATTR_RE = re.compile(r'(\w+)\s*=\s*"([^"]*)"')
LINK_RE = re.compile(r"\[([^\]]+)\]\((/(?:(?:zh|en)/)?docs(?:/[^)\s]*)?)\)")
DIAGRAM_TAG_RE = re.compile(r"<([A-Z][A-Za-z0-9]*Diagram)\b[^>]*/>")
ANNOTATION_RE = re.compile(
    r'\{\s*step:\s*"([^"]*)"\s*,\s*title:\s*"([^"]*)"\s*,\s*description:\s*"([^"]*)"\s*,?\s*\}'
)


@dataclass(frozen=True)
class DocEntry:
    lang: str
    group_title: str
    slug: str
    rel_path: str
    title: str
    description: str
    markdown: str


def strip_group_parens(rel_parts: tuple[str, ...]) -> tuple[str, ...]:
    cleaned = []
    for part in rel_parts:
        if part.startswith("(") and part.endswith(")") and len(part) > 2:
            cleaned.append(part[1:-1])
        else:
            cleaned.append(part)
    return tuple(cleaned)


def output_rel_path(lang: str, rel_mdx: Path) -> str:
    parts = list(strip_group_parens(rel_mdx.parts))
    parts[-1] = Path(parts[-1]).with_suffix(".md").name
    return "/".join([lang] + parts)


def fumadocs_slug(lang: str, rel_mdx: Path) -> str:
    segments = [
        part
        for part in rel_mdx.with_suffix("").parts
        if not (part.startswith("(") and part.endswith(")"))
    ]
    if segments and segments[-1] == "index":
        segments = segments[:-1]
    prefix = "/zh/docs" if lang == "zh" else "/docs"
    if not segments:
        return prefix
    return f"{prefix}/" + "/".join(segments)


def public_doc_url(lang: str, rel_mdx: Path) -> str:
    slug = fumadocs_slug(lang, rel_mdx)
    return f"{PUBLIC_DOCS_ORIGIN}{slug}/"


def resolve_lang_docs_dir(source_dir: Path, lang: str) -> Path:
    lang_dir = source_dir / lang
    harness_dir = lang_dir / "(harness)"
    return harness_dir if harness_dir.is_dir() else lang_dir


def parse_frontmatter(text: str, path: Path) -> tuple[str, str, str]:
    lines = text.splitlines()
    if not lines or lines[0].strip() != "---":
        raise ValueError(f"{path}: missing YAML frontmatter")
    end_idx = -1
    for idx in range(1, len(lines)):
        if lines[idx].strip() == "---":
            end_idx = idx
            break
    if end_idx < 0:
        raise ValueError(f"{path}: unterminated YAML frontmatter")
    title = ""
    description = ""
    for line in lines[1:end_idx]:
        if line.startswith("title:"):
            title = line.split(":", 1)[1].strip().strip('"').strip("'")
        elif line.startswith("description:"):
            description = line.split(":", 1)[1].strip().strip('"').strip("'")
    body = "\n".join(lines[end_idx + 1 :]).lstrip("\n")
    return title, description, body


def collect_ordered_docs(lang_dir: Path, lang: str) -> list[tuple[Path, str]]:
    """Collect .mdx files in meta.json order, appending any unlisted files sorted."""
    collected: list[tuple[Path, str]] = []
    seen: set[Path] = set()

    def walk_dir(directory: Path, group_title: str) -> None:
        meta_path = directory / "meta.json"
        current_title = group_title
        pages: list[str] = []
        if meta_path.is_file():
            meta = json.loads(meta_path.read_text(encoding="utf-8"))
            if isinstance(meta.get("title"), str) and meta["title"].strip():
                current_title = meta["title"].strip()
            pages = [p for p in meta.get("pages", []) if isinstance(p, str)]
        for item in pages:
            if item.startswith("---"):
                continue
            target_mdx = directory / f"{item}.mdx"
            target_dir = directory / item
            if target_mdx.is_file():
                rel = target_mdx.relative_to(lang_dir)
                if rel not in seen:
                    seen.add(rel)
                    collected.append((rel, current_title))
            elif target_dir.is_dir():
                walk_dir(target_dir, current_title)
        for leftover in sorted(directory.iterdir()):
            if leftover.is_dir():
                walk_dir(leftover, current_title)
            elif leftover.is_file() and leftover.suffix == ".mdx":
                rel = leftover.relative_to(lang_dir)
                if rel not in seen:
                    seen.add(rel)
                    collected.append((rel, current_title))

    walk_dir(lang_dir, "Docs" if lang == "en" else "产品文档")
    return collected


def parse_attrs(tag_text: str) -> dict[str, str]:
    return {m.group(1): m.group(2) for m in ATTR_RE.finditer(tag_text)}


def format_doc_screenshot(block: str, lang: str) -> list[str]:
    attrs = parse_attrs(block)
    caption = attrs.get("caption") or attrs.get("alt") or ""
    annotations = ANNOTATION_RE.findall(block)
    out: list[str] = []
    label = "Screenshot" if lang == "en" else "界面说明"
    if caption:
        out.append(f"> **{label}**：{caption}" if lang == "zh" else f"> **{label}**: {caption}")
    for step, title, desc in annotations:
        line = f"> - {step}. **{title}**：{desc}" if lang == "zh" else f"> - {step}. **{title}**: {desc}"
        out.append(line)
    if out:
        out.append("")
    return out


def format_card(attrs: dict[str, str], inner_lines: list[str], slug_map: dict[str, str]) -> list[str]:
    title = attrs.get("title", "").strip()
    href = attrs.get("href", "").strip()
    desc = attrs.get("description", "").strip()
    if not desc and inner_lines:
        desc = " ".join(line.strip() for line in inner_lines if line.strip())
    target = slug_map.get(href.split("#", 1)[0], href)
    parts = [f"- **{title}**" if title else "-"]
    if target:
        parts.append(f"(`{target}`)")
    if desc:
        parts.append(f"— {desc}")
    return [" ".join(parts)]


def collect_multiline_tag(lines: list[str], start: int) -> tuple[str, int]:
    chunks = [lines[start]]
    idx = start
    while idx + 1 < len(lines):
        joined = "\n".join(chunks)
        if "/>" in lines[idx] or (
            ">" in lines[idx]
            and not lines[idx].rstrip().endswith(",")
            and joined.count("{") == joined.count("}")
            and joined.count("[") == joined.count("]")
        ):
            break
        idx += 1
        chunks.append(lines[idx])
    return "\n".join(chunks), idx


def dedent_block(lines: list[str]) -> list[str]:
    joined = "\n".join(lines)
    return textwrap.dedent(joined).splitlines()


def sanitize_platform_copy(text: str, lang: str) -> str:
    if not text:
        return text
    url_segments = re.split(r"(\]\([^)]*\))", text)
    for idx in range(0, len(url_segments), 2):
        url_segments[idx] = url_segments[idx].replace("Fusion Resume", "定向恢复" if lang == "zh" else "Targeted Resume")
    text = "".join(url_segments)
    segments = re.split(r"(`[^`]*`|\]\([^)]*\))", text)
    for idx in range(0, len(segments), 2):
        seg = segments[idx]
        if lang == "zh":
            seg = re.sub(r"能力市场\s*[（(]\s*Marketplace\s*[）)]", "能力市场", seg)
            seg = re.sub(r"\bMarketplace\b", "能力市场", seg)
        else:
            seg = re.sub(r"\bMarketplace\b", "Capabilities", seg)
        segments[idx] = seg
    return "".join(segments)


def transform_mdx_body(body: str, lang: str, slug_map: dict[str, str]) -> str:
    lines = body.splitlines()
    out: list[str] = []
    in_fence = False
    fence_marker = ""
    i = 0

    def rewrite_links(text: str) -> str:
        def repl(match: re.Match[str]) -> str:
            label = match.group(1)
            raw_href = match.group(2)
            base_href = raw_href.split("#", 1)[0].rstrip("/") or "/"
            mapped = slug_map.get(base_href)
            if mapped:
                return f"[{label}]({mapped})"
            normalized_href = raw_href
            if normalized_href.startswith("/en/docs"):
                normalized_href = normalized_href[len("/en"):]
            return f"[{label}]({PUBLIC_DOCS_ORIGIN}{normalized_href})"

        return LINK_RE.sub(repl, text)

    while i < len(lines):
        line = lines[i]
        stripped = line.strip()

        fence_match = FENCE_RE.match(line)
        if fence_match:
            marker = fence_match.group(1)[0]
            if not in_fence:
                in_fence = True
                fence_marker = marker
            elif stripped.startswith(fence_marker * 3):
                in_fence = False
                fence_marker = ""
            out.append(line)
            i += 1
            continue

        if in_fence:
            out.append(line)
            i += 1
            continue

        if stripped.startswith("import ") or stripped.startswith("export "):
            i += 1
            continue

        if DIAGRAM_TAG_RE.match(stripped):
            i += 1
            continue

        if stripped.startswith("<DocScreenshot"):
            block, end_i = collect_multiline_tag(lines, i)
            out.extend(format_doc_screenshot(block, lang))
            i = end_i + 1
            continue

        if stripped.startswith("<Callout"):
            open_tag, end_i = collect_multiline_tag(lines, i)
            attrs = parse_attrs(open_tag)
            title = attrs.get("title", "").strip()
            inner: list[str] = []
            j = end_i + 1
            while j < len(lines) and lines[j].strip() != "</Callout>":
                inner.append(lines[j])
                j += 1
            if title:
                out.append(f"> **{title}**")
            cleaned_inner = transform_mdx_body("\n".join(dedent_block(inner)), lang, slug_map).rstrip()
            for content_line in cleaned_inner.splitlines():
                out.append(f"> {content_line}" if content_line else ">")
            out.append("")
            i = j + 1
            continue

        if stripped.startswith("<Tabs") or stripped in ("</Tabs>", "<Steps>", "</Steps>", "<Accordions>", "</Accordions>", "<Cards>", "</Cards>") or stripped.startswith("<Accordions "):
            i += 1
            continue

        if stripped.startswith("<Step"):
            inner = []
            j = i + 1
            while j < len(lines) and lines[j].strip() != "</Step>":
                inner.append(lines[j])
                j += 1
            cleaned_inner = transform_mdx_body("\n".join(dedent_block(inner)), lang, slug_map).rstrip()
            if cleaned_inner:
                out.extend(cleaned_inner.splitlines())
                out.append("")
            i = j + 1
            continue

        if stripped.startswith("<Tab "):
            open_tag, end_i = collect_multiline_tag(lines, i)
            attrs = parse_attrs(open_tag)
            value = attrs.get("value", "").strip()
            inner = []
            j = end_i + 1
            while j < len(lines) and lines[j].strip() != "</Tab>":
                inner.append(lines[j])
                j += 1
            if value:
                out.append(f"#### {value}")
                out.append("")
            cleaned_inner = transform_mdx_body("\n".join(dedent_block(inner)), lang, slug_map).rstrip()
            if cleaned_inner:
                out.extend(cleaned_inner.splitlines())
                out.append("")
            i = j + 1
            continue

        if stripped.startswith("<Accordion "):
            open_tag, end_i = collect_multiline_tag(lines, i)
            attrs = parse_attrs(open_tag)
            title = attrs.get("title", "").strip()
            inner = []
            j = end_i + 1
            while j < len(lines) and lines[j].strip() != "</Accordion>":
                inner.append(lines[j])
                j += 1
            if title:
                out.append(f"### {title}")
                out.append("")
            cleaned_inner = transform_mdx_body("\n".join(dedent_block(inner)), lang, slug_map).rstrip()
            if cleaned_inner:
                out.extend(cleaned_inner.splitlines())
                out.append("")
            i = j + 1
            continue

        if stripped.startswith("<Card"):
            open_tag, end_i = collect_multiline_tag(lines, i)
            attrs = parse_attrs(open_tag)
            inner = []
            if "/>" in open_tag:
                next_i = end_i + 1
            else:
                j = end_i + 1
                while j < len(lines) and lines[j].strip() != "</Card>":
                    inner.append(lines[j])
                    j += 1
                next_i = j + 1
            out.extend(format_card(attrs, inner, slug_map))
            i = next_i
            continue

        if stripped in ("</Step>", "</Tab>", "</Accordion>", "</Callout>", "</Card>"):
            i += 1
            continue

        line = HEADING_ANCHOR_RE.sub(r"\1", line)
        line = rewrite_links(line)
        line = sanitize_platform_copy(line, lang)
        out.append(line)
        i += 1

    # Collapse 3+ consecutive blank lines into 2
    normalized: list[str] = []
    blank_run = 0
    for item in out:
        if item.strip() == "":
            blank_run += 1
            if blank_run <= 1:
                normalized.append("")
        else:
            blank_run = 0
            normalized.append(item.rstrip())
    return "\n".join(normalized).strip() + "\n"


def website_metadata(source_dir: Path) -> tuple[str, str]:
    website_root = source_dir.parent.parent
    package_json = website_root / "package.json"
    version = "0.0.0"
    if package_json.is_file():
        data = json.loads(package_json.read_text(encoding="utf-8"))
        if isinstance(data.get("version"), str) and data["version"].strip():
            version = data["version"].strip()
    commit = "unknown"
    git_res = subprocess.run(
        ["git", "-C", str(website_root), "rev-parse", "--short", "HEAD"],
        capture_output=True,
        text=True,
        check=False,
    )
    if git_res.returncode == 0 and git_res.stdout.strip():
        commit = git_res.stdout.strip()
    return version, commit


def shorten(text: str, limit: int) -> str:
    clean = " ".join(text.split())
    if len(clean) <= limit:
        return clean
    return clean[: max(0, limit - 1)].rstrip() + "…"


def render_skill_md(version: str, zh_docs: list[DocEntry], en_docs: list[DocEntry]) -> str:
    def render_section(docs: list[DocEntry], desc_limit: int) -> list[str]:
        lines: list[str] = []
        last_group = ""
        for doc in docs:
            if doc.group_title != last_group:
                lines.append(f"### {doc.group_title}")
                last_group = doc.group_title
            if desc_limit > 0 and doc.description:
                lines.append(f"- `{doc.rel_path}` — {doc.title}：{shorten(doc.description, desc_limit)}")
            else:
                lines.append(f"- `{doc.rel_path}` — {doc.title}")
        return lines

    for desc_limit in (42, 24, 0):
        header = [
            "---",
            f"name: {SKILL_NAME}",
            f"version: {version}",
            "description: SkyMythos 平台官方产品文档索引与阅读规范（中英双语，随当前部署版本内置）。当用户询问平台功能、入口、IM/飞书/连接器配置、知识库、数字员工、Flow/WorkNode、私有化部署或故障排查时使用。",
            "---",
            "",
            "# SkyMythos 平台官方文档",
            "",
            "## 使用方法",
            "",
            f"1. **按语言路由**：中文提问优先读取 `zh/`，英文提问优先读取 `en/`。",
            f"2. **整篇按需读取**：从下方目录选 1～3 篇最相关文档，调用 `system_skill_read__v1`（`skillId=\"{SKILL_ID}\"`，`path=\"<文档路径>\"`）读取完整正文后再回答。",
            "3. **严守事实边界**：不凭记忆编造页面路径、回调地址、环境变量或权限 Scope；如问题同时涉及当前实例状态（如真实域名、已启用的连接器/工作区/模型），结合平台只读查询工具一并核实；回答末尾可附带对应文档顶部的 `官方文档` / `Official URL` 链接便于用户在线查阅。",
            "",
            f"## 中文文档目录（{len(zh_docs)} 篇）",
            "",
        ]
        zh_lines = render_section(zh_docs, desc_limit)
        en_header = ["", f"## English Documentation Index ({len(en_docs)} docs)", ""]
        en_lines = render_section(en_docs, desc_limit)
        content = "\n".join(header + zh_lines + en_header + en_lines).strip() + "\n"
        if len(content) <= MAX_SKILL_MD_RUNES:
            return content
    raise RuntimeError(f"SKILL.md exceeds {MAX_SKILL_MD_RUNES} characters even without descriptions")


def build_outputs(source_dir: Path) -> dict[str, bytes]:
    if not source_dir.is_dir():
        raise FileNotFoundError(f"source docs directory not found: {source_dir}")
    version, commit = website_metadata(source_dir)

    ordered_by_lang: dict[str, list[tuple[Path, str]]] = {}
    slug_map: dict[str, str] = {}
    for lang in ("zh", "en"):
        lang_dir = resolve_lang_docs_dir(source_dir, lang)
        if not lang_dir.is_dir():
            raise FileNotFoundError(f"missing language docs directory: {lang_dir}")
        items = collect_ordered_docs(lang_dir, lang)
        ordered_by_lang[lang] = items
        for rel_mdx, _ in items:
            slug = fumadocs_slug(lang, rel_mdx)
            slug_map[slug] = output_rel_path(lang, rel_mdx)
            if lang == "en":
                slug_map["/en" + slug] = output_rel_path(lang, rel_mdx)

    entries_by_lang: dict[str, list[DocEntry]] = {"zh": [], "en": []}
    outputs: dict[str, bytes] = {}

    for lang in ("zh", "en"):
        lang_dir = resolve_lang_docs_dir(source_dir, lang)
        for rel_mdx, group_title in ordered_by_lang[lang]:
            raw = (lang_dir / rel_mdx).read_text(encoding="utf-8")
            title, description, body = parse_frontmatter(raw, lang_dir / rel_mdx)
            title = sanitize_platform_copy(title, lang)
            description = sanitize_platform_copy(description, lang)
            group_title = sanitize_platform_copy(group_title, lang)
            cleaned_body = transform_mdx_body(body, lang, slug_map)
            url = public_doc_url(lang, rel_mdx)
            url_line = f"> 官方文档：{url}" if lang == "zh" else f"> Official URL: {url}"
            doc_parts = [f"# {title}"]
            if description:
                doc_parts.extend(["", f"> {description}"])
            doc_parts.extend(["", url_line, "", cleaned_body.rstrip()])
            rel_out = output_rel_path(lang, rel_mdx)
            doc_text = "\n".join(doc_parts).strip() + "\n"
            outputs[rel_out] = doc_text.encode("utf-8")
            entries_by_lang[lang].append(
                DocEntry(
                    lang=lang,
                    group_title=group_title,
                    slug=fumadocs_slug(lang, rel_mdx),
                    rel_path=rel_out,
                    title=title or rel_out,
                    description=description,
                    markdown=doc_text,
                )
            )

    source_txt = "\n".join(
        [
            f"version: {version}",
            "source_repo: skymythos-website",
            f"source_commit: {commit}",
            f"docs_zh: {len(entries_by_lang['zh'])}",
            f"docs_en: {len(entries_by_lang['en'])}",
            "sync_command: python3 scripts/sync-platform-docs.py",
            "",
        ]
    )
    outputs["SOURCE.txt"] = source_txt.encode("utf-8")
    skill_md = render_skill_md(version, entries_by_lang["zh"], entries_by_lang["en"])
    outputs["SKILL.md"] = skill_md.encode("utf-8")
    return outputs


def existing_files(output_dir: Path) -> dict[str, bytes]:
    if not output_dir.is_dir():
        return {}
    files: dict[str, bytes] = {}
    for path in sorted(output_dir.rglob("*")):
        if path.is_file():
            files[path.relative_to(output_dir).as_posix()] = path.read_bytes()
    return files


def check_outputs(output_dir: Path, expected: dict[str, bytes]) -> int:
    actual = existing_files(output_dir)
    if actual == expected:
        return 0
    all_keys = sorted(set(actual.keys()) | set(expected.keys()))
    for key in all_keys:
        if key not in actual:
            print(f"missing: {key}", file=sys.stderr)
        elif key not in expected:
            print(f"unexpected: {key}", file=sys.stderr)
        elif actual[key] != expected[key]:
            diff = "".join(
                difflib.unified_diff(
                    actual[key].decode("utf-8", errors="replace").splitlines(True),
                    expected[key].decode("utf-8", errors="replace").splitlines(True),
                    fromfile=f"actual/{key}",
                    tofile=f"expected/{key}",
                )
            )
            print(f"changed: {key}\n{diff[:1200]}", file=sys.stderr)
    return 1


def write_outputs(output_dir: Path, expected: dict[str, bytes]) -> None:
    if output_dir.exists():
        for path in sorted(output_dir.rglob("*"), reverse=True):
            if path.is_file() or path.is_symlink():
                path.unlink()
            elif path.is_dir():
                path.rmdir()
    for rel_path, content in sorted(expected.items()):
        target = output_dir / rel_path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(content)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path, default=DEFAULT_SOURCE, help="Path to skymythos-website/content/docs")
    parser.add_argument("--output", type=Path, default=DEFAULT_OUTPUT, help="Output directory for cleaned Markdown docs")
    parser.add_argument("--check", action="store_true", help="Check whether output directory is up to date without writing")
    args = parser.parse_args()

    expected = build_outputs(args.source.resolve())
    if args.check:
        return check_outputs(args.output.resolve(), expected)
    write_outputs(args.output.resolve(), expected)
    print(f"synced {len(expected)} files to {args.output}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
