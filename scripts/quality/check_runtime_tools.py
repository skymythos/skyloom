#!/usr/bin/env python3
"""静态检查内置 RuntimeTool / QueryTool 命名、跨入口重名与 skymythos 前缀约定。"""

import argparse
import os
from pathlib import Path
import re
import sys
from typing import Dict, List, Set

sys.path.insert(0, str(Path(__file__).resolve().parent))
import fast_file_cache  # noqa: E402

GO_SCAN_DIRS = (
    "components/control-plane",
    "components/agent-runner",
)

SOURCE_SCAN_DIRS = (
    "contracts",
    "libraries",
    "components/control-plane",
    "components/agent-runner",
    "ai-artifacts",
)

IGNORED_DIR_NAMES = {"node_modules", "dist", "zips", ".git", "target", "__pycache__"}
IGNORED_DIR_PARTS = ("/node_modules/", "/dist/", "/zips/", "/.git/")
IGNORED_FILES = set()
IGNORED_PREFIXES = (
    "libraries/harness/systemskills/platform-docs/",
    "libraries/harness/systemskills/official-lark/",
)

# 跨宿主互斥复用同一协议名称的受控白名单；新增重名定义必须显式论证隔离边界。
ALLOWED_MULTI_ENTRYPOINT_TOOLS = {
    "skymythos_ask_user": {
        "components/control-plane/internal/bot/chat/native_interactions.go",
        "components/control-plane/internal/bot/chat/user_question_tool.go",
    },
    "skymythos_role_delegate": {
        "components/control-plane/internal/bootstrap/application/role_auto_runtime.go",
        "components/control-plane/internal/bot/collaboration/runtimebridge/tools.go",
    },
    "skymythos_role_ensure_member": {
        "components/control-plane/internal/bootstrap/application/role_auto_runtime.go",
        "components/control-plane/internal/bot/collaboration/runtimebridge/tools.go",
    },
    "skymythos_role_members": {
        "components/control-plane/internal/bootstrap/application/role_auto_runtime.go",
        "components/control-plane/internal/bot/collaboration/runtimebridge/tools.go",
    },
    "skymythos_role_search": {
        "components/control-plane/internal/bootstrap/application/role_auto_runtime.go",
        "components/control-plane/internal/bot/collaboration/runtimebridge/tools.go",
    },
    "system_skill_read": {
        "components/control-plane/internal/bootstrap/application/lark_platform_operation_tools.go",
        "components/control-plane/internal/bot/chat/instructions.go",
    },
}

TOOL_DEF_KEYWORDS = (
    "RuntimeTool",
    "QueryTool",
    "InputSchema",
    "OutputSchema",
    "platformOperationToolDefinitions",
    "projectLocalToolDefinition",
    "NewRuntimeTools",
)

TOOL_DEF_MARKERS_BYTES = (
    b"RuntimeToolDefinition",
    b"QueryToolDefinition",
    b"NewRuntimeTools",
)

LINE_NAME_PATTERNS = (
    re.compile(r'\.Name\s*=\s*"([a-z0-9_]+)"'),
    re.compile(r'Name:\s*"([a-z0-9_]+)"'),
)

LEGACY_TOOL_PATTERN = re.compile(
    r"(?<![a-zA-Z0-9_])fusion_(ask_user|ui_present|browser_use|plan_update|plan_read|plan_finish|"
    r"role_search|role_ensure_member|role_delegate|role_members|employee_methods|employee_apply_method|"
    r"work_status|work_review|work_change|work_delivery|work_replace_member|work_retire_member|"
    r"work_request_help|work_start|work_report|work_report_status|work_report_retry|task_members)"
    r"(?=__v\d+|(?![a-zA-Z0-9_]))"
)

LEGACY_MCP_PATTERN = re.compile(
    r"(?<![a-zA-Z0-9-])fusion-(platform-interaction|platform|session-authorization|session|"
    r"project|role-coordinator|work-member|user-question|workflow-question)(?![a-zA-Z0-9-])"
    r"|(?<![a-zA-Z0-9_])fusion_user_question(?![a-zA-Z0-9_])"
)

SCAN_EXTS = (".go", ".ts", ".tsx", ".cjs", ".js", ".mjs", ".md")


