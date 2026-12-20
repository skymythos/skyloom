#!/usr/bin/env python3
"""验证 Helm 使用外部 PVC 时不创建自动 PVC 或 StatefulSet claim 模板。"""
import json
import subprocess
import tempfile
import unittest
from pathlib import Path

import yaml

REPO_ROOT = Path(__file__).resolve().parents[2]
ROOT = REPO_ROOT / 'deploy' / 'helm'
CHART = ROOT / 'fusion-harness'
BASE_VALUES = [CHART / 'ci/test-values.yaml', CHART / 'ci/components-values.yaml']
CLAIMS = {
    'postgresql.existingClaim': 'pg-local',
    'observability.greptimeDB.persistence.existingClaim': 'greptime-local',
    'observability.collector.queuePersistence.existingClaim': 'collector-local',
    'ministack.storage.existingClaim': 'ministack-local',
    'maas.builtin.persistence.existingClaim': 'maas-reports-local',
    'maas.builtin.redis.existingClaim': 'maas-redis-local',
}


def overrides_for_claims():
    values = {
        'environment': 'kubernetes',
        'publicURL': 'https://fusion.example.com',
        'service': {'type': 'ClusterIP'},
        'sandbox': {'publicGateway': False},
        'gateway': {'insecureCookie': False},
        'networkPolicy': {'localCompatibility': False},
        'httpRoute': {
            'enabled': True,
            'hostnames': ['fusion.example.com'],
            'parentRefs': [{'name': 'fusion-alb-gateway', 'sectionName': 'https'}],
        },
    }
    for path, claim in CLAIMS.items():
        target = values
        parts = path.split('.')
        for part in parts[:-1]:
            target = target.setdefault(part, {})
        target[parts[-1]] = claim
    return values


def render(overrides=None):
    with tempfile.TemporaryDirectory() as temp:
        values_file = Path(temp) / 'overrides.json'
        values_file.write_text(json.dumps(overrides or {}))
        args = ['helm', 'template', 'fusion', str(CHART), '-n', 'chart-test']
        for values in BASE_VALUES:
            args += ['-f', str(values)]
        args += ['-f', str(values_file)]
        result = subprocess.run(args, capture_output=True, text=True)
        if result.returncode:
            raise AssertionError(result.stderr)
        return {(doc['kind'], doc['metadata']['name']): doc
                for doc in yaml.safe_load_all(result.stdout) if doc}


def pod_spec(objects, kind, name):
    return objects[kind, name]['spec']['template']['spec']


class ExistingClaimsRenderTests(unittest.TestCase):
    def test_external_claims_replace_chart_owned_pvcs(self):
        objects = render(overrides_for_claims())
        self.assertNotIn(('PersistentVolumeClaim', 'fusion-otel-collector-quality'), objects)
        self.assertNotIn(('PersistentVolumeClaim', 'fusion-edge-data'), objects)
        self.assertNotIn(('PersistentVolumeClaim', 'fusion-ministack-data'), objects)
        self.assertNotIn(('PersistentVolumeClaim', 'fusion-maas-reports'), objects)

        pg = objects['StatefulSet', 'fusion-postgresql']['spec']
        self.assertNotIn('volumeClaimTemplates', pg)
        pg_volume = next(v for v in pg['template']['spec']['volumes'] if v['name'] == 'data')
        self.assertEqual(pg_volume['persistentVolumeClaim']['claimName'], CLAIMS['postgresql.existingClaim'])
        self.assertNotIn('volumeClaimTemplates', objects['StatefulSet', 'fusion-greptimedb']['spec'])
        self.assertNotIn('volumeClaimTemplates', objects['StatefulSet', 'fusion-maas-redis']['spec'])
        self.assertEqual(
            next(v for v in pod_spec(objects, 'StatefulSet', 'fusion-greptimedb')['volumes'] if v['name'] == 'data')['persistentVolumeClaim']['claimName'],
            CLAIMS['observability.greptimeDB.persistence.existingClaim'])
        self.assertTrue(any(v['name'] == 'config' for v in pod_spec(objects, 'StatefulSet', 'fusion-greptimedb')['volumes']))
        expected = {
            ('Deployment', 'fusion-ministack'): ('data', CLAIMS['ministack.storage.existingClaim']),
            ('Deployment', 'fusion-otel-collector'): ('quality-queue', CLAIMS['observability.collector.queuePersistence.existingClaim']),
            ('Deployment', 'fusion-maas-gateway'): ('reports', CLAIMS['maas.builtin.persistence.existingClaim']),
            ('StatefulSet', 'fusion-maas-redis'): ('data', CLAIMS['maas.builtin.redis.existingClaim']),
        }
        for workload, (volume_name, claim_name) in expected.items():
            volumes = pod_spec(objects, *workload)['volumes']
            volume = next(item for item in volumes if item['name'] == volume_name)
            self.assertEqual(volume['persistentVolumeClaim']['claimName'], claim_name)

    def test_default_claim_rendering_is_preserved(self):
        objects = render()
        for name in ('fusion-otel-collector-quality', 'fusion-ministack-data', 'fusion-maas-reports'):
            self.assertIn(('PersistentVolumeClaim', name), objects)
        for name in ('fusion-postgresql', 'fusion-greptimedb', 'fusion-maas-redis'):
            self.assertIn('volumeClaimTemplates', objects['StatefulSet', name]['spec'])
        external = render({'postgresql': {'external': {'host': 'db.example', 'password': 'test'}}})
        self.assertNotIn(('StatefulSet', 'fusion-postgresql'), external)


if __name__ == '__main__':
    unittest.main()
