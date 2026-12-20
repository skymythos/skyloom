#!/usr/bin/env python3
"""Claude Code 轻量 PreToolUse 守卫（<50ms，纯标准库）：拦截绕过门禁参数及多 worktree 高风险分支切换。"""

import json
import os
from pathlib import Path
import shlex
import subprocess
import sys

SHELL_SEPARATORS = {";", "&&", "||", "|", "\n", "&"}
GIT_GLOBAL_VALUE_FLAGS = {"-C", "-c", "--git-dir", "--work-tree", "--namespace", "--super-prefix", "--config-env"}
COMMIT_VALUE_FLAGS = {"-m", "--message", "-F", "--file", "-C", "--reuse-message", "-c", "--reedit-message", "--fixup", "--squash", "--author", "--date", "-t", "--template", "--cleanup", "--trailer", "-u", "--untracked-files", "-S", "--gpg-sign"}
PUSH_VALUE_FLAGS = {"--repo", "--receive-pack", "--exec", "-o", "--push-option", "--force-with-lease", "--force-if-includes"}


def _tokenize_segments(command):
    try:
        lexer = shlex.shlex(command, posix=True, punctuation_chars=";&|\n")
        lexer.whitespace_split = True
        tokens = list(lexer)
    except ValueError:
        tokens = command.split()

    segments = []
    current = []
    for tok in tokens:
        if tok in SHELL_SEPARATORS:
            if current:
                segments.append(current)
                current = []
        else:
            current.append(tok)
    if current:
        segments.append(current)
    return segments


def _parse_git_segment(tokens):
    """提取 (env_vars, git_global_args, subcommand, sub_args)，非 git 命令返回 None。"""
    env_vars = {}
    idx = 0
    while idx < len(tokens):
        tok = tokens[idx]
        if tok == "env":
            idx += 1
            continue
        if "=" in tok and not tok.startswith("-") and tok.split("=", 1)[0].isidentifier():
            key, value = tok.split("=", 1)
            env_vars[key] = value
            idx += 1
            continue
        break
    if idx >= len(tokens):
        return None
    exe = Path(tokens[idx]).name
    if exe != "git":
        return None
    idx += 1
    global_args = []
    while idx < len(tokens):
        tok = tokens[idx]
        if tok in GIT_GLOBAL_VALUE_FLAGS:
            global_args.append(tok)
            if idx + 1 < len(tokens):
                global_args.append(tokens[idx + 1])
                idx += 2
                continue
            idx += 1
            continue
        if tok.startswith(("-C", "-c", "--git-dir=", "--work-tree=", "--namespace=")):
            global_args.append(tok)
            idx += 1
            continue
        if tok.startswith("-"):
            global_args.append(tok)
            idx += 1
            continue
        return env_vars, global_args, tok, tokens[idx + 1:]
    return None


def _has_hooks_path_override(global_args):
    for idx, arg in enumerate(global_args):
        lower = arg.lower()
        if "core.hookspath=" in lower:
            return True
        if arg == "-c" and idx + 1 < len(global_args) and "core.hookspath=" in global_args[idx + 1].lower():
            return True
    return False


def _has_commit_no_verify(sub_args):
    idx = 0
    while idx < len(sub_args):
        arg = sub_args[idx]
        if arg == "--":
            break
        if arg in COMMIT_VALUE_FLAGS:
            idx += 2
            continue
        if arg == "--no-verify":
            return True
        if arg.startswith("-") and not arg.startswith("--") and len(arg) >= 2:
            flags = arg[1:]
            # 像 -mfoo 这种带值的短参数，m 后面是消息正文而非短开关。
            for ch in flags:
                if ch in {"m", "F", "C", "c", "t", "u", "S"}:
                    break
                if ch == "n":
                    return True
        idx += 1
    return False


def _has_push_no_verify(sub_args):
    idx = 0
    while idx < len(sub_args):
        arg = sub_args[idx]
        if arg == "--":
            break
        if arg in PUSH_VALUE_FLAGS:
            idx += 2
            continue
        if arg == "--no-verify":
            return True
        idx += 1
    return False


def _current_branch(cwd):
    try:
        return subprocess.check_output(
            ["git", "rev-parse", "--abbrev-ref", "HEAD"],
            cwd=cwd,
            stderr=subprocess.DEVNULL,
            text=True,
            timeout=2,
        ).strip()
    except (OSError, subprocess.SubprocessError):
        return ""


def _refspec_targets_main(refspec):
    cleaned = refspec.lstrip("+")
    target = cleaned.split(":", 1)[1] if ":" in cleaned else cleaned
    return target in {"main", "refs/heads/main"}


def _has_force_push_to_main(sub_args, cwd):
    force_flag = False
    positionals = []
    idx = 0
    while idx < len(sub_args):
        arg = sub_args[idx]
        if arg == "--":
            positionals.extend(sub_args[idx + 1:])
            break
        if arg in {"-f", "--force", "--force-with-lease"} or arg.startswith("--force-with-lease="):
            force_flag = True
            idx += 1
            continue
        if arg in PUSH_VALUE_FLAGS:
            idx += 2
            continue
        if arg.startswith("-") and not arg.startswith("--") and "f" in arg[1:]:
            force_flag = True
            idx += 1
            continue
        if arg.startswith("-"):
            idx += 1
            continue
        positionals.append(arg)
        idx += 1

    refspecs = positionals[1:] if len(positionals) >= 2 else []
    for ref in refspecs:
        if ref.startswith("+") and _refspec_targets_main(ref):
            return True
        if force_flag and _refspec_targets_main(ref):
            return True
    if force_flag and not refspecs:
        return _current_branch(cwd) == "main"
    return False


