"""按工作区输入复用已通过的检查；失败和运行中变更都不能写入成功缓存。"""

from contextlib import suppress
import fcntl
import hashlib
import json
import logging
import os
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import time

LOG = logging.getLogger(__name__)


def git(*args, cwd=None):
    return subprocess.check_output(["git", *args], cwd=cwd)


def common_quality_cache_dir(root="."):
    raw = git("rev-parse", "--git-common-dir", cwd=root)
    base = Path(os.fsdecode(raw).strip())
    if not base.is_absolute():
        base = (Path(root).resolve() / base).resolve()
    return base / "quality-cache"


GO_QUALITY_SCRIPTS = {
    "scripts/quality/go-check.sh",
    "scripts/quality/run_go_module_test.py",
    "scripts/quality/run_go_sharded_pkg.py",
    "scripts/quality/changed-go-modules.sh",
    "scripts/quality/group-go-modules.sh",
    "scripts/quality/check-light-modules.sh",
}
WEB_QUALITY_SCRIPTS = {
    "scripts/quality/web-check.sh",
    "scripts/quality/run_web_test.py",
}
SHARED_QUALITY_SCRIPTS = {
    "scripts/quality/check_cache.py",
    "scripts/quality/workers.py",
    "scripts/quality/worktree_slots.py",
    "scripts/quality/fast_file_cache.py",
}


def included(path, scope):
    if path.startswith(".archify/"):
        return False
    is_agent_doc = path in {"AGENTS.md", "CLAUDE.md", "README.md", ".ignore"} or path.endswith("/AGENTS.md")
    if is_agent_doc:
        return False
    shared_common = path in SHARED_QUALITY_SCRIPTS or path in {"lefthook.yml", "Makefile"}
    web = path.startswith("components/console/web/") or path in {
        "package.json", "pnpm-lock.yaml", "pnpm-workspace.yaml", ".npmrc", ".nvmrc", ".node-version",
    }
    if scope == "web":
        return shared_common or path in WEB_QUALITY_SCRIPTS or web
    if scope == "go":
        sources = path.startswith(("contracts/", "libraries/", "components/", "third_party/", "api/", "tools/", "deploy/")) and not web
        config = path in {"go.work", "go.work.sum", ".golangci.yml"}
        return shared_common or path in GO_QUALITY_SCRIPTS or sources or config or path.endswith((".go", "/go.mod", "/go.sum"))
    if scope == "gates":
        return (
            shared_common
            or path.startswith(("scripts/", ".agents/", ".claude/", "tools/", "libraries/harness/agentruntime/npm/patches/"))
            or (path.endswith(".py") and not path.startswith(("docs/", "tests/formal/")))
        )
    if scope == "reachability":
        return not path.startswith(("context-kg/", "docs/", "tests/formal/", ".agents/", ".claude/"))
    return True


def tool_stamps(scope):
    names = {"python3", "git"}
    if scope in {"go", "repo", "reachability"}:
        names.update({"go", "golangci-lint"})
    if scope in {"web", "repo", "reachability", "gates"}:
        names.update({"node", "pnpm"})
    if scope == "gates":
        names.add("lefthook")
    result = {}
    for name in sorted(names):
        location = os.environ.get("GOLANGCI_LINT") if name == "golangci-lint" else None
        location = location or shutil.which(name)
        path = Path(location).resolve() if location else None
        stamp = path.stat() if path and path.is_file() else None
        result[name] = (str(path), stamp.st_mtime_ns, stamp.st_size) if stamp else None
    if scope not in {"web", "gates"} and shutil.which("go"):
        config = subprocess.run(["go", "env", "-json", "GOPATH", "GOROOT"], capture_output=True, timeout=15)
        result["go-config"] = hashlib.sha256(config.stdout + config.stderr).hexdigest()
        if config.returncode == 0:
            values = json.loads(config.stdout)
            gobin = os.environ.get("GOBIN") or str(Path(values.get("GOPATH", "").split(os.pathsep)[0]) / "bin")
            for name, location in {"gopath-linter": Path(gobin) / "golangci-lint", "active-go": Path(values["GOROOT"]) / "bin/go",
                                   "deadcode": Path(shutil.which("deadcode") or str(Path(gobin) / "deadcode"))}.items():
                if location.is_file():
                    stamp = location.stat()
                    result[name] = (str(location.resolve()), stamp.st_mtime_ns, stamp.st_size)
    return result


def _blob_sha1(data):
    return hashlib.sha1(f"blob {len(data)}\0".encode() + data).hexdigest().encode("ascii")


