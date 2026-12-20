#!/usr/bin/env python3
"""通过命令替身验证旧环境检查；不访问真实 Docker、Kubernetes 或数据库。"""
import os
from pathlib import Path
import subprocess
import tempfile

script = Path(__file__).resolve().parents[1] / 'tools/check-legacy-deployment.sh'
with tempfile.TemporaryDirectory(prefix='fusion-naming-check-') as directory:
    root = Path(directory)
    for name, body in {
        'kubectl': 'exit_code=${MOCK_KUBE_EXIT:-0}; [ "$exit_code" = 0 ] || exit "$exit_code"; printf "%s" "${MOCK_NAMESPACE:-}"',
        'docker': 'touch "$MOCK_DOCKER_CALLED"; exit_code=${MOCK_DOCKER_EXIT:-0}; [ "$exit_code" = 0 ] || exit "$exit_code"; printf "%s" "${MOCK_DATABASE:-}"',
    }.items():
        path = root / name
        path.write_text('#!/bin/sh\n' + body + '\n')
        path.chmod(0o755)
    marker = root / 'docker-called'
    base = {**os.environ, 'PATH': str(root) + os.pathsep + os.environ['PATH'], 'MOCK_DOCKER_CALLED': str(marker)}
    cases = [
        ({}, True, True),
        ({'MOCK_NAMESPACE': 'namespace/dalqen'}, False, False),
        ({'MOCK_KUBE_EXIT': '1'}, False, False),
        ({'MOCK_DATABASE': 'dalqen_memory'}, False, True),
        ({'MOCK_DOCKER_EXIT': '1'}, False, True),
    ]
    for env, success, checks_database in cases:
        marker.unlink(missing_ok=True)
        result = subprocess.run(['sh', str(script), 'test-context', 'test-postgres'], env={**base, **env}, capture_output=True, text=True)
        assert (result.returncode == 0) == success, result.stderr
        assert marker.exists() == checks_database, env
    result = subprocess.run(['sh', str(script), 'test-context'], env=base, capture_output=True, text=True)
    assert result.returncode == 0, result.stderr
print('旧 namespace、旧数据库、查询失败与全新环境检查：6 个场景通过')
