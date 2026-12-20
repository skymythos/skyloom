#!/usr/bin/env python3

import argparse
import json
import os
import shutil
import subprocess
import sys
from pathlib import Path


def run(command: list[str], cwd: Path) -> subprocess.CompletedProcess[str]:
    return subprocess.run(command, cwd=cwd, text=True, capture_output=True, check=False)


def read_status(codegraph: str, root: Path) -> tuple[dict, subprocess.CompletedProcess[str]]:
    result = run([codegraph, "status", "--json", str(root)], root)
    if result.returncode != 0:
        return {}, result
    try:
        return json.loads(result.stdout), result
    except json.JSONDecodeError:
        return {}, result


def resolve_project_root(raw_path: str) -> Path:
    path = Path(raw_path).expanduser().resolve()
    if path.is_file():
        path = path.parent
    if not path.is_dir():
        raise ValueError(f"项目目录不存在：{path}")
    git_root = run(["git", "-C", str(path), "rev-parse", "--show-toplevel"], path)
    if git_root.returncode == 0:
        path = Path(git_root.stdout.strip()).resolve()
    home = Path.home().resolve()
    if path in {Path(path.anchor), home.parent, home, home / "Desktop", home / "Documents", home / "Downloads"}:
        raise ValueError(f"拒绝为过大的目录建立索引：{path}")
    return path


def main() -> int:
    parser = argparse.ArgumentParser(description="确保项目具备最新的本地 CodeGraph 索引，并输出 JSON 摘要。")
    parser.add_argument("path", nargs="?", default=os.getcwd(), help="项目路径")
    parser.add_argument("--no-sync", action="store_true", help="已有索引时仅读取状态")
    args = parser.parse_args()
    codegraph = shutil.which("codegraph")
    if not codegraph:
        print(json.dumps({"ok": False, "error": "PATH 中找不到 codegraph"}, ensure_ascii=False))
        return 127
    try:
        root = resolve_project_root(args.path)
    except ValueError as error:
        print(json.dumps({"ok": False, "error": str(error)}, ensure_ascii=False))
        return 2
    initial, status_result = read_status(codegraph, root)
    if status_result.returncode != 0:
        print(json.dumps({"ok": False, "project_root": str(root), "error": "无法读取 CodeGraph 状态", "stderr": status_result.stderr.strip()}, ensure_ascii=False, indent=2))
        return status_result.returncode
    state = initial.get("index", {}).get("state")
    if not initial.get("initialized", False):
        action = "init"
    elif state == "indexing":
        print(json.dumps({"ok": False, "project_root": str(root), "error": "CodeGraph 索引仍在构建中", "status": initial}, ensure_ascii=False, indent=2))
        return 3
    elif initial.get("index", {}).get("reindexRecommended", False) or state in {"failed", "partial"}:
        action = "index"
    elif args.no_sync:
        action = "status"
    else:
        action = "sync"
    action_result = status_result if action == "status" else run([codegraph, action, str(root)], root)
    if action_result.returncode != 0:
        print(json.dumps({"ok": False, "project_root": str(root), "action": action, "stdout": action_result.stdout.strip(), "stderr": action_result.stderr.strip()}, ensure_ascii=False, indent=2))
        return action_result.returncode
    status, final_result = read_status(codegraph, root)
    if final_result.returncode != 0 or not status.get("initialized", False) or status.get("index", {}).get("state") != "complete":
        print(json.dumps({"ok": False, "project_root": str(root), "action": action, "error": "最终索引状态不是 complete", "status": status}, ensure_ascii=False, indent=2))
        return 4
    print(json.dumps({"ok": True, "project_root": str(root), "index_dir": status.get("indexPath", str(root / ".codegraph")), "action": action, "status": status}, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
