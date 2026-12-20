"""从全部自有 workspace 模块共同分析 Go 入口，保留平台和测试两份证据。"""

from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import shutil
import subprocess

from workers import deadcode_go_parallel


TARGETS = ("linux/amd64", "linux/arm64")


def run(command, root, env=None, timeout=600):
    result = subprocess.run(command, cwd=root, env=env, capture_output=True, text=True, timeout=timeout)
    if result.returncode:
        raise RuntimeError(f"{command[0]} exit {result.returncode}:\n{result.stderr[-12000:]}")
    return result.stdout


def tool(root):
    config = json.loads(run(["go", "env", "-json", "GOBIN", "GOPATH"], root))
    directory = config["GOBIN"] or str(Path(config["GOPATH"].split(os.pathsep)[0]) / "bin")
    binary = shutil.which("deadcode") or str(Path(directory) / "deadcode")
    expected = (root / "tools/deadcode.version").read_text().strip()
    version = run(["go", "version", "-m", binary], root)
    if f"\tmod\tgolang.org/x/tools\t{expected}\t" not in version:
        raise RuntimeError(f"deadcode 版本不符，需要 {expected}；运行 make quality-tools")
    return binary, expected


def functions(packages, root):
    if packages is None:
        packages = []  # deadcode 在没有发现时输出 null。
    if not isinstance(packages, list):
        raise ValueError("deadcode 报告必须是 package 数组")
    found = {}
    for package in packages:
        for function in package["Funcs"]:
            position = function["Position"]
            path = Path(position["File"])
            relative = str(path.relative_to(root) if path.is_absolute() else path)
            if relative.startswith("third_party/") or relative.endswith("_test.go"):
                continue
            key = f"go:{package['Path']}:{function['Name']}"
            found[key] = {"id": key, "file": relative, "line": position["Line"],
                          "symbol": function["Name"], "package": package["Path"]}
    return found


def classify(results):
    """只将两个生产平台及其测试入口均不可达的 internal 实现列为确定问题。"""
    production = [set(value["production"]) for value in results.values()]
    tests = [set(value["tests"]) for value in results.values()]
    all_dead = set.intersection(*production, *tests)
    findings = {}
    for target, modes in results.items():
        for key, value in modes["production"].items():
            item = findings.setdefault(key, {**value, "productionUnreachable": [], "testUnreachable": []})
            item["productionUnreachable"].append(target)
            if key in modes["tests"]:
                item["testUnreachable"].append(target)
    for key, item in findings.items():
        internal = "/internal/" in item["file"]
        item["blocking"] = key in all_dead and internal
        item["classification"] = ("unreachable-internal" if item["blocking"] else
                                  "test-or-target-only" if key not in all_dead else "public-api-review")
    return sorted(findings.values(), key=lambda item: item["id"])


def _scan_one(binary, root, output, patterns, target, mode, go_parallel):
    system, architecture = target.split("/")
    env = dict(os.environ, GOOS=system, GOARCH=architecture, CGO_ENABLED="0", GOFLAGS=f"-p={go_parallel} -trimpath")
    name = f"deadcode-{system}-{architecture}-{mode}"
    command = [binary, "-json", "-filter=^github.com/SkyMythos-ai/fusion-harness/"]
    command += (["-test"] if mode == "tests" else []) + patterns
    print(f"Go {target} {mode}: {len(patterns)} modules", flush=True)
    try:
        raw = run(command, root, env)
        (output / f"{name}.json").write_text(raw)
        return functions(json.loads(raw), root)
    except (RuntimeError, ValueError, subprocess.TimeoutExpired) as error:
        (output / f"{name}.log").write_text(str(error))
        raise


def normalize_targets(targets):
    if targets is None:
        return TARGETS
    normalized = tuple(item.strip() for item in targets if item and item.strip())
    if not normalized or any("/" not in item or len(item.split("/")) != 2 for item in normalized):
        raise ValueError(f"无效的 Go 目标平台列表：{targets!r}")
    return normalized


def scan(root, output, targets=None):
    selected = normalize_targets(targets)
    binary, version = tool(root)
    modules = json.loads(run(["go", "work", "edit", "-json"], root))["Use"]
    patterns = [entry["DiskPath"].rstrip("/") + "/..." for entry in modules
                if not entry["DiskPath"].removeprefix("./").startswith("third_party/")]
    if not patterns:
        raise ValueError("workspace 没有自有模块，不能生成空成功报告")
    go_parallel = deadcode_go_parallel()
    jobs = [(target, mode) for target in selected for mode in ("production", "tests")]
    results = {target: {} for target in selected}
    with ThreadPoolExecutor(max_workers=len(jobs)) as executor:
        futures = {
            (target, mode): executor.submit(_scan_one, binary, root, output, patterns, target, mode, go_parallel)
            for target, mode in jobs
        }
        for target, mode in jobs:
            results[target][mode] = futures[(target, mode)].result()
    return {"version": version, "targets": list(selected), "modules": patterns,
            "buildTags": [], "cgo": False, "findings": classify(results)}