def _is_branch_switch_checkout(subcommand, sub_args, cwd):
    if "--" in sub_args:
        return False, False
    if any(arg in {"-h", "--help", "-p", "--patch", "--ours", "--theirs"} for arg in sub_args):
        return False, False
    has_ignore_other = "--ignore-other-worktrees" in sub_args
    if subcommand == "switch":
        return bool(sub_args), has_ignore_other
    # git checkout <arg...>: 若存在非选项参数且全部是当前目录中已有文件/目录，则属于文件还原而非切分支。
    non_flags = []
    idx = 0
    while idx < len(sub_args):
        arg = sub_args[idx]
        if arg in {"-b", "-B", "--orphan", "--conflict", "--pathspec-from-file"}:
            return True, has_ignore_other
        if arg.startswith("-"):
            idx += 1
            continue
        non_flags.append(arg)
        idx += 1
    if not non_flags:
        return False, has_ignore_other
    base_dir = Path(cwd) if cwd else Path.cwd()
    if all((base_dir / target).exists() for target in non_flags):
        return False, has_ignore_other
    return True, has_ignore_other


def _worktree_state(cwd):
    """返回 (is_primary_with_siblings, is_dirty)；非 git 目录返回 (False, False)。"""
    try:
        top = subprocess.check_output(
            ["git", "rev-parse", "--show-toplevel"],
            cwd=cwd,
            stderr=subprocess.DEVNULL,
            text=True,
            timeout=2,
        ).strip()
        wt_out = subprocess.check_output(
            ["git", "worktree", "list", "--porcelain"],
            cwd=cwd,
            stderr=subprocess.DEVNULL,
            text=True,
            timeout=2,
        )
    except (OSError, subprocess.SubprocessError):
        return False, False

    worktrees = [
        line.split(" ", 1)[1].strip()
        for line in wt_out.splitlines()
        if line.startswith("worktree ")
    ]
    if len(worktrees) < 2:
        return False, False
    is_primary = Path(top).resolve() == Path(worktrees[0]).resolve()
    if not is_primary:
        return False, False
    try:
        status = subprocess.check_output(
            ["git", "status", "--porcelain"],
            cwd=top,
            stderr=subprocess.DEVNULL,
            text=True,
            timeout=2,
        )
    except (OSError, subprocess.SubprocessError):
        return True, False
    return True, bool(status.strip())


def _resolve_target_cwd(global_args, default_cwd):
    cwd = default_cwd or os.getcwd()
    idx = 0
    while idx < len(global_args):
        arg = global_args[idx]
        if arg == "-C" and idx + 1 < len(global_args):
            cwd = str((Path(cwd) / global_args[idx + 1]).resolve())
            idx += 2
            continue
        if arg.startswith("-C") and len(arg) > 2:
            cwd = str((Path(cwd) / arg[2:]).resolve())
        idx += 1
    return cwd


def evaluate_command(command, cwd=None):
    """返回阻断原因字符串；允许放行则返回 None。"""
    if not command or "git" not in command:
        return None
    for segment in _tokenize_segments(command):
        parsed = _parse_git_segment(segment)
        if parsed is None:
            continue
        env_vars, global_args, subcommand, sub_args = parsed

        if subcommand in {"commit", "push"}:
            if _has_hooks_path_override(global_args):
                return "[PreToolUse Guard] 禁止通过 -c core.hooksPath 覆盖绕过 Git 质量门禁。"
            if env_vars.get("LEFTHOOK") == "0" or env_vars.get("HUSKY") == "0":
                return "[PreToolUse Guard] 禁止通过 LEFTHOOK=0 / HUSKY=0 跳过 Git 质量门禁。"
            if subcommand == "commit" and _has_commit_no_verify(sub_args):
                return "[PreToolUse Guard] 禁止使用 git commit --no-verify/-n 绕过钩子。"
            if subcommand == "push" and _has_push_no_verify(sub_args):
                return "[PreToolUse Guard] 禁止使用 git push --no-verify 绕过推送前质量门禁。"
            if subcommand == "push" and _has_force_push_to_main(sub_args, _resolve_target_cwd(global_args, cwd)):
                return "[PreToolUse Guard] 禁止对 main 分支执行 force push。"

        if subcommand in {"checkout", "switch"}:
            target_cwd = _resolve_target_cwd(global_args, cwd)
            is_switch, ignore_other = _is_branch_switch_checkout(subcommand, sub_args, target_cwd)
            if ignore_other:
                return "[PreToolUse Guard] 禁止使用 --ignore-other-worktrees 跨 worktree 抢占分支，请使用 git worktree add。"
            if is_switch:
                is_primary, is_dirty = _worktree_state(target_cwd)
                if is_primary and is_dirty:
                    return (
                        "[PreToolUse Guard] 主 worktree 存在未提交改动且另有活跃 worktree，"
                        "禁止直接切换分支；请改用 git worktree add 或先清理主工作区。"
                    )
    return None


def main():
    try:
        payload = json.load(sys.stdin)
    except ValueError:
        return 0
    if not isinstance(payload, dict):
        return 0
    tool_name = payload.get("tool_name")
    if tool_name and tool_name != "Bash":
        return 0
    tool_input = payload.get("tool_input")
    if not isinstance(tool_input, dict):
        return 0
    command = tool_input.get("command")
    if not isinstance(command, str):
        return 0
    reason = evaluate_command(command, cwd=payload.get("cwd"))
    if reason:
        print(reason, file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
