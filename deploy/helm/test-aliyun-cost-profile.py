#!/usr/bin/env python3
"""检查 ACK 成本配置保留 NAS，并可用独立 Service 验证新的公网入口。"""
import json
from pathlib import Path
import subprocess
import tempfile
import unittest

import yaml

ROOT = Path(__file__).resolve().parent
CHART = ROOT / 'fusion-harness'


def render(overrides, local_storage=False, failure=False):
    with tempfile.TemporaryDirectory() as directory:
        values = Path(directory) / 'values.json'
        values.write_text(json.dumps(overrides))
        command = ['helm', 'template', 'fusion', str(CHART), '-n', 'chart-test',
                   '-f', str(CHART / 'ci/test-values.yaml'),
                   '-f', str(CHART / 'ci/components-values.yaml')]
        if local_storage:
            command += ['-f', str(ROOT / 'environments/aliyun.yaml'),
                        '-f', str(ROOT / 'environments/aliyun-node-local.yaml')]
        command += ['-f', str(values)]
        result = subprocess.run(command, capture_output=True, text=True)
    if failure:
        if result.returncode == 0:
            raise AssertionError('非法 Service 名称未被拒绝')
        return result.stderr
    if result.returncode:
        raise AssertionError(result.stderr)
    return {(d['kind'], d['metadata']['name']): d
            for d in yaml.safe_load_all(result.stdout) if d}


class AliyunCostProfileTests(unittest.TestCase):
    def test_local_server_claims_keep_sandbox_on_nas(self):
        overrides = {
            'images': {'controlPlane': 'registry.example/cp@sha256:' + 'a' * 64,
                       'runtime': 'registry.example/runner@sha256:' + 'b' * 64},
            'ministack': {'enabled': True},
            'publicURL': 'https://fusion.example.com',
            'sandbox': {'publicGateway': False},
            'service': {'type': 'LoadBalancer'},
        }
        objects = render(overrides, local_storage=True)
        workloads = {
            ('StatefulSet', 'fusion-postgresql'): ('data', 'postgresql'),
            ('StatefulSet', 'fusion-greptimedb'): ('data', 'greptimedb'),
            ('StatefulSet', 'fusion-maas-redis'): ('data', 'maas-redis'),
            ('Deployment', 'fusion-embedding-runtime'): ('models', 'embedding'),
            ('Deployment', 'fusion-ministack'): ('data', 'ministack'),
            ('Deployment', 'fusion-otel-collector'): ('quality-queue', 'otel-queue'),
            ('Deployment', 'lightrag-data-plane'): ('runtime', 'lightrag'),
            ('Deployment', 'fusion-maas-gateway'): ('reports', 'maas'),
        }
        for key, (volume, suffix) in workloads.items():
            spec = objects[key]['spec']
            self.assertNotIn('volumeClaimTemplates', spec)
            volumes = {v['name']: v for v in spec['template']['spec']['volumes']}
            self.assertEqual(volumes[volume]['persistentVolumeClaim']['claimName'],
                             'fusion-local-' + suffix)
        cp_volumes = {v['name']: v for v in objects['Deployment', 'fusion-control-plane']['spec']['template']['spec']['volumes']}
        self.assertNotIn('memory', cp_volumes)
        self.assertFalse(any(kind == 'PersistentVolumeClaim' for kind, _ in objects))
        containers = objects['Deployment', 'fusion-control-plane']['spec']['template']['spec']['containers']
        self.assertIn('-development-environment-storage-class=fusion-nas', containers[0]['args'])

    def test_named_service_and_ingress_share_backend(self):
        objects = render({'service': {'name': 'fusion-http-fixed', 'type': 'LoadBalancer'},
                          'ingress': {'enabled': True}})
        self.assertNotIn(('Service', 'fusion-http'), objects)
        self.assertEqual(objects['Service', 'fusion-http-fixed']['spec']['type'], 'LoadBalancer')
        backend = objects['Ingress', 'fusion-http']['spec']['rules'][0]['http']['paths'][0]['backend']
        self.assertEqual(backend['service']['name'], 'fusion-http-fixed')

    def test_invalid_service_names_are_rejected(self):
        for name in ('', 'invalid_name', '1-service', 'a' * 64):
            with self.subTest(name=name):
                render({'service': {'name': name}}, failure=True)


if __name__ == '__main__':
    unittest.main()