def _slow_source_fingerprint(scope, root="."):
    root = Path(root)
    digest = hashlib.sha256()
    paths = git("ls-files", "-z", "--recurse-submodules", cwd=root) + git("ls-files", "--others", "--exclude-standard", "-z", cwd=root)
    for raw in sorted(set(paths.split(b"\0")) - {b""}):
        name = os.fsdecode(raw)
        if not included(name, scope):
            continue
        path = root / name
        digest.update(raw + b"\0")
        try:
            st = os.lstat(path)
        except OSError:
            st = None
        if st is not None:
            digest.update(str(st.st_mode).encode() + b"\0")
        if st is not None and stat.S_ISLNK(st.st_mode):
            digest.update(_blob_sha1(os.fsencode(os.readlink(path))))
        elif st is not None and stat.S_ISREG(st.st_mode):
            digest.update(_blob_sha1(path.read_bytes()))
        else:
            digest.update(b"<missing>")
        digest.update(b"\0")
    return digest.hexdigest()


WEB_GIT_PATHSPECS = (
    "components/console/web",
    "package.json",
    "pnpm-lock.yaml",
    "pnpm-workspace.yaml",
    ".npmrc",
    ".nvmrc",
    ".node-version",
    "lefthook.yml",
    "Makefile",
    "scripts/quality",
)


def _git_mode_bytes(index_mode):
    try:
        return str(int(index_mode, 8)).encode("ascii")
    except ValueError:
        return None


def source_fingerprint(scope, root="."):
    root = Path(root)
    pathspec = ("--", *WEB_GIT_PATHSPECS) if scope == "web" else ()
    # 并行发起 3 个只读 git 枚举，将串行等待压缩到单次最长调用耗时。
    p_stage = subprocess.Popen(["git", "ls-files", "-s", "-z", *pathspec], cwd=root, stdout=subprocess.PIPE)
    p_dirty = subprocess.Popen(["git", "-c", "core.filemode=true", "diff-files", "--name-only", "-z", *pathspec], cwd=root, stdout=subprocess.PIPE)
    p_others = subprocess.Popen(["git", "ls-files", "--others", "--exclude-standard", "-z", *pathspec], cwd=root, stdout=subprocess.PIPE)
    stage_out, _ = p_stage.communicate()
    dirty_out, _ = p_dirty.communicate()
    others_out, _ = p_others.communicate()
    if p_stage.returncode != 0 or p_dirty.returncode != 0 or p_others.returncode != 0:
        raise subprocess.CalledProcessError(p_stage.returncode or p_dirty.returncode or p_others.returncode, ["git", "ls-files"])

    stage_entries = stage_out.split(b"\0")
    tracked = {}
    has_submodule = False
    for entry in stage_entries:
        if not entry or b"\t" not in entry:
            continue
        meta, raw_path = entry.split(b"\t", 1)
        parts = meta.split(b" ")
        if len(parts) < 2:
            continue
        mode, sha = parts[0], parts[1]
        if mode == b"160000" or (len(parts) >= 3 and parts[2] != b"0"):
            has_submodule = True
            break
        tracked[raw_path] = (mode, sha)
    if has_submodule:
        return _slow_source_fingerprint(scope, root)

    dirty = set(dirty_out.split(b"\0")) - {b""}
    others_raw = others_out.split(b"\0")
    all_paths = sorted((set(tracked) | set(others_raw)) - {b""})

    digest = hashlib.sha256()
    root_str = str(root)
    for raw in all_paths:
        name = os.fsdecode(raw)
        if not included(name, scope):
            continue
        digest.update(raw + b"\0")
        entry = tracked.get(raw)
        if entry is not None and raw not in dirty and entry[0] != b"120000":
            # git diff-files 已在 C 层核对内容、权限与删除状态，干净已跟踪文件免去 Python 逐文件 lstat。
            mode_bytes = _git_mode_bytes(entry[0])
            if mode_bytes is not None:
                digest.update(mode_bytes + b"\0")
                digest.update(entry[1])
                digest.update(b"\0")
                continue
        path = os.path.join(root_str, name)
        try:
            st = os.lstat(path)
        except OSError:
            st = None
        if st is not None:
            digest.update(str(st.st_mode).encode() + b"\0")
        if st is not None and stat.S_ISLNK(st.st_mode):
            digest.update(_blob_sha1(os.fsencode(os.readlink(path))))
        elif st is not None and stat.S_ISREG(st.st_mode):
            with open(path, "rb") as fh:
                digest.update(_blob_sha1(fh.read()))
        else:
            digest.update(b"<missing>")
        digest.update(b"\0")
    return digest.hexdigest()


