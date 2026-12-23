#!/usr/bin/env python3
"""运行 Lean 4 形式化证明校验、零 sorry/公理审计、变异自证并导出依赖图。

严格兼容 Python 3.9，仅使用标准库。所有临时文件在系统临时目录运行并清场。
"""

from __future__ import annotations

import argparse
from contextlib import suppress
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import sys
import tempfile
from typing import Dict, List, Optional, Set, Tuple

SCRIPT_DIR = Path(__file__).resolve().parent
INIT_SCRIPT = SCRIPT_DIR / "init_mise_lean.sh"
ALLOWED_AXIOMS: Set[str] = {"propext", "Classical.choice", "Quot.sound"}


def resolve_lean() -> str:
    lean_env = os.environ.get("LEAN_BIN", "").strip()
    if lean_env and Path(lean_env).is_file():
        return lean_env
    proc = subprocess.run(
        ["bash", str(INIT_SCRIPT)],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        raise RuntimeError(proc.stderr.strip() or "failed to initialize mise/lean")
    for line in proc.stdout.splitlines():
        if line.startswith("LEAN_BIN="):
            val = line.split("=", 1)[1].strip()
            if val:
                return val
    raise RuntimeError("init_mise_lean.sh did not return LEAN_BIN")


def run_process_group(cmd: List[str], cwd: Path, timeout_sec: int) -> Tuple[int, str]:
    proc = subprocess.Popen(
        cmd,
        cwd=str(cwd),
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        start_new_session=True,
    )
    try:
        output, _ = proc.communicate(timeout=timeout_sec)
        return proc.returncode, output
    except subprocess.TimeoutExpired:
        with suppress(ProcessLookupError):
            os.killpg(proc.pid, signal.SIGKILL)
        output, _ = proc.communicate()
        return 124, output + "\nlean timed out"


def extract_declarations(source: str) -> List[Tuple[str, str]]:
    decls: List[Tuple[str, str]] = []
    pattern = re.compile(
        r"^\s*(?:private\s+|protected\s+)?(theorem|lemma|def|axiom)\s+([A-Za-z_][A-Za-z0-9_']*)",
        re.MULTILINE,
    )
    for m in pattern.finditer(source):
        decls.append((m.group(1), m.group(2)))
    return decls


def parse_axiom_output(output: str) -> Tuple[Dict[str, List[str]], List[str]]:
    axioms_by_decl: Dict[str, List[str]] = {}
    errors: List[str] = []
    dep_re = re.compile(r"'([^']+)'\s+depends on axioms:\s*\[([^\]]*)\]")
    none_re = re.compile(r"'([^']+)'\s+does not depend on any axioms")
    for line in output.splitlines():
        md = dep_re.search(line)
        if md:
            items = [a.strip() for a in md.group(2).split(",") if a.strip()]
            axioms_by_decl[md.group(1)] = items
            continue
        mn = none_re.search(line)
        if mn:
            axioms_by_decl[mn.group(1)] = []
            continue
        if ": error:" in line or "declaration uses 'sorry'" in line:
            errors.append(line.strip())
    return axioms_by_decl, errors


def audit_lean_file(lean_bin: str, lean_path: Path, timeout_sec: int) -> Dict[str, object]:
    source = lean_path.read_text(encoding="utf-8")
    decls = extract_declarations(source)
    theorems = [name for kind, name in decls if kind in ("theorem", "lemma")]
    declared_axioms = [name for kind, name in decls if kind == "axiom"]

    audit_lines = [source, "", "-- Auto-generated soundness audit"]
    for name in theorems:
        audit_lines.append("#print axioms %s" % name)

    with tempfile.TemporaryDirectory(prefix="fusion-lean-") as tmp:
        tmp_dir = Path(tmp)
        target = tmp_dir / lean_path.name
        target.write_text("\n".join(audit_lines) + "\n", encoding="utf-8")
        rc, output = run_process_group([lean_bin, str(target)], tmp_dir, timeout_sec)

    axioms_by_decl, errors = parse_axiom_output(output)
    forbidden: List[str] = []
    for ax in declared_axioms:
        forbidden.append("declared_axiom:%s" % ax)
    for decl_name, used in axioms_by_decl.items():
        for ax in used:
            if ax not in ALLOWED_AXIOMS:
                forbidden.append("%s:%s" % (decl_name, ax))
    if not theorems:
        errors.append("no theorem or lemma declarations found")

    ok = (rc == 0) and (not errors) and (not forbidden)
    reason = ""
    if forbidden:
        reason = forbidden[0]
    elif errors:
        reason = errors[0]
    elif rc != 0:
        reason = "lean_exit_%d" % rc

    return {
        "ok": ok,
        "exit_code": rc,
        "theorems": theorems,
        "axioms": axioms_by_decl,
        "forbidden_axioms": sorted(set(forbidden)),
        "errors": errors,
        "reason": reason,
        "raw_output": output,
    }


def build_lemmas_mermaid(source: str, title: str, audit: Dict[str, object]) -> str:
    decls = extract_declarations(source)
    names = [name for _, name in decls]
    forbidden_set = set(str(x) for x in audit.get("forbidden_axioms", []))
    lines = ["---", "title: %s (Lean 4 Dependency Graph)" % title, "---", "flowchart TD"]
    for kind, name in decls:
        flagged = any(item.startswith(name + ":") or item == "declared_axiom:" + name for item in forbidden_set)
        if kind == "axiom" or flagged:
            status = "UNTRUSTED"
        elif not audit["ok"]:
            status = "CHECK_FAILED"
        else:
            status = "VERIFIED"
        lines.append('    %s["%s %s (%s)"]' % (name, kind, name, status))

    blocks = re.split(r"(?m)^(?=\s*(?:private\s+|protected\s+)?(?:theorem|lemma|def|axiom)\s+)", source)
    for block in blocks:
        m = re.match(r"^\s*(?:private\s+|protected\s+)?(?:theorem|lemma|def|axiom)\s+([A-Za-z_][A-Za-z0-9_']*)", block)
        if not m:
            continue
        src_name = m.group(1)
        body = block[m.end():]
        for target in names:
            if target != src_name and re.search(r"\b%s\b" % re.escape(target), body):
                lines.append("    %s --> %s" % (target, src_name))
    return "\n".join(lines) + "\n"


def render_report(title: str, primary: Dict[str, object], mutants: List[Dict[str, object]]) -> str:
    lines = [
        "# Lean 4 Formal Proof Report: %s" % title,
        "",
        "## Primary Proof",
        "- Result: **%s**" % ("PASS" if primary["ok"] else "FAIL"),
        "- Theorems verified: `%d`" % len(primary["theorems"]),
        "- Forbidden axioms / `sorry`: `%s`"
        % (", ".join(primary["forbidden_axioms"]) if primary["forbidden_axioms"] else "none"),
    ]
    if primary["errors"]:
        lines.append("- Errors: `%s`" % "; ".join(primary["errors"][:3]))
    if mutants:
        lines.extend(["", "## Negative Mutants (Fault-Injection Checks)", "", "| Mutant | Caught | Reason |", "| --- | --- | --- |"])
        for m in mutants:
            lines.append(
                "| `%s` | %s | `%s` |"
                % (m["name"], "PASS" if m["caught"] else "FAIL (escaped)", m["reason"] or "-")
            )
    return "\n".join(lines) + "\n"


def run_mutants(lean_bin: str, mutants_dir: str, timeout_sec: int) -> Tuple[List[Dict[str, object]], bool]:
    results: List[Dict[str, object]] = []
    all_caught = True
    if not mutants_dir:
        return results, True
    for mfile in sorted(Path(mutants_dir).resolve().glob("*.lean")):
        audit = audit_lean_file(lean_bin, mfile, timeout_sec)
        caught = not bool(audit["ok"])
        if not caught:
            all_caught = False
        results.append(
            {
                "name": mfile.stem,
                "caught": caught,
                "reason": audit["reason"],
                "forbidden_axioms": audit["forbidden_axioms"],
            }
        )
    return results, all_caught


def run_suite(args: argparse.Namespace) -> int:
    lean_path = Path(args.lean_file).resolve()
    lean_bin = resolve_lean()
    primary = audit_lean_file(lean_bin, lean_path, args.timeout)
    mutants, mutants_ok = run_mutants(lean_bin, args.mutants_dir, args.timeout)
    overall_ok = bool(primary["ok"]) and mutants_ok

    if args.chart_out:
        cpath = Path(args.chart_out)
        cpath.parent.mkdir(parents=True, exist_ok=True)
        cpath.write_text(
            build_lemmas_mermaid(lean_path.read_text(encoding="utf-8"), lean_path.stem, primary),
            encoding="utf-8",
        )
    if args.report_out:
        rpath = Path(args.report_out)
        rpath.parent.mkdir(parents=True, exist_ok=True)
        rpath.write_text(render_report(lean_path.stem, primary, mutants), encoding="utf-8")
    if args.json_out:
        jpath = Path(args.json_out)
        jpath.parent.mkdir(parents=True, exist_ok=True)
        clean_primary = {k: v for k, v in primary.items() if k != "raw_output"}
        payload = {"ok": overall_ok, "file": lean_path.name, "primary": clean_primary, "mutants": mutants}
        jpath.write_text(json.dumps(payload, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")

    print(
        "LEAN %s: %s (theorems=%d mutants=%d/%d)"
        % (
            lean_path.stem,
            "PASS" if overall_ok else "FAIL",
            len(primary["theorems"]),
            sum(1 for m in mutants if m["caught"]),
            len(mutants),
        )
    )
    if not overall_ok and not primary["ok"]:
        sys.stderr.write(str(primary["raw_output"])[-2000:] + "\n")
    return 0 if overall_ok else 1


def main(argv: Optional[List[str]] = None) -> int:
    parser = argparse.ArgumentParser(description="Verify Lean 4 proof with sorry/axiom audit and Mermaid graph.")
    parser.add_argument("lean_file", help="Path to .lean proof file")
    parser.add_argument("--mutants-dir", default="", help="Directory of invalid .lean mutants that must fail")
    parser.add_argument("--chart-out", default="", help="Output path for Mermaid lemma graph (.mmd)")
    parser.add_argument("--report-out", default="", help="Output path for Markdown report (.md)")
    parser.add_argument("--json-out", default="", help="Output path for JSON results (.json)")
    parser.add_argument("--timeout", type=int, default=120, help="Timeout seconds per Lean invocation")
    args = parser.parse_args(argv)
    try:
        return run_suite(args)
    except RuntimeError as exc:
        sys.stderr.write("run_lean: %s\n" % exc)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
