#!/usr/bin/env python3
"""通过 kubectl 命令替身验证能力物化器部署配置检查；不访问真实集群。"""
import json
import os
from pathlib import Path
import subprocess
import tempfile


REPO_ROOT = Path(__file__).resolve().parents[2]
SCRIPT = REPO_ROOT / 'deploy' / 'tools' / 'check-capability-materializer-deployment.sh'
DIGEST = 'a' * 64
IMAGE = f'registry.example/fusion@sha256:{DIGEST}'
ARGS = ['-address=0.0.0.0:8080', f'-capability-materializer-image={IMAGE}']


def deployment():
    return {
        'metadata': {'annotations': {'meta.helm.sh/release-name': 'test-release'}},
        'spec': {
            'selector': {'matchLabels': {'app.kubernetes.io/name': 'fusion-control-plane'}},
            'template': {'spec': {'containers': [{'name': 'control-plane', 'image': IMAGE, 'args': ARGS}]}}
        }
    }


def pods(args=ARGS, ready=True):
    return {'items': [{
        'metadata': {'name': 'control-plane-0'},
        'status': {'conditions': [{'type': 'Ready', 'status': 'True' if ready else 'False'}]},
        'spec': {'containers': [{'name': 'control-plane', 'image': IMAGE, 'args': args}]},
    }]}


with tempfile.TemporaryDirectory(prefix='fusion-materializer-deployment-check-') as directory:
    root = Path(directory)
    kubectl = root / 'kubectl'
    kubectl.write_text('''#!/bin/sh
printf '%s\\n' "$*" >> "$MOCK_KUBECTL_CALLS"
if [ "$6" = "deployment" ]; then
  printf '%s' "$MOCK_DEPLOYMENT_JSON"
else
  printf '%s' "$MOCK_PODS_JSON"
fi
''')
    kubectl.chmod(0o755)
    calls = root / 'calls'
    base = {
        **os.environ,
        'PATH': str(root) + os.pathsep + os.environ['PATH'],
        'MOCK_KUBECTL_CALLS': str(calls),
        'MOCK_DEPLOYMENT_JSON': json.dumps(deployment()),
    }

    def run(pod_spec, deployed=None):
        calls.unlink(missing_ok=True)
        return subprocess.run(
            ['sh', str(SCRIPT), '--context', 'test-context', '--namespace', 'test-namespace', '--release', 'test-release'],
            env={**base, 'MOCK_PODS_JSON': json.dumps(pod_spec), 'MOCK_DEPLOYMENT_JSON': json.dumps(deployed or deployment())}, capture_output=True, text=True, errors="replace",
        )

    result = run(pods())
    assert result.returncode == 0, result.stderr
    assert 'context=test-context namespace=test-namespace release=test-release' in result.stdout
    recorded = calls.read_text()
    assert '--context test-context -n test-namespace get deployment fusion-control-plane -o json' in recorded
    assert 'get pods -l app.kubernetes.io/name=fusion-control-plane -o json' in recorded
    assert 'secret' not in recorded

    result = run(pods(args=['-capability-materializer-image=' + IMAGE]))
    assert result.returncode == 1 and '参数/镜像与 Deployment 模板不一致' in result.stderr

    result = run(pods(ready=False))
    assert result.returncode == 1 and '没有 Ready Pod' in result.stderr

    for args in ([], ['-capability-materializer-image='], ['-capability-materializer-image=fusion:latest'],
                 ARGS + ['--capability-materializer-image=bad'], ARGS + ['-capability-materializer-image']):
        invalid = deployment()
        invalid['spec']['template']['spec']['containers'][0]['args'] = args
        result = run(pods(), invalid)
        assert result.returncode == 1, (args, result.stdout)

    # 验证部署入口串联：Helm 成功后才检查实际 Pod，失败时不能继续。
    helm = root / 'helm'
    helm.write_text('#!/bin/sh\nexit "${MOCK_HELM_EXIT:-0}"\n')
    helm.chmod(0o755)
    values = root / 'values.yaml'
    values.write_text('{}')
    for helm_exit in ('0', '1'):
        calls.unlink(missing_ok=True)
        result = subprocess.run(
            ['bash', str(SCRIPT.parents[1] / 'helm' / 'deploy-local.sh'), str(values)],
            env={**base, 'MOCK_PODS_JSON': json.dumps(pods()), 'MOCK_HELM_EXIT': helm_exit,
                 'FUSION_KUBE_CONTEXT': 'test-context', 'FUSION_HELM_NAMESPACE': 'test-namespace',
                 'FUSION_HELM_RELEASE': 'test-release'}, capture_output=True, text=True, errors='replace',
        )
        assert result.returncode == int(helm_exit), result.stderr
        recorded = calls.read_text()
        assert 'get --raw=/readyz' in recorded
        assert 'get crd sandboxes.agents.x-k8s.io' in recorded
        assert ('get deployment fusion-control-plane' in recorded) == (helm_exit == '0')
        assert ('get pods -l' in recorded) == (helm_exit == '0')

print('能力物化器检查通过：Pod 一致性、缺失/无效/重复参数、部署入口成功及失败路径')
