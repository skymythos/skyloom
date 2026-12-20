#!/usr/bin/env python3
"""基于 git index blob SHA 与 <git-common-dir> 共享目录的毫秒级确定性规则缓存。"""

import hashlib
import json
import logging
import os
from pathlib import Path
import subprocess

LOG = logging.getLogger(__name__)

CACHE_VERSION = 1
MAX_CACHE_ENTRIES = 24000


def _common_git_dir(root):
    try:
        raw = subprocess.check_output(
            ["git", "rev-parse", "--git-common-dir"],
            cwd=root,
            stderr=subprocess.DEVNULL,
        )
        base = Path(os.fsdecode(raw).strip())
        if not base.is_absolute():
            base = (Path(root).resolve() / base).resolve()
        return base
    except (OSError, subprocess.SubprocessError):
        return None


def git_file_fingerprints(root, pathspecs=()):
    """并行读取 git index blob SHA、脏文件集与未跟踪文件集；非 git 目录返回 None。"""
    spec = ("--", *pathspecs) if pathspecs else ()
    try:
        p_stage = subprocess.Popen(
            ["git", "ls-files", "-s", "-z", *spec],
            cwd=root,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
        )
        p_dirty = subprocess.Popen(
            ["git", "-c", "core.filemode=true", "diff-files", "--name-only", "-z", *spec],
            cwd=root,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
        )
        p_other = subprocess.Popen(
            ["git", "ls-files", "--others", "--exclude-standard", "-z", *spec],
            cwd=root,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
        )
        stage_out, _ = p_stage.communicate()
        dirty_out, _ = p_dirty.communicate()
        other_out, _ = p_other.communicate()
        if p_stage.returncode != 0 or p_dirty.returncode != 0 or p_other.returncode != 0:
            return None
    except OSError:
        return None

    dirty = {os.fsdecode(p) for p in dirty_out.split(b"\0") if p}
    others = {os.fsdecode(p) for p in other_out.split(b"\0") if p}
    tracked_clean = {}
    all_tracked = set()

    for entry in stage_out.split(b"\0"):
        if not entry or b"\t" not in entry:
            continue
        meta, raw_path = entry.split(b"\t", 1)
        parts = meta.split(b" ")
        if len(parts) < 2:
            continue
        mode, sha = parts[0], parts[1]
        if mode == b"160000":
            continue
        rel = os.fsdecode(raw_path)
        all_tracked.add(rel)
        if rel not in dirty and mode != b"120000":
            tracked_clean[rel] = sha.decode("ascii")

    all_paths = sorted(all_tracked | others)
    return all_paths, tracked_clean, dirty, others


def content_sha1(raw):
    return hashlib.sha1(raw).hexdigest()


class RuleFileCache:
    """按 (rel_path, content_sha) 跨 worktree 共享纯确定性单文件规则扫描结果。"""

    def __init__(self, root, name, rule_files):
        self.enabled = os.environ.get("FUSION_NO_RULE_CACHE") != "1"
        self.cache_file = None
        self.rule_key = ""
        self.entries = {}
        self.dirty = False
        if not self.enabled:
            return
        git_common = _common_git_dir(root)
        if git_common is None:
            self.enabled = False
            return
        digest = hashlib.sha256()
        digest.update(f"rule-cache-v{CACHE_VERSION}\0{name}\0".encode("utf-8"))
        for file_path in rule_files:
            p = Path(file_path)
            digest.update(p.name.encode("utf-8") + b"\0")
            try:
                digest.update(p.read_bytes())
            except OSError:
                digest.update(b"<missing>")
            digest.update(b"\0")
        self.rule_key = digest.hexdigest()[:16]
        self.cache_file = git_common / "quality-cache" / "rule-cache" / f"{name}-{self.rule_key}.json"
        try:
            payload = json.loads(self.cache_file.read_text(encoding="utf-8"))
            if (
                isinstance(payload, dict)
                and payload.get("v") == CACHE_VERSION
                and payload.get("k") == self.rule_key
                and isinstance(payload.get("e"), dict)
            ):
                self.entries = payload["e"]
        except (OSError, ValueError):
            self.entries = {}

    def get(self, rel_path, sha):
        if not self.enabled or not sha:
            return False, None
        key = f"{rel_path}\0{sha}"
        if key in self.entries:
            return True, self.entries[key]
        return False, None

    def set(self, rel_path, sha, value):
        if not self.enabled or not sha:
            return
        key = f"{rel_path}\0{sha}"
        if self.entries.get(key) != value:
            self.entries[key] = value
            self.dirty = True

    def save(self, active_keys=None):
        if not self.enabled or not self.dirty or self.cache_file is None:
            return
        entries = self.entries
        if len(entries) > MAX_CACHE_ENTRIES and active_keys is not None:
            entries = {k: v for k, v in entries.items() if k in active_keys}
        try:
            self.cache_file.parent.mkdir(parents=True, exist_ok=True)
            tmp = self.cache_file.with_name(f".{self.cache_file.name}.{os.getpid()}.tmp")
            tmp.write_text(
                json.dumps({"v": CACHE_VERSION, "k": self.rule_key, "e": entries}, separators=(",", ":")),
                encoding="utf-8",
            )
            os.replace(tmp, self.cache_file)
            self.dirty = False
        except OSError as exc:
            LOG.debug("fast_file_cache save skipped: %s", exc)
