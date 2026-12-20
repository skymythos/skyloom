#!/usr/bin/env python3
"""离线检查 PVC 渲染。lookup 为空时规格必须与 Chart values 的原文一致。"""
import subprocess
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
ROOT = REPO_ROOT / 'deploy' / 'helm'
CHART = ROOT / 'fusion-harness'

EMPTY_SPECS = {
    'fusion-embedding-models': '''spec:
  accessModes: ["ReadWriteOnce"]
  resources:
    requests:
      storage: "3Gi"''',
    'fusion-ministack-data': '''spec:
  accessModes: [ReadWriteOnce]
  resources:
    requests:
      storage: "2Gi"''',
    'lightrag-data-plane-data': '''spec:
  accessModes: [ReadWriteOnce]
  resources: {requests: {storage: "5Gi"}}''',
    'fusion-otel-collector-quality': '''spec:
  accessModes: [ReadWriteOnce]
  resources: {requests: {storage: "2Gi"}}''',
    'fusion-maas-reports': '''spec:
  accessModes: [ReadWriteOnce]
  resources: {requests: {storage: "5Gi"}}''',
}

CLASSED_SPECS = {
    'fusion-embedding-models': '''spec:
  accessModes: ["ReadWriteOnce"]
  storageClassName: "sc-emb"
  resources:
    requests:
      storage: "4Gi"''',
    'fusion-ministack-data': '''spec:
  accessModes: [ReadWriteOnce]
  storageClassName: "sc-mini"
  resources:
    requests:
      storage: "3Gi"''',
    'lightrag-data-plane-data': '''spec:
  accessModes: [ReadWriteOnce]
  storageClassName: "sc-lr"
  resources: {requests: {storage: "6Gi"}}''',
    'fusion-otel-collector-quality': '''spec:
  accessModes: [ReadWriteOnce]
  storageClassName: "sc-otel"
  resources: {requests: {storage: "7Gi"}}''',
    'fusion-maas-reports': '''spec:
  accessModes: [ReadWriteOnce]
  storageClassName: "sc-maas"
  resources: {requests: {storage: "8Gi"}}''',
}


def render(*values):
    args = ['helm', 'template', 'fusion', str(CHART), '-n', 'chart-test']
    for value in values:
        args += ['-f', str(value)]
    result = subprocess.run(args, capture_output=True, text=True)
    if result.returncode:
        raise AssertionError(result.stderr)
    specs = {}
    for doc in result.stdout.split('\n---\n'):
        if 'kind: PersistentVolumeClaim' not in doc:
            continue
        lines = doc.strip('\n').splitlines()
        name = next(line.split(':', 1)[1].strip() for line in lines if line.startswith('  name:'))
        spec_at = next(index for index, line in enumerate(lines) if line.startswith('spec:'))
        specs[name] = '\n'.join(lines[spec_at:])
    return specs


class PVCBindingRenderTests(unittest.TestCase):
    def test_helm_template_without_lookup_matches_chart_values(self):
        specs = render(CHART / 'ci/test-values.yaml', CHART / 'ci/components-values.yaml')
        self.assertEqual(specs, EMPTY_SPECS)
        for spec in specs.values():
            self.assertNotIn('volumeName', spec)
            self.assertNotIn('volumeMode', spec)

    def test_helm_template_keeps_storage_class_layout(self):
        specs = render(
            CHART / 'ci/test-values.yaml',
            CHART / 'ci/components-values.yaml',
            CHART / 'tests/pvc-binding-values.yaml',
        )
        self.assertEqual(specs, CLASSED_SPECS)
        for spec in specs.values():
            self.assertNotIn('volumeName', spec)
            self.assertNotIn('volumeMode', spec)


if __name__ == '__main__':
    unittest.main()