def _is_test_file(rel_path: str) -> bool:
    name = os.path.basename(rel_path)
    return (
        name.endswith("_test.go")
        or ".test." in name
        or "_test." in name
        or rel_path.endswith(".test.ts")
        or rel_path.endswith(".test.tsx")
    )


def _should_skip_source(rel_path: str) -> bool:
    norm = "/" + rel_path.lstrip("/")
    for part in IGNORED_DIR_PARTS:
        if part in norm:
            return True
    if rel_path in IGNORED_FILES:
        return True
    for prefix in IGNORED_PREFIXES:
        if rel_path.startswith(prefix):
            return True
    return _is_test_file(rel_path)


def _extract_tool_defs_from_bytes(raw: bytes, rel_path: str, defs: Dict[str, Set[str]]) -> None:
    if not any(marker in raw for marker in TOOL_DEF_MARKERS_BYTES):
        return
    lines = raw.decode("utf-8", errors="ignore").splitlines()
    for idx, line in enumerate(lines, 1):
        for pat in LINE_NAME_PATTERNS:
            for match in pat.finditer(line):
                name = match.group(1)
                if "_" not in name:
                    continue
                ctx = "\n".join(lines[max(0, idx - 9) : min(len(lines), idx + 8)])
                if any(k in ctx for k in TOOL_DEF_KEYWORDS):
                    defs.setdefault(name, set()).add(rel_path)


def _check_legacy_prefixes_in_bytes(raw: bytes, rel_path: str, errors: List[str]) -> None:
    # C 层快速子串预过滤：不含 fusion_ / fusion- 的文件直接跳过逐行正则扫描。
    if b"fusion_" not in raw and b"fusion-" not in raw:
        return
    text = raw.decode("utf-8", errors="ignore")
    for line_no, line in enumerate(text.splitlines(), 1):
        if "fusion_" not in line and "fusion-" not in line:
            continue
        if LEGACY_TOOL_PATTERN.search(line) or LEGACY_MCP_PATTERN.search(line):
            errors.append(
                "%s:%d 存在未迁移到 skymythos 前缀的旧内置工具或 MCP 名称: %s"
                % (rel_path, line_no, line.strip()[:120])
            )


def _scan_cached_git(root: str, scan_dirs, check_defs: bool, check_legacy: bool):
    fp = fast_file_cache.git_file_fingerprints(root, scan_dirs)
    if fp is None:
        return None
    all_paths, tracked_clean, _, _ = fp
    cache = fast_file_cache.RuleFileCache(root, "runtime-tools", [__file__, fast_file_cache.__file__])
    defs: Dict[str, Set[str]] = {}
    errors: List[str] = []
    go_prefixes = tuple(d + "/" for d in GO_SCAN_DIRS)
    active_keys = set()

    for rel_path in all_paths:
        if not rel_path.endswith(SCAN_EXTS):
            continue
        is_prod_go = rel_path.endswith(".go") and not rel_path.endswith("_test.go")
        need_defs = check_defs and is_prod_go and rel_path.startswith(go_prefixes)
        need_legacy = check_legacy and not _should_skip_source(rel_path)
        if not need_defs and not need_legacy:
            continue

        sha = tracked_clean.get(rel_path)
        if sha:
            active_keys.add(f"{rel_path}\0{sha}")
            hit, cached = cache.get(rel_path, sha)
            if hit:
                if need_defs:
                    for name in cached[0]:
                        defs.setdefault(name, set()).add(rel_path)
                if need_legacy:
                    errors.extend(cached[1])
                continue

        full_path = os.path.join(root, rel_path)
        try:
            with open(full_path, "rb") as fh:
                raw = fh.read()
        except OSError:
            continue

        if not sha:
            sha = fast_file_cache.content_sha1(raw)
            active_keys.add(f"{rel_path}\0{sha}")
            hit, cached = cache.get(rel_path, sha)
            if hit:
                if need_defs:
                    for name in cached[0]:
                        defs.setdefault(name, set()).add(rel_path)
                if need_legacy:
                    errors.extend(cached[1])
                continue

        file_defs: Dict[str, Set[str]] = {}
        file_errors: List[str] = []
        if is_prod_go and rel_path.startswith(go_prefixes):
            _extract_tool_defs_from_bytes(raw, rel_path, file_defs)
        if not _should_skip_source(rel_path):
            _check_legacy_prefixes_in_bytes(raw, rel_path, file_errors)
        cache.set(rel_path, sha, [sorted(file_defs.keys()), file_errors])

        if need_defs:
            for name in file_defs:
                defs.setdefault(name, set()).add(rel_path)
        if need_legacy:
            errors.extend(file_errors)

    cache.save(active_keys=active_keys)
    return defs, errors


