#!/usr/bin/env python3
"""检查 Fusion 模块身份与生产源码命名，保留有明确用途的历史记录。"""
import os
from pathlib import Path
import re
import subprocess
import sys

try:
    sys.path.insert(0, str(Path(__file__).resolve().parent / "quality"))
    import fast_file_cache  # noqa: E402
except ImportError:
    fast_file_cache = None

root = Path(__file__).resolve().parents[1]
legacy = 'dal' + 'qen'
legacy_bytes = legacy.encode('ascii')
allowed = {
    'context-kg/tasks/todo.md',
    'context-kg/_meta/log.md',
    'context-kg/technical/adr/fusion-naming-and-upgrade.md',
    'context-kg/tasks/lessons.md',
    'deploy/tools/check-legacy-deployment.sh',
    'deploy/tests/test-legacy-deployment-check.py',
}
# 本地维护的第三方适配器必须保留上游 module 身份，以匹配 go.mod replace。
external_modules = {
    'components/control-plane/third_party/eino-claude/go.mod': 'github.com/cloudwego/eino-ext/components/model/claude',
    'examples/feishu-temporal-showcase/temporal/go.mod': 'example.com/fusion-temporal-showcase',
    'third_party/acp-go-sdk/go.mod': 'github.com/coder/acp-go-sdk',
    'third_party/acp-go-sdk/cmd/generate/go.mod': 'github.com/coder/acp-go-sdk/cmd/generate',
}
external = 'TideMind/' + legacy + '-contrib'


def _check_file_bytes(name, raw, is_gomod):
    file_errors = []
    if name not in allowed and legacy_bytes in raw.lower():
        try:
            text = raw.decode('utf-8')
        except UnicodeError:
            text = None
        if text is not None and legacy in text.replace(external, '').lower():
            file_errors.append(f'旧名称内容：{name}')
    if is_gomod:
        try:
            text = raw.decode('utf-8')
        except UnicodeError:
            return file_errors
        suffix = '' if name == 'go.mod' else '/' + os.path.dirname(name)
        expected = external_modules.get(name, 'github.com/SkyMythos-ai/fusion-harness' + suffix)
        if not re.search(r'^module ' + re.escape(expected) + r'$', text, re.M):
            file_errors.append(f'Go module 与目录不一致：{name}')
    return file_errors


fp = fast_file_cache.git_file_fingerprints(root) if fast_file_cache is not None else None
if fp is not None:
    all_files, tracked_clean, _, _ = fp
    cache = fast_file_cache.RuleFileCache(root, 'fusion-naming', [__file__, fast_file_cache.__file__])
else:
    raw_files = set(subprocess.check_output(['git', 'ls-files', '-z', '-c', '-o', '--exclude-standard'], cwd=root).decode().split('\0'))
    all_files = sorted(raw_files - {''})
    tracked_clean = {}
    cache = None

root_str = str(root)
errors = []
active_keys = set()
for name in all_files:
    if legacy in name.lower():
        errors.append(f'旧名称路径：{name}')
    is_gomod = name == 'go.mod' or name.endswith('/go.mod')
    if name in allowed and not is_gomod:
        continue
    sha = tracked_clean.get(name)
    if cache is not None and sha:
        active_keys.add(f'{name}\0{sha}')
        hit, cached_errors = cache.get(name, sha)
        if hit:
            errors.extend(cached_errors)
            continue
    full = os.path.join(root_str, name)
    try:
        with open(full, 'rb') as fh:
            raw = fh.read()
    except OSError:
        continue
    if cache is not None and not sha:
        sha = fast_file_cache.content_sha1(raw)
        active_keys.add(f'{name}\0{sha}')
        hit, cached_errors = cache.get(name, sha)
        if hit:
            errors.extend(cached_errors)
            continue
    file_errors = _check_file_bytes(name, raw, is_gomod)
    if cache is not None:
        cache.set(name, sha, file_errors)
    errors.extend(file_errors)

if cache is not None:
    cache.save(active_keys=active_keys)

if errors:
    raise SystemExit('\n'.join(errors))
print('Fusion 命名与 Go module 身份检查通过')