def normalize_command(command):
    if len(command) >= 3 and command[0].endswith(("go-check.sh", "web-check.sh")):
        return [*command[:2], "<base>", *command[3:]]
    if len(command) >= 3 and command[1].endswith("run_web_test.py"):
        return [*command[:2], "<base>", *command[3:]]
    return list(command)


def go_base_tree_entries(base):
    raw = git("ls-tree", "-r", "-z", base, "--", "contracts", "libraries", "components", "third_party", "api", "tools", "deploy", "go.work", "go.work.sum", ".golangci.yml")
    entries = []
    for entry in raw.split(b"\0"):
        if not entry or b"\t" not in entry:
            continue
        meta, path = entry.split(b"\t", 1)
        if included(os.fsdecode(path), "go"):
            entries.append(meta + b"\t" + path)
    return b"\0".join(sorted(entries))


def web_base_tree_entries(base):
    raw = git("ls-tree", "-r", "-z", base, "--", "components/console/web", "package.json", "pnpm-lock.yaml", "pnpm-workspace.yaml", ".npmrc", ".nvmrc", ".node-version")
    entries = []
    for entry in raw.split(b"\0"):
        if not entry or b"\t" not in entry:
            continue
        meta, path = entry.split(b"\t", 1)
        if included(os.fsdecode(path), "web"):
            entries.append(meta + b"\t" + path)
    return b"\0".join(sorted(entries))


VOLATILE_ENV_KEYS = {
    "PWD", "OLDPWD", "SHLVL", "_", "ZSH", "SHELL",
    "CODEX_TOOL_CALL_ID", "CODEX_THREAD_ID", "CLAUDE_SESSION_ID",
    "CLAUDECODE", "CLAUDE_PROJECT_DIR",
    "TERM", "TERM_SESSION_ID", "TERM_PROGRAM", "TERM_PROGRAM_VERSION",
    "LC_TERMINAL", "LC_TERMINAL_VERSION", "COLORTERM", "WINDOWID",
    "TMUX", "TMUX_PANE", "MISE_SHELL",
    "SSH_CLIENT", "SSH_CONNECTION", "SSH_TTY", "SSH_AUTH_SOCK",
    "SECURITYSESSIONID", "LaunchInstanceID", "COMMAND_MODE", "OSLogRateLimit",
    "__CFBundleIdentifier", "__CF_USER_TEXT_ENCODING", "XPC_FLAGS", "XPC_SERVICE_NAME",
    "GIT_ASKPASS", "GIT_EDITOR", "GIT_PAGER", "GIT_TERMINAL_PROMPT",
    "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_PREFIX",
    "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE",
    "GIT_SUPER_PREFIX", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT",
    "HGEDITOR", "JJ_EDITOR", "JJ_PAGER", "EDITOR", "VISUAL", "PAGER", "LESS",
    "LSCOLORS", "LS_COLORS", "LEFTHOOK", "LEFTHOOK_VERBOSE",
    "TMPDIR", "TEMP", "TMP", "FUSION_GATE_WORKERS", "GOBIN", "VIRTUAL_ENV", "MANPATH", "INFOPATH",
}
VOLATILE_ENV_PREFIXES = (
    "__MISE_", "MISE_", "ANTIGRAVITY_", "AGY_", "CHROME_DEVTOOLS_MCP_",
    "VSCODE_", "ITERM_", "CLAUDE_", "CODEX_", "CURSOR_", "LEFTHOOK_",
    "GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_", "FUSION_GATE_SLOT",
)


def is_volatile_env(key):
    return key in VOLATILE_ENV_KEYS or key.startswith(VOLATILE_ENV_PREFIXES)


def _normalize_path_env(value):
    kept = []
    for part in value.split(os.pathsep):
        if not part:
            continue
        if "agy-plugin-cli-" in part or "/.git/worktrees/" in part or "/.git/quality-python/" in part:
            continue
        kept.append(part)
    return os.pathsep.join(kept)


def _read_dependency_bytes(name, path):
    data = path.read_bytes()
    if name == "node_modules/.modules.yaml":
        # pnpm 每次离线/在线安装都会刷新 prunedAt 时间戳，跨 worktree 比对时忽略该行。
        lines = [line for line in data.splitlines(keepends=True) if not line.startswith(b"prunedAt:")]
        return b"".join(lines)
    return data


