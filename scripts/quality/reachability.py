#!/usr/bin/env python3
"""生成完整可达性报告；check 只阻断冻结基线之外的确定问题，扫描失败始终非零。"""

import argparse
from concurrent.futures import ThreadPoolExecutor
import fcntl
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

from reachability_go import TARGETS as GO_TARGETS, normalize_targets, scan as scan_go
from check_cache import common_quality_cache_dir, fingerprint, git
import worktree_slots


ROOT = Path(__file__).resolve().parents[2]
BASELINE = ROOT / "scripts/quality/reachability-baseline.json"


def json_command(command, root, output, name, issue_exit=False):
    result = subprocess.run(command, cwd=root, capture_output=True, text=True, timeout=300)
    (output / f"{name}.log").write_text(result.stderr)
    (output / f"{name}.json").write_text(result.stdout)
    allowed = (0, 1) if issue_exit else (0,)
    if result.returncode not in allowed:
        raise RuntimeError(f"{name} exit {result.returncode}: {result.stderr[-5000:]}")
    return json.loads(result.stdout)


def knip_items(report):
    if not isinstance(report, dict) or not isinstance(report.get("issues"), list):
        raise ValueError("Knip 没有输出预期 issues 数组")
    items = {}
    for entry in report["issues"]:
        if not isinstance(entry, dict) or not isinstance(entry.get("file"), str):
            raise ValueError("Knip issue 缺少文件")
        for kind, values in entry.items():
            if kind in {"file", "owners"}:
                continue
            if kind == "duplicates":
                if not isinstance(values, list) or any(not isinstance(group, list) or any(not isinstance(value, dict) for value in group) for group in values):
                    raise ValueError("Knip duplicates 必须是声明分组")
                values = [value for group in values for value in group]
            if not isinstance(values, list) or any(not isinstance(value, dict) for value in values):
                raise ValueError(f"Knip issue 类型 {kind} 不是预期数组")
            for value in values:
                name = value.get("name", "")
                key = f"web:{kind}:{entry['file']}:{name}"
                items[key] = {"id": key, "kind": kind, "file": entry["file"],
                              "symbol": name, "line": value.get("line")}
    return items


def scan_web(root, output):
    version = json.loads((root / "node_modules/knip/package.json").read_text())["version"]
    expected = json.loads((root / "package.json").read_text())["devDependencies"]["knip"]
    if version != expected:
        raise ValueError(f"Knip 版本 {version} 与锁定版本 {expected} 不符")
    modes = {}
    with worktree_slots.HeavySlot(root), ThreadPoolExecutor(max_workers=2) as executor:
        futures = {}
        for mode, flags in (("all", []), ("production", ["--production"])):
            print(f"Knip {mode}", flush=True)
            futures[mode] = executor.submit(
                json_command, ["pnpm", "exec", "knip", *flags, "--reporter", "json"], root,
                output, f"knip-{mode}", True,
            )
        for mode, future in futures.items():
            modes[mode] = knip_items(future.result())
    findings = []
    for key in sorted(modes["all"].keys() | modes["production"].keys()):
        item = dict(modes["all"].get(key) or modes["production"][key])
        item["productionUnused"] = key in modes["production"]
        item["allUnused"] = key in modes["all"]
        closed_source = item["file"].startswith("components/console/web/src/")
        is_test_file = (
            item["file"].startswith("components/console/web/src/test/")
            or ".test." in item["file"]
            or ".spec." in item["file"]
        )
        item["blocking"] = (closed_source and not is_test_file and item["productionUnused"]
                            and item["kind"] in {"files", "unresolved"})
        findings.append(item)
    return {"version": version, "findings": findings}


def blocking_ids(sections):
    return sorted({item["id"] for section in sections.values()
                   for item in section["findings"] if item["blocking"]})


def compare(report, baseline):
    if baseline.get("schemaVersion") != 1 or not isinstance(baseline.get("issues"), list):
        raise ValueError("可达性基线无效")
    current = set(blocking_ids(report["sections"]))
    known = set(baseline["issues"])
    return sorted(current - known), sorted(known - current)