def _walk_and_scan(root: str, scan_dirs, check_defs: bool, check_legacy: bool):
    cached_result = _scan_cached_git(root, scan_dirs, check_defs, check_legacy)
    if cached_result is not None:
        return cached_result
    defs: Dict[str, Set[str]] = {}
    errors: List[str] = []
    go_prefixes = tuple(d + "/" for d in GO_SCAN_DIRS)

    for scan_dir in scan_dirs:
        base = os.path.join(root, scan_dir)
        if not os.path.isdir(base):
            continue
        for dirpath, dirnames, filenames in os.walk(base):
            rel_dir = os.path.relpath(dirpath, root).replace(os.sep, "/")
            pruned = []
            for d in dirnames:
                if d in IGNORED_DIR_NAMES:
                    continue
                sub_rel = f"{rel_dir}/{d}/" if rel_dir != "." else f"{d}/"
                if any(sub_rel.startswith(prefix) for prefix in IGNORED_PREFIXES):
                    continue
                pruned.append(d)
            pruned.sort()
            dirnames[:] = pruned

            for fn in sorted(filenames):
                if not fn.endswith(SCAN_EXTS):
                    continue
                is_go = fn.endswith(".go")
                is_prod_go = is_go and not fn.endswith("_test.go")
                if not check_legacy and not is_prod_go:
                    continue
                full_path = os.path.join(dirpath, fn)
                rel_path = f"{rel_dir}/{fn}" if rel_dir != "." else fn
                need_defs = check_defs and is_prod_go and rel_path.startswith(go_prefixes)
                need_legacy = check_legacy and not _should_skip_source(rel_path)
                if not need_defs and not need_legacy:
                    continue
                try:
                    with open(full_path, "rb") as fh:
                        raw = fh.read()
                except OSError:
                    continue
                if need_defs:
                    _extract_tool_defs_from_bytes(raw, rel_path, defs)
                if need_legacy:
                    _check_legacy_prefixes_in_bytes(raw, rel_path, errors)
    return defs, errors


def collect_tool_definitions(root: str) -> Dict[str, Set[str]]:
    defs, _ = _walk_and_scan(root, GO_SCAN_DIRS, check_defs=True, check_legacy=False)
    return defs


def check_legacy_prefixes(root: str) -> List[str]:
    _, errors = _walk_and_scan(root, SOURCE_SCAN_DIRS, check_defs=False, check_legacy=True)
    return errors


def check_repository(root: str) -> List[str]:
    # 单次遍历同时完成工具定义收集与旧前缀扫描，避免重复扫描 Go 目录。
    defs, legacy_errors = _walk_and_scan(root, SOURCE_SCAN_DIRS, check_defs=True, check_legacy=True)
    errors: List[str] = []
    for name, files in sorted(defs.items()):
        if name.startswith("fusion_"):
            errors.append("禁止新增 fusion_ 前缀工具定义 %s (%s)" % (name, ", ".join(sorted(files))))
        if len(files) > 1:
            allowed = ALLOWED_MULTI_ENTRYPOINT_TOOLS.get(name)
            if allowed is None or not files.issubset(allowed):
                errors.append(
                    "检测到未登记的跨文件重名工具定义 %s: %s"
                    % (name, ", ".join(sorted(files)))
                )
    errors.extend(legacy_errors)
    return errors


def main(argv: List[str]) -> int:
    parser = argparse.ArgumentParser(description="检查内置 RuntimeTool 与 MCP 命名规范")
    parser.add_argument(
        "--root",
        default=os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "..")),
        help="仓库根目录",
    )
    args = parser.parse_args(argv)
    errors = check_repository(os.path.abspath(args.root))
    if errors:
        for err in errors:
            print(err, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
