#!/usr/bin/env python3
"""检查 Sandbox Provider 独立模块及单向依赖边界。"""
import argparse
import os
from pathlib import Path
import re
import sys

try:
    sys.path.insert(0, str(Path(__file__).resolve().parent / "quality"))
    import fast_file_cache  # noqa: E402
except ImportError:
    fast_file_cache = None

PRUNED_DIRS = {"node_modules", ".git", "dist", "target", ".vite", "__pycache__", "vendor"}
GOMOD_REF_RE = re.compile(r"(?:^|\s)(github\.com/[^\s)]+)")
GO_REF_RE = re.compile(r'["`](github\.com/[^"`\s]+)["`]')

ROOT_MODULE = "github.com/SkyMythos-ai/fusion-harness/"
SANDBOX_MODULE = ROOT_MODULE + "components/sandbox/"
PROVIDERS = ("agent-sandbox",)
EXTERNAL = ("cubesandbox", "opensandbox")
VENDOR_MODULES = ("github.com/tencentcloud/CubeSandbox", "github.com/alibaba/OpenSandbox")
RETIRED_PATHS = (
    "providers",
    "components/sandbox/providers",
    "components/sandbox/go.mod",
    "components/sandbox/cubesandbox",
    "components/sandbox/opensandbox",
    "components/sandbox/agent-sandbox/internal/legacypod",
    "components/sandbox/agent-sandbox/legacy_recovery.go",
    "components/sandbox/legacy/providerapi",
    "components/control-plane/internal/sandbox/control/provider",
    "contracts/proto/fusion/sandbox",
    "contracts/gen/go/fusion/sandbox",
    "contracts/proto/fusion/provider/v1",
    "contracts/gen/go/fusion/provider/v1",
    "contracts/provider/v1/conformance",
)


def references(path):
    """读取 Go 引用及 go.mod 模块声明；未选中的 build tags 也要检查。"""
    raw = path.read_bytes()
    if b"github.com/" not in raw:
        return []
    source = raw.decode("utf-8", errors="ignore")
    if path.name == "go.mod":
        return GOMOD_REF_RE.findall(source)
    return GO_REF_RE.findall(source)


def owner(relative):
    if relative.parts[:2] == ("components", "sandbox") and len(relative.parts) > 2:
        if relative.parts[2] in PROVIDERS:
            return relative.parts[2]
    return None


def dependency_error(relative, dependency):
    source_provider = owner(relative)
    if dependency.startswith(ROOT_MODULE + "providers/") or dependency.startswith(SANDBOX_MODULE + "providers/"):
        return "已删除的 Provider 路径不能恢复"
    if dependency.startswith(ROOT_MODULE + "components/sandbox/legacy/providerapi/"):
        return "旧 Provider 兼容包已删除"
    if dependency.startswith(ROOT_MODULE + "contracts/gen/go/fusion/sandbox/"):
        return "Sandbox 草案已删除；使用 Contracts Provider V1"

    target_provider = dependency.removeprefix(SANDBOX_MODULE).split("/")[0] if dependency.startswith(SANDBOX_MODULE) else None
    if source_provider in EXTERNAL:
        public_modules = (SANDBOX_MODULE + source_provider, ROOT_MODULE + "contracts", ROOT_MODULE + "libraries")
        if dependency.startswith(ROOT_MODULE) and not any(
            dependency == module or dependency.startswith(module + "/") for module in public_modules
        ):
            return "外部 Provider 只能依赖自身模块、Contracts 和公共 libraries"
    elif source_provider == "agent-sandbox":
        if target_provider in EXTERNAL:
            return "内置 Provider 不能依赖外部 Provider"
        if dependency.startswith(VENDOR_MODULES):
            return "内置 Provider 不能依赖外部 Provider 厂商 SDK"
    else:
        if target_provider in EXTERNAL:
            return "核心只能通过 RPC 消费外部 Provider"
        if target_provider == "agent-sandbox":
            bootstrap = relative.parts[:5] == ("components", "control-plane", "internal", "bootstrap", "application")
            manifest = relative == Path("components/control-plane/go.mod")
            if not (bootstrap or manifest) or dependency != SANDBOX_MODULE + "agent-sandbox":
                return "内置 Provider 只允许 Control Plane bootstrap/application 装配根导入"
        if dependency.startswith(VENDOR_MODULES):
            return "核心不能依赖外部 Provider 厂商 SDK"
    return None


def violations(root):
    errors = []
    for retired in RETIRED_PATHS:
        if (root / retired).exists():
            errors.append(f"{retired}: 已删除的协议或兼容路径不能恢复")
    for provider in PROVIDERS:
        manifest = root / "components/sandbox" / provider / "go.mod"
        if manifest.exists():
            declared = re.search(r"^module\s+(\S+)", manifest.read_text(), re.MULTILINE)
            if not declared or declared.group(1) != SANDBOX_MODULE + provider:
                errors.append(f"{manifest.relative_to(root)}: Provider 模块声明必须匹配独立模块路径")
    fp = (
        fast_file_cache.git_file_fingerprints(root, ("contracts", "libraries", "components"))
        if fast_file_cache is not None
        else None
    )
    if fp is not None:
        all_paths, tracked_clean, _, _ = fp
        cache = fast_file_cache.RuleFileCache(root, "provider-boundaries", [__file__, fast_file_cache.__file__])
        active_keys = set()
        for rel in all_paths:
            if not (rel.endswith(".go") or rel == "go.mod" or rel.endswith("/go.mod")):
                continue
            sha = tracked_clean.get(rel)
            if sha:
                active_keys.add(f"{rel}\0{sha}")
                hit, cached_errors = cache.get(rel, sha)
                if hit:
                    errors.extend(cached_errors)
                    continue
            path = root / rel
            try:
                raw = path.read_bytes()
            except OSError:
                continue
            if not sha:
                sha = fast_file_cache.content_sha1(raw)
                active_keys.add(f"{rel}\0{sha}")
                hit, cached_errors = cache.get(rel, sha)
                if hit:
                    errors.extend(cached_errors)
                    continue
            file_errors = []
            if b"github.com/" in raw:
                source = raw.decode("utf-8", errors="ignore")
                deps = GOMOD_REF_RE.findall(source) if path.name == "go.mod" else GO_REF_RE.findall(source)
                relative = Path(rel)
                for dependency in deps:
                    reason = dependency_error(relative, dependency)
                    if reason:
                        file_errors.append(f"{relative}: {reason}: {dependency}")
            cache.set(rel, sha, file_errors)
            errors.extend(file_errors)
        cache.save(active_keys=active_keys)
        return sorted(set(errors))

    for area in ("contracts", "libraries", "components"):
        area_root = root / area
        if not area_root.exists():
            continue
        for dirpath, dirnames, filenames in os.walk(area_root):
            dirnames[:] = [d for d in dirnames if d not in PRUNED_DIRS]
            for fn in filenames:
                if not fn.endswith(".go") and fn != "go.mod":
                    continue
                path = Path(dirpath) / fn
                relative = path.relative_to(root)
                for dependency in references(path):
                    reason = dependency_error(relative, dependency)
                    if reason:
                        errors.append(f"{relative}: {reason}: {dependency}")
    return sorted(set(errors))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[1])
    args = parser.parse_args()
    errors = violations(args.root)
    if errors:
        raise SystemExit("\n".join(errors))
    print("Provider 单向依赖边界检查通过")


if __name__ == "__main__":
    main()