def fingerprint_inputs(scope, command):
    command_digest = hashlib.sha256(json.dumps([scope, normalize_command(command)]).encode())
    if command[0].endswith("go-check.sh") and len(command) >= 3:
        command_digest.update(go_base_tree_entries(command[2]))
    elif len(command) >= 3 and command[1].endswith("run_web_test.py"):
        command_digest.update(web_base_tree_entries(command[2]))
    for argument in command:
        path = Path(argument)
        if not path.is_absolute() and path.is_file():
            command_digest.update(argument.encode() + b"\0" + path.read_bytes())
    dependencies = hashlib.sha256()
    # 安装状态和运行选项也是输入；不把构建输出当成源码变更。
    for name in ("node_modules/.modules.yaml", "node_modules/.pnpm/lock.yaml"):
        path = Path(name)
        if scope != "go" and path.is_file():
            dependencies.update(name.encode() + _read_dependency_bytes(name, path))
    # 未知测试开关也必须使缓存失效；只排除 shell 自动更新及终端/IDE 会话噪声。
    env = {}
    for key, value in os.environ.items():
        if is_volatile_env(key):
            continue
        env[key] = _normalize_path_env(value) if key == "PATH" else value
    return {
        "command": command_digest.hexdigest(), "source": source_fingerprint(scope),
        "tools": hashlib.sha256(json.dumps(tool_stamps(scope), sort_keys=True).encode()).hexdigest(),
        "dependencies": dependencies.hexdigest(),
        "environment": hashlib.sha256(json.dumps(env, sort_keys=True).encode()).hexdigest(),
    }


def input_digest(inputs):
    return hashlib.sha256(json.dumps(inputs, sort_keys=True).encode()).hexdigest()


def fingerprint(scope, command):
    return input_digest(fingerprint_inputs(scope, command))


def _is_hex64(name):
    if len(name) != 64:
        return False
    return all(ch in "0123456789abcdef" for ch in name)


def _prune_stale_cache(cache_root, keep_dir, max_entries=64, max_age_days=14):
    """清理过期的 64 位 hex 缓存目录，保留最近使用条目及辅助目录。"""
    try:
        entries = []
        keep_resolved = keep_dir.resolve()
        now = time.time()
        cutoff = now - max_age_days * 86400
        for item in cache_root.iterdir():
            if not item.is_dir() or not _is_hex64(item.name):
                continue
            try:
                if item.resolve() == keep_resolved:
                    continue
                state = item / "passed.json"
                mtime = state.stat().st_mtime if state.is_file() else item.stat().st_mtime
                entries.append((mtime, item))
            except OSError:
                continue
        entries.sort(key=lambda pair: pair[0], reverse=True)
        for index, (mtime, item) in enumerate(entries):
            if index >= max_entries or mtime < cutoff:
                shutil.rmtree(item, ignore_errors=True)
    except OSError as exc:
        LOG.debug("cache prune skipped: %s", exc)


def _entry_key(identity, key):
    return hashlib.sha256(f"{identity}:{key}".encode()).hexdigest()


def _last_inputs_file(cache_root, identity):
    return cache_root / "last-inputs" / f"{identity}.json"


def _read_last_inputs(cache_root, identity):
    try:
        data = json.loads(_last_inputs_file(cache_root, identity).read_text())
        return data if isinstance(data, dict) else {}
    except (OSError, ValueError):
        return {}


def _write_last_inputs(cache_root, identity, inputs):
    target = _last_inputs_file(cache_root, identity)
    try:
        target.parent.mkdir(parents=True, exist_ok=True)
        tmp = target.with_suffix(".tmp")
        tmp.write_text(json.dumps(inputs))
        tmp.replace(target)
    except OSError as exc:
        LOG.debug("write last_inputs skipped: %s", exc)


def is_cached_pass(name, scope, command):
    prev_cwd = os.getcwd()
    try:
        root = Path(os.fsdecode(git("rev-parse", "--show-toplevel")).strip())
        os.chdir(root)
        identity = hashlib.sha256(json.dumps([name, scope, normalize_command(command)]).encode()).hexdigest()
        key = fingerprint(scope, command)
        cache_root = common_quality_cache_dir(root)
        directory = cache_root / _entry_key(identity, key)
        state = directory / "passed.json"
        log = directory / "output.log"
        passed = json.loads(state.read_text())
        if not isinstance(passed, dict) or not log.is_file():
            return False
        return passed.get("fingerprint") == key
    except (OSError, ValueError, subprocess.SubprocessError):
        return False
    finally:
        with suppress(OSError):
            os.chdir(prev_cwd)


