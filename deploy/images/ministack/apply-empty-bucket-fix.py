#!/usr/bin/env python3
"""在构建期对固定上游做三处转换，仅恢复账户目录中的空 bucket。"""

from __future__ import annotations

import argparse
import ast
import os
from pathlib import Path
import stat


PATCH_BLOCK = """    # Skip empty directories (may be leftover from layout migration)
    has_files = any(
        not f.endswith(".meta.json") for _, _, files in os.walk(bucket_path) for f in files
    )
    if not has_files and not os.listdir(bucket_path):
        return
"""
DEFAULT_PATH = Path("/opt/ministack/ministack/services/s3.py")
SIGNATURE = "def _load_persisted_bucket(account_id, bucket_name, bucket_path):"
ACCOUNT_CALL = "            _load_persisted_bucket(account_id, bucket_name, bucket_path)"


def patch_source(source: str) -> str:
    """校验已知函数与调用入口后转换；上游版本变化时明确失败。"""
    newline = "\r\n" if "\r\n" in source else "\n"
    patch_block = PATCH_BLOCK.replace("\n", newline)
    occurrences = source.count(patch_block)
    if occurrences != 1:
        raise ValueError(
            f"期望补丁原文恰好出现 1 次，实际为 {occurrences} 次；请重新核对上游版本"
        )

    try:
        tree = ast.parse(source)
    except SyntaxError as exc:
        raise ValueError(f"目标 Python 源文件语法无效：{exc}") from exc

    target_function = next(
        (
            node
            for node in ast.walk(tree)
            if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef))
            and node.name == "_load_persisted_bucket"
        ),
        None,
    )
    if target_function is None:
        raise ValueError("目标函数 _load_persisted_bucket 不存在；请重新核对上游版本")

    lines = source.splitlines(keepends=True)
    function_source = "".join(lines[target_function.lineno - 1 : target_function.end_lineno])
    if function_source.count(patch_block) != 1:
        raise ValueError("补丁原文不在 _load_persisted_bucket 函数内；拒绝修改")

    if source.count(SIGNATURE) != 1 or source.count(ACCOUNT_CALL) != 1:
        raise ValueError("account-scoped 加载入口不匹配；请重新核对上游版本")
    # 只有账户目录中的桶目录才是存在性证据；legacy 空目录仍可能是迁移残留。
    replacement = patch_block.replace("if not has_files and", "if not restore_empty and not has_files and")
    patched = source.replace(patch_block, replacement, 1)
    patched = patched.replace(SIGNATURE, SIGNATURE.replace("bucket_path):", "bucket_path, restore_empty=False):"), 1)
    patched = patched.replace(ACCOUNT_CALL, ACCOUNT_CALL.replace("bucket_path)", "bucket_path, restore_empty=True)"), 1)
    try:
        compile(patched, "<ministack-s3-patched>", "exec")
    except SyntaxError as exc:
        raise ValueError(f"补丁后 Python 源文件语法无效：{exc}") from exc
    return patched


def apply_patch(path: Path) -> None:
    with path.open("r", encoding="utf-8", newline="") as source_file:
        original = source_file.read()
    patched = patch_source(original)
    mode = stat.S_IMODE(path.stat().st_mode)
    with path.open("w", encoding="utf-8", newline="") as target_file:
        target_file.write(patched)
    os.chmod(path, mode)


def main() -> None:
    parser = argparse.ArgumentParser(description="应用 Ministack 空 bucket 持久化修复")
    parser.add_argument("path", nargs="?", type=Path, default=DEFAULT_PATH)
    args = parser.parse_args()
    try:
        apply_patch(args.path)
    except (OSError, ValueError) as exc:
        parser.exit(1, f"错误：{exc}\n")


if __name__ == "__main__":
    main()