def markdown(report):
    lines = ["# 可达性完整报告", "", f"分析状态：{report['status']}；门禁：{report.get('gateStatus', 'not-run')}；Git HEAD：`{report['revision']}`。",
             "", "报告包含当前工作区；候选不等同于可删除。生成代码、平台范围和 API 动态调用边界见各节。", ""]
    for name, section in report["sections"].items():
        items = section["findings"]
        lines += [f"## {name}", "", f"{len(items)} 项；确定问题 {sum(bool(x['blocking']) for x in items)} 项。", ""]
        metadata = {key: value for key, value in section.items() if key not in {"findings", "operations"}}
        lines += ["```json", json.dumps(metadata, ensure_ascii=False, indent=2), "```", ""]
        lines += ["| 类型 | 位置或标识 | 证据 |", "| --- | --- | --- |"]
        for item in items:
            location = item.get("file", item["id"]) + (f":{item['line']}" if item.get("line") else "")
            evidence = {key: value for key, value in item.items() if key not in {"file", "line", "id", "blocking"}}
            rendered = json.dumps(evidence, ensure_ascii=False).replace("|", "\\|")
            lines.append(f"| {'确定' if item['blocking'] else '候选/信息'} | `{location}` | {rendered} |")
        lines.append("")
    if report["errors"]:
        lines += ["## 扫描失败", "", "```", *report["errors"], "```", ""]
    if "api" in report["sections"]:
        lines += ["## API 全量对账", "", "这里只证明静态注册和引用，不证明运行时配置、鉴权或外部消费者不存在。", "",
                  "| operationId | HTTP | 后端注册/路由表声明证据 | 前端静态引用数 |", "| --- | --- | --- | --- |"]
        for item in report["sections"]["api"]["operations"]:
            lines.append(f"| {item['operationId']} | `{item['method']} {item['path']}` | {len(item['registrations'])}/{len(item['declarations'])} | {len(item['consumers'])} |")
    return "\n".join(lines) + "\n"


_ORIG_SCAN_WEB = scan_web
_ORIG_SCAN_GO = scan_go


def _section_cache_dir(root, section):
    try:
        base = common_quality_cache_dir(root)
    except (OSError, subprocess.SubprocessError):
        return None
    return base / "reachability-sections" / section


def _artifact_name(rel, section_fp):
    stem, dot, ext = rel.partition(".")
    return f"{stem}-{section_fp[:12]}{dot}{ext}" if dot else f"{rel}-{section_fp[:12]}"


def _load_section_cache(cache_dir, section_fp, required_files=()):
    if cache_dir is None:
        return None
    state = cache_dir / "cache.json"
    try:
        data = json.loads(state.read_text())
        if not isinstance(data, dict):
            return None
        entries = data.get("entries")
        if isinstance(entries, dict):
            payload = entries.get(section_fp)
        elif data.get("fingerprint") == section_fp:
            payload = data.get("payload")
        else:
            payload = None
        if not isinstance(payload, dict):
            return None
        for rel in required_files:
            if not (cache_dir / _artifact_name(rel, section_fp)).is_file() and not (cache_dir / rel).is_file():
                return None
        return payload
    except (OSError, ValueError):
        return None


def _save_section_cache(cache_dir, section_fp, payload, artifacts=()):
    if cache_dir is None:
        return
    try:
        cache_dir.mkdir(parents=True, exist_ok=True)
        with (cache_dir / "lock").open("w") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            for src_path, rel in artifacts:
                if src_path.is_file():
                    scoped = _artifact_name(rel, section_fp)
                    tmp_art = cache_dir / f"{scoped}.tmp"
                    shutil.copy2(src_path, tmp_art)
                    tmp_art.replace(cache_dir / scoped)
            entries = {}
            state = cache_dir / "cache.json"
            try:
                existing = json.loads(state.read_text())
                if isinstance(existing, dict) and isinstance(existing.get("entries"), dict):
                    entries = dict(existing["entries"])
            except (OSError, ValueError):
                entries = {}
            entries[section_fp] = payload
            while len(entries) > 8:
                oldest = next(iter(entries))
                entries.pop(oldest, None)
            tmp = cache_dir / "cache.tmp"
            tmp.write_text(json.dumps({"entries": entries}))
            tmp.replace(state)
    except OSError:
        pass


def _run_web_section(root, output):
    use_cache = (root / ".git").exists() and scan_web is _ORIG_SCAN_WEB
    if not use_cache:
        return scan_web(root, output)
    cache_dir = _section_cache_dir(root, "web")
    key = fingerprint("web", ["reachability-section", "web", "v1"])
    cached = _load_section_cache(cache_dir, key, required_files=("knip-production.json",))
    if cached is not None:
        scoped = cache_dir / _artifact_name("knip-production.json", key)
        src = scoped if scoped.is_file() else (cache_dir / "knip-production.json")
        shutil.copy2(src, output / "knip-production.json")
        print("reachability web: 复用子域缓存", flush=True)
        return cached
    payload = scan_web(root, output)
    if fingerprint("web", ["reachability-section", "web", "v1"]) == key:
        _save_section_cache(cache_dir, key, payload, artifacts=((output / "knip-production.json", "knip-production.json"),))
    return payload


