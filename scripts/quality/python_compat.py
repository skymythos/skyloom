#!/usr/bin/env python3
"""静态检查仓库 Python 自动化脚本是否只使用当前 `python3` 共有的能力。"""

from __future__ import annotations

import argparse
import ast
import subprocess
from pathlib import Path

# 只在确有特殊运行环境、且不经过本地门禁时登记例外，并写明原因。
ALLOW_NEWER = {
    "deploy/images/test-smoke-lightrag-image.py": "模块说明要求 Python >=3.10 的镜像依赖回归",
    "components/control-plane/deploy/local/lightrag/fork/test-document-identity.py": "在 LightRAG 镜像内运行，使用镜像自带 Python，不经过本地门禁",
}
SKIP_PREFIXES = ("scripts/experiments/",)
REQUIRES_310 = "需要 Python 3.10+"
REQUIRES_311 = "需要 Python 3.11+"
MATCH_NODE = getattr(ast, "Match", ())


def has_future_annotations(tree):
    return any(
        isinstance(node, ast.ImportFrom)
        and node.module == "__future__"
        and any(alias.name == "annotations" for alias in node.names)
        for node in tree.body
    )


def attribute_chain(node):
    parts = []
    while isinstance(node, ast.Attribute):
        parts.append(node.attr)
        node = node.value
    if isinstance(node, ast.Name):
        parts.append(node.id)
        return ".".join(reversed(parts))
    return None


def annotation_nodes(tree):
    for node in ast.walk(tree):
        if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
            arguments = node.args
            for argument in [*arguments.posonlyargs, *arguments.args, *arguments.kwonlyargs, arguments.vararg, arguments.kwarg]:
                if argument is not None and argument.annotation is not None:
                    yield argument.annotation
            if node.returns is not None:
                yield node.returns
        elif isinstance(node, ast.AnnAssign) and node.annotation is not None:
            yield node.annotation


def violations(source, filename="<string>"):
    try:
        tree = ast.parse(source, filename)
    except SyntaxError as error:
        yield error.lineno or 1, f"{error.msg}；当前 python3 无法解析"
        return
    has_future = has_future_annotations(tree)
    for node in ast.walk(tree):
        if isinstance(node, MATCH_NODE):
            yield node.lineno, f"match 语句{REQUIRES_310}"
        if (
            isinstance(node, ast.Call)
            and isinstance(node.func, ast.Name)
            and node.func.id == "zip"
            and any(keyword.arg == "strict" for keyword in node.keywords)
        ):
            yield node.lineno, f"zip(strict=…) {REQUIRES_310}"
        if isinstance(node, ast.Import) and any(alias.name == "tomllib" for alias in node.names):
            yield node.lineno, f"tomllib {REQUIRES_311}"
        if isinstance(node, ast.ImportFrom) and node.module == "tomllib":
            yield node.lineno, f"tomllib {REQUIRES_311}"
        if isinstance(node, ast.Attribute):
            name = attribute_chain(node)
            if name == "itertools.pairwise":
                yield node.lineno, f"{name} {REQUIRES_310}"
            elif name in {"asyncio.timeout", "asyncio.TaskGroup", "datetime.UTC"}:
                yield node.lineno, f"{name} {REQUIRES_311}"
    if not has_future:
        for annotation in annotation_nodes(tree):
            for node in ast.walk(annotation):
                if isinstance(node, ast.BinOp) and isinstance(node.op, ast.BitOr):
                    yield node.lineno, f"PEP 604 注解联合类型{REQUIRES_310}（缺少 from __future__ import annotations）"
                    break


def tracked_python_files(root):
    output = subprocess.check_output(["git", "-C", str(root), "ls-files", "--cached", "--others", "--exclude-standard", "*.py"], text=True)
    return sorted({line for line in output.splitlines() if (root / line).is_file() and not line.startswith(SKIP_PREFIXES) and line not in ALLOW_NEWER})


def check(root, filenames):
    failures = 0
    for filename in filenames:
        source = (root / filename).read_text(encoding="utf-8")
        for line, message in violations(source, filename):
            print(f"{filename}:{line}: {message}")
            failures += 1
    return failures


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("paths", nargs="*", help="默认检查 git 跟踪的全部 Python 文件")
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[2]
    filenames = args.paths or tracked_python_files(root)
    failures = check(root, filenames)
    if failures:
        print(f"Python 兼容检查失败：{failures} 处")
        return 1
    print(f"Python 兼容检查通过：{len(filenames)} 个文件")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