def cached_check(name, scope, command):
    root = Path(os.fsdecode(git("rev-parse", "--show-toplevel")).strip())
    os.chdir(root)
    identity = hashlib.sha256(json.dumps([name, scope, normalize_command(command)]).encode()).hexdigest()
    inputs = fingerprint_inputs(scope, command)
    key = input_digest(inputs)
    cache_root = common_quality_cache_dir(root)
    directory = cache_root / _entry_key(identity, key)
    directory.mkdir(parents=True, exist_ok=True)
    with (directory / "lock").open("w") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        inputs = fingerprint_inputs(scope, command)
        key = input_digest(inputs)
        # 若等锁期间工作区输入变化，切到最新内容寻址目录重锁。
        expected_dir = cache_root / _entry_key(identity, key)
        if expected_dir != directory:
            return cached_check(name, scope, command)
        state = directory / "passed.json"
        log = directory / "output.log"
        try:
            passed = json.loads(state.read_text())
            if not isinstance(passed, dict):
                passed = {}
        except (OSError, ValueError):
            passed = {}
        if passed.get("fingerprint") == key and log.is_file():
            print(f"{name}: 复用已通过检查（输入未变）；完整日志：{log.resolve()}", flush=True)
            return 0
        previous = passed.get("inputs", {})
        if not isinstance(previous, dict) or not previous:
            previous = _read_last_inputs(cache_root, identity)
        changed = [group for group in inputs if previous.get(group) != inputs[group]]
        reason = ", ".join(changed) if previous else "无有效成功记录"
        if passed.get("fingerprint") == key and not log.is_file():
            reason = "成功日志缺失"
        print(f"{name}: 缓存未命中（{reason}）", flush=True)
        started = time.monotonic()
        state.unlink(missing_ok=True)
        with log.open("w") as output:
            try:
                code = subprocess.run(command, stdout=output, stderr=subprocess.STDOUT).returncode
            except OSError as error:
                output.write(str(error) + "\n")
                code = 127
        if fingerprint(scope, command) != key:
            print(f"{name}: 检查期间输入变化，结果已失效；请重新检查", file=sys.stderr)
            code = code or 1
        seconds = round(time.monotonic() - started, 2)
        print(f"{name}: {'PASS' if code == 0 else 'FAIL'}，退出码 {code}，耗时 {seconds}s；"
              f"完整日志：{log.resolve()}", flush=True)
        if code != 0:
            content = log.read_text(errors="replace")
            excerpt = content if len(content) <= 6000 else content[:3000] + "\n…\n" + content[-3000:]
            print(excerpt, end="", flush=True)
        if code == 0:
            temp = directory / "passed.tmp"
            temp.write_text(json.dumps({"fingerprint": key, "inputs": inputs, "seconds": seconds,
                                        "output_bytes": log.stat().st_size}))
            temp.replace(state)
            _write_last_inputs(cache_root, identity, inputs)
            _prune_stale_cache(cache_root, directory)
        return code


def has_scope_changes(scope, base, root="."):
    git("rev-parse", "--verify", f"{base}^{{commit}}", cwd=root)
    changed_raw = git("diff", "--name-only", "-z", base, cwd=root)
    untracked_raw = git("ls-files", "--others", "--exclude-standard", "-z", cwd=root)
    for raw in set((changed_raw + untracked_raw).split(b"\0")) - {b""}:
        if included(os.fsdecode(raw), scope):
            return True
    return False


def main():
    args = list(sys.argv[1:])
    if_changed_base = None
    if len(args) >= 2 and args[0] == "--if-changed":
        if_changed_base = args[1]
        args = args[2:]
    if len(args) < 3:
        raise SystemExit("用法：check_cache.py [--if-changed <基点>] <检查名> go|web|repo|gates|reachability -- <命令...>")
    name, scope, *command = args
    if command[:1] == ["--"]:
        command = command[1:]
    if scope not in {"go", "web", "repo", "gates", "reachability"} or not command:
        raise SystemExit("用法：check_cache.py [--if-changed <基点>] <检查名> go|web|repo|gates|reachability -- <命令...>")
    if if_changed_base is not None:
        root = Path(os.fsdecode(git("rev-parse", "--show-toplevel")).strip())
        try:
            changed = has_scope_changes(scope, if_changed_base, root=root)
        except subprocess.CalledProcessError:
            raise SystemExit(f"{name}: 无效基点 {if_changed_base}")
        if not changed:
            print(f"{name}: 无相关文件变更，跳过", flush=True)
            raise SystemExit(0)
    raise SystemExit(cached_check(name, scope, command))


if __name__ == "__main__":
    main()