def _go_cache_identity(go_targets):
    if go_targets is None or tuple(go_targets) == GO_TARGETS:
        return "go", ["reachability-section", "go", "v1"]
    suffix = "__".join(item.replace("/", "-") for item in go_targets)
    return f"go-{suffix}", ["reachability-section", "go", "v1", *go_targets]


def _run_go_section(root, output, go_targets=None):
    use_cache = (root / ".git").exists() and scan_go is _ORIG_SCAN_GO
    if not use_cache:
        return scan_go(root, output) if go_targets is None else scan_go(root, output, targets=go_targets)
    section_name, cache_cmd = _go_cache_identity(go_targets)
    cache_dir = _section_cache_dir(root, section_name)
    key = fingerprint("go", cache_cmd)
    cached = _load_section_cache(cache_dir, key)
    if cached is not None:
        print("reachability go: 复用子域缓存", flush=True)
        return cached
    payload = scan_go(root, output) if go_targets is None else scan_go(root, output, targets=go_targets)
    if fingerprint("go", cache_cmd) == key:
        _save_section_cache(cache_dir, key, payload)
    return payload


def collect(root, output, go_targets=None):
    before_cmd = ["python3", "scripts/quality/reachability.py"]
    if go_targets is not None:
        before_cmd += ["--go-targets", ",".join(go_targets)]
    before = fingerprint("reachability", before_cmd)
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=root, text=True).strip()
    report = {"schemaVersion": 1, "status": "running", "revision": revision, "sections": {}, "errors": []}
    # 先覆盖上次结果，进程被中断时旧报告不能冒充本次完成。
    (output / "report.json").write_text(json.dumps(report))
    handled = (OSError, ValueError, RuntimeError, subprocess.SubprocessError)
    outcomes = {}
    with worktree_slots.HeavySlot(root), ThreadPoolExecutor(max_workers=2) as executor:
        web_future = executor.submit(_run_web_section, root, output)
        go_future = executor.submit(_run_go_section, root, output, go_targets)
        try:
            outcomes["web"] = (True, web_future.result())
        except handled as error:
            outcomes["web"] = (False, error)
        try:
            outcomes["api"] = (True, json_command(
                ["node", "scripts/quality/reachability-api.mjs", str(output / "knip-production.json")],
                root, output, "api",
            ))
        except handled as error:
            outcomes["api"] = (False, error)
        try:
            outcomes["go"] = (True, go_future.result())
        except handled as error:
            outcomes["go"] = (False, error)
    for name in ("web", "go", "api"):
        ok, payload = outcomes[name]
        if ok:
            report["sections"][name] = payload
        else:
            report["errors"].append(f"{name}: {payload}")
    if fingerprint("reachability", before_cmd) != before:
        report["errors"].append("扫描期间源码、配置、工具或环境变化，结果已失效；请重新执行")
    report["status"] = "failed" if report["errors"] else "complete"
    return report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["report", "check", "baseline"])
    parser.add_argument("--out", type=Path, default=ROOT / "output/quality/reachability")
    parser.add_argument("--go-targets", default=None, help="逗号分隔的 Go 目标平台，默认扫描全部平台")
    args = parser.parse_args()
    if args.action == "baseline" and BASELINE.exists():
        parser.error("初始基线已存在；后续变更须审查并手工维护，禁止自动重置")
    go_targets = None
    if args.go_targets is not None:
        try:
            go_targets = normalize_targets(args.go_targets.split(","))
        except ValueError as error:
            parser.error(str(error))
    args.out.mkdir(parents=True, exist_ok=True)
    try:
        report = collect(ROOT, args.out, go_targets=go_targets)
    except (OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        report = {"schemaVersion": 1, "status": "failed", "revision": "unknown", "sections": {}, "errors": [str(error)]}
    if not report["errors"]:
        if args.action == "baseline":
            BASELINE.write_text(json.dumps({"schemaVersion": 1, "revision": report["revision"],
                                           "issues": blocking_ids(report["sections"])}, indent=2) + "\n")
        if args.action == "check":
            try:
                report["newIssues"], report["resolvedIssues"] = compare(report, json.loads(BASELINE.read_text()))
            except (OSError, ValueError) as error:
                report["errors"].append(str(error))
                report["status"] = "failed"
    report["gateStatus"] = ("error" if report["errors"] else "failed" if report.get("newIssues") else
                            "passed" if args.action == "check" else "not-run")
    (args.out / "report.json").write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
    (args.out / "report.md").write_text(markdown(report))
    print(f"{report['status']}: {args.out / 'report.md'}")
    for issue in report.get("newIssues", []):
        print(f"新增确定问题：{issue}", file=sys.stderr)
    for error in report["errors"]:
        print(error, file=sys.stderr)
    return 2 if report["errors"] else 1 if report.get("newIssues") else 0


if __name__ == "__main__":
    sys.exit(main())
