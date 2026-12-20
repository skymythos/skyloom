#!/usr/bin/env python3
"""运行 TLA+/TLC 模型检查、变异反例自证，并导出 Mermaid 状态图与报告。

严格兼容 Python 3.9，仅使用标准库。所有 TLC 临时产物只在系统临时目录运行并清场。
"""

from __future__ import annotations

import argparse
from contextlib import suppress
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import sys
import tempfile
from typing import Dict, List, Optional, Tuple

SCRIPT_DIR = Path(__file__).resolve().parent
INIT_SCRIPT = SCRIPT_DIR / "init_mise_tla.sh"
DEFAULT_MAX_CHART_STATES = 500


def resolve_toolchain() -> Tuple[str, str]:
    java_env = os.environ.get("JAVA", "").strip()
    jar_env = os.environ.get("TLA2TOOLS", "").strip()
    if java_env and jar_env and Path(java_env).is_file() and Path(jar_env).is_file():
        return java_env, jar_env
    proc = subprocess.run(
        ["bash", str(INIT_SCRIPT)],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        raise RuntimeError(proc.stderr.strip() or "failed to initialize mise/tla2tools")
    values: Dict[str, str] = {}
    for line in proc.stdout.splitlines():
        if "=" in line:
            key, val = line.split("=", 1)
            values[key.strip()] = val.strip()
    java_bin = values.get("JAVA", "")
    jar_path = values.get("TLA2TOOLS", "")
    if not java_bin or not jar_path:
        raise RuntimeError("init_mise_tla.sh did not return JAVA and TLA2TOOLS")
    return java_bin, jar_path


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
        return 124, output + "\nTLC timed out"
    except KeyboardInterrupt:
        with suppress(ProcessLookupError):
            os.killpg(proc.pid, signal.SIGKILL)
        raise


def parse_tlc_output(output: str) -> Dict[str, object]:
    states = 0
    distinct = 0
    depth = 0
    m_states = re.search(
        r"([\d,]+)\s+states generated,\s+([\d,]+)\s+distinct states found", output
    )
    if m_states:
        states = int(m_states.group(1).replace(",", ""))
        distinct = int(m_states.group(2).replace(",", ""))
    m_depth = re.search(r"depth of the complete state graph search is\s+([\d,]+)", output)
    if m_depth:
        depth = int(m_depth.group(1).replace(",", ""))

    violation = ""
    violation_kind = ""
    for kind, pattern in (
        ("invariant", r"Error:\s+Invariant\s+([^\s]+)\s+is violated\."),
        ("temporal", r"Error:\s+(Temporal properties were violated\.)"),
        ("deadlock", r"Error:\s+(Deadlock reached\.)"),
        ("error", r"Error:\s+([^\n]+)"),
    ):
        match = re.search(pattern, output)
        if match:
            violation = match.group(1).strip()
            violation_kind = kind
            break

    trace: List[Dict[str, str]] = []
    step_pattern = re.compile(
        r"State\s+(\d+):\s+<([^\n>]+)>?\n(.*?)(?=\nState\s+\d+:|\nBack to state|\n\d+\s+states generated|\Z)",
        re.DOTALL,
    )
    for m in step_pattern.finditer(output):
        body = " ".join(line.strip() for line in m.group(3).splitlines() if line.strip())
        trace.append({"step": m.group(1), "action": m.group(2).strip(), "state": body})

    ok = "Model checking completed. No error has been found." in output and not violation
    return {
        "ok": ok,
        "states": states,
        "distinct": distinct,
        "depth": depth,
        "violation": violation,
        "violation_kind": violation_kind,
        "trace": trace,
    }


def _clean_dot_label(raw: str) -> str:
    text = raw.replace("\\n", " | ").replace('\\"', "'").replace('"', "'")
    text = text.replace("/\\\\", "").replace("\\\\/", "or")
    text = re.sub(r"\|\s*\|", "|", text)
    text = re.sub(r"\s+", " ", text).strip(" |")
    return text[:120]


def dot_to_mermaid(dot_text: str, title: str) -> str:
    nodes: Dict[str, str] = {}
    edges: List[Tuple[str, str, str]] = []
    node_re = re.compile(r'^\s*"?(-?\d+)"?\s*\[label="((?:\\.|[^"\\])*)"')
    edge_re = re.compile(
        r'^\s*"?(-?\d+)"?\s*->\s*"?(-?\d+)"?(?:\s*\[[^\]]*label="((?:\\.|[^"\\])*)"[^\]]*\])?'
    )
    for line in dot_text.splitlines():
        me = edge_re.match(line)
        if me:
            edges.append((me.group(1), me.group(2), _clean_dot_label(me.group(3) or "")))
            continue
        mn = node_re.match(line)
        if mn:
            nodes[mn.group(1)] = _clean_dot_label(mn.group(2))

    id_map: Dict[str, str] = {}
    for idx, raw_id in enumerate(sorted(nodes.keys())):
        id_map[raw_id] = "S%d" % idx

    lines = ["---", "title: %s" % title, "---", "stateDiagram-v2"]
    for raw_id, alias in id_map.items():
        lines.append('    state "%s" as %s' % (nodes[raw_id], alias))
    seen_edges = set()
    for src, dst, label in edges:
        if src not in id_map or dst not in id_map:
            continue
        if src == dst and not label:
            continue
        key = (id_map[src], id_map[dst], label)
        if key in seen_edges:
            continue
        seen_edges.add(key)
        if label:
            lines.append("    %s --> %s : %s" % (id_map[src], id_map[dst], label))
        else:
            lines.append("    %s --> %s" % (id_map[src], id_map[dst]))
    return "\n".join(lines) + "\n"


def summary_mermaid(title: str, distinct: int, mutants: List[Dict[str, object]]) -> str:
    lines = [
        "---",
        "title: %s (Summary)" % title,
        "---",
        "stateDiagram-v2",
        '    state "Primary Spec Verified (%d distinct states)" as OK' % distinct,
    ]
    for idx, item in enumerate(mutants):
        name = str(item.get("name", "mutant"))
        viol = str(item.get("violation", "violated"))
        lines.append('    state "Mutant %s -> %s" as M%d' % (name, viol, idx))
        lines.append("    OK --> M%d : counterexample proven" % idx)
    return "\n".join(lines) + "\n"


def copy_spec_context(spec_path: Path, tmp_dir: Path) -> Path:
    for item in spec_path.parent.iterdir():
        if item.is_file() and item.suffix in (".tla", ".cfg"):
            shutil.copy2(item, tmp_dir / item.name)
    return tmp_dir / spec_path.name


def invoke_tlc(
    java_bin: str,
    jar_path: str,
    spec_path: Path,
    cfg_path: Path,
    timeout_sec: int,
    allow_deadlock: bool,
    dump_dot: bool,
) -> Tuple[int, Dict[str, object], str, Optional[str]]:
    with tempfile.TemporaryDirectory(prefix="fusion-tlc-") as tmp:
        tmp_dir = Path(tmp)
        copied_spec = copy_spec_context(spec_path, tmp_dir)
        copied_cfg = tmp_dir / ("run_" + cfg_path.name)
        shutil.copy2(cfg_path, copied_cfg)
        meta_dir = tmp_dir / "meta"
        cmd = [
            java_bin,
            "-XX:+UseParallelGC",
            "-cp",
            jar_path,
            "tlc2.TLC",
            "-workers",
            "1",
            "-fp",
            "0",
            "-lncheck",
            "final",
            "-cleanup",
            "-metadir",
            str(meta_dir),
            "-config",
            str(copied_cfg),
        ]
        if allow_deadlock:
            cmd.append("-deadlock")
        dot_file = tmp_dir / "graph.dot"
        if dump_dot:
            cmd.extend(["-dump", "dot,actionlabels", str(dot_file)])
        cmd.append(str(copied_spec))
        rc, output = run_process_group(cmd, tmp_dir, timeout_sec)
        parsed = parse_tlc_output(output)
        dot_content = dot_file.read_text(encoding="utf-8") if dot_file.is_file() else None
        return rc, parsed, output, dot_content


def render_report(spec_name: str, primary: Dict[str, object], mutants: List[Dict[str, object]]) -> str:
    lines = [
        "# TLA+ / TLC Verification Report: %s" % spec_name,
        "",
        "## Primary Specification",
        "- Result: **%s**" % ("PASS" if primary["ok"] else "FAIL"),
        "- States generated: `%d` | Distinct states: `%d` | Depth: `%d`"
        % (primary["states"], primary["distinct"], primary["depth"]),
    ]
    if primary["violation"]:
        lines.append("- Violation: `%s`" % primary["violation"])
    if primary["trace"]:
        lines.append("\n### Primary Counterexample Trace")
        for step in primary["trace"]:
            lines.append("- State %s (`%s`): `%s`" % (step["step"], step["action"], step["state"]))

    if mutants:
        lines.extend(["", "## Negative Mutants (Fault-Injection Checks)", "", "| Mutant | Caught | Violation | Steps |", "| --- | --- | --- | --- |"])
        for m in mutants:
            lines.append(
                "| `%s` | %s | `%s` | %d |"
                % (m["name"], "PASS" if m["caught"] else "FAIL (escaped)", m["violation"] or "-", len(m["trace"]))
            )
        for m in mutants:
            if m["trace"]:
                lines.append("\n### Mutant Counterexample: `%s` (`%s`)" % (m["name"], m["violation"]))
                for step in m["trace"]:
                    lines.append("- State %s (`%s`): `%s`" % (step["step"], step["action"], step["state"]))
    return "\n".join(lines) + "\n"


def run_mutants(
    java_bin: str, jar_path: str, spec_path: Path, args: argparse.Namespace
) -> Tuple[List[Dict[str, object]], bool]:
    results: List[Dict[str, object]] = []
    all_caught = True
    if not args.mutants_dir:
        return results, True
    for mcfg in sorted(Path(args.mutants_dir).resolve().glob("*.cfg")):
        mrc, mparsed, _, _ = invoke_tlc(
            java_bin, jar_path, spec_path, mcfg, args.timeout, args.allow_deadlock, False
        )
        is_model_violation = mparsed["violation_kind"] in ("invariant", "temporal", "deadlock")
        caught = (mrc != 0) and (not mparsed["ok"]) and is_model_violation
        if not caught:
            all_caught = False
        results.append(
            {
                "name": mcfg.stem,
                "caught": caught,
                "exit_code": mrc,
                "violation": mparsed["violation"],
                "violation_kind": mparsed["violation_kind"],
                "states": mparsed["states"],
                "distinct": mparsed["distinct"],
                "trace": mparsed["trace"],
            }
        )
    return results, all_caught


def write_outputs(
    args: argparse.Namespace,
    spec_path: Path,
    payload: Dict[str, object],
    primary: Dict[str, object],
    mutants: List[Dict[str, object]],
    dot_content: Optional[str],
) -> None:
    if args.chart_out:
        chart_path = Path(args.chart_out)
        chart_path.parent.mkdir(parents=True, exist_ok=True)
        chart_text = (
            dot_to_mermaid(dot_content, spec_path.stem)
            if dot_content
            else summary_mermaid(spec_path.stem, int(primary["distinct"]), mutants)
        )
        chart_path.write_text(chart_text, encoding="utf-8")
    if args.report_out:
        rep_path = Path(args.report_out)
        rep_path.parent.mkdir(parents=True, exist_ok=True)
        rep_path.write_text(render_report(spec_path.stem, primary, mutants), encoding="utf-8")
    if args.json_out:
        jpath = Path(args.json_out)
        jpath.parent.mkdir(parents=True, exist_ok=True)
        jpath.write_text(json.dumps(payload, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")


def run_suite(args: argparse.Namespace) -> int:
    spec_path = Path(args.spec).resolve()
    cfg_path = Path(args.cfg).resolve()
    java_bin, jar_path = resolve_toolchain()
    rc, primary, raw_out, _ = invoke_tlc(
        java_bin, jar_path, spec_path, cfg_path, args.timeout, args.allow_deadlock, False
    )
    dot_content: Optional[str] = None
    if primary["ok"] and args.chart_out and int(primary["distinct"]) <= args.max_chart_states:
        _, _, _, dot_content = invoke_tlc(
            java_bin, jar_path, spec_path, cfg_path, args.timeout, args.allow_deadlock, True
        )
    mutant_results, mutants_ok = run_mutants(java_bin, jar_path, spec_path, args)
    overall_ok = (rc == 0) and bool(primary["ok"]) and mutants_ok
    payload = {
        "ok": overall_ok,
        "spec": spec_path.name,
        "config": cfg_path.name,
        "primary": primary,
        "mutants": mutant_results,
    }
    write_outputs(args, spec_path, payload, primary, mutant_results, dot_content)
    print(
        "TLC %s: %s (states=%d distinct=%d depth=%d mutants=%d/%d)"
        % (
            spec_path.stem,
            "PASS" if overall_ok else "FAIL",
            primary["states"],
            primary["distinct"],
            primary["depth"],
            sum(1 for m in mutant_results if m["caught"]),
            len(mutant_results),
        )
    )
    if not overall_ok and not primary["ok"]:
        sys.stderr.write(raw_out[-2000:] + "\n")
    return 0 if overall_ok else 1


def main(argv: Optional[List[str]] = None) -> int:
    parser = argparse.ArgumentParser(description="Run TLA+/TLC spec with mutant proofs and Mermaid export.")
    parser.add_argument("spec", help="Path to .tla file")
    parser.add_argument("cfg", help="Path to primary .cfg file")
    parser.add_argument("--mutants-dir", default="", help="Directory of mutant .cfg files that must fail")
    parser.add_argument("--chart-out", default="", help="Output path for Mermaid stateDiagram-v2 (.mmd)")
    parser.add_argument("--report-out", default="", help="Output path for Markdown report (.md)")
    parser.add_argument("--json-out", default="", help="Output path for JSON results (.json)")
    parser.add_argument("--timeout", type=int, default=120, help="Timeout seconds per TLC invocation")
    parser.add_argument("--max-chart-states", type=int, default=DEFAULT_MAX_CHART_STATES)
    parser.add_argument("--allow-deadlock", action="store_true", help="Pass -deadlock to TLC")
    args = parser.parse_args(argv)
    try:
        return run_suite(args)
    except RuntimeError as exc:
        sys.stderr.write("run_tlc: %s\n" % exc)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
