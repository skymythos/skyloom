#!/usr/bin/env python3
"""离线验证 deploy/aliyun/ 独立部署模板组合、ALB Gateway API 与 Helm 渲染结果（兼容 Python 3.9）。"""
import json
from pathlib import Path
import subprocess
import tempfile
import unittest

import yaml

ROOT = Path(__file__).resolve().parents[2]
ALIYUN_DIR = ROOT / 'deploy' / 'aliyun'
CHART = ROOT / 'deploy' / 'helm' / 'fusion-harness'
TEST_VALUES = CHART / 'ci' / 'test-values.yaml'

SITE_OVERRIDES = {
    'publicURL': 'https://fusion.example.com',
    'httpRoute': {
        'hostnames': ['fusion.example.com'],
    },
    'capabilityS3': {'existingSecret': 'fusion-capability-s3'},
    'knowledge': {'s3': {'existingSecret': 'fusion-knowledge-s3'}},
    'lightrag': {
        'embedding': {
            'useBuiltin': False,
            'baseURL': '',
            'apiKey': '',
        },
    },
}


def render_aliyun(extra_files=None, overrides=None, lint=True):
    files = [TEST_VALUES, ALIYUN_DIR / 'values-base.yaml']
    if extra_files:
        for name in extra_files:
            files.append(ALIYUN_DIR / name)
    merged_overrides = dict(SITE_OVERRIDES)
    if overrides:
        merged_overrides.update(overrides)

    with tempfile.TemporaryDirectory() as tmp:
        override_path = Path(tmp) / 'site-overrides.json'
        override_path.write_text(json.dumps(merged_overrides))
        file_args = []
        for path in files + [override_path]:
            file_args.extend(['-f', str(path)])

        if lint:
            lint_res = subprocess.run(
                ['helm', 'lint', str(CHART)] + file_args,
                capture_output=True,
                text=True,
            )
            if lint_res.returncode != 0:
                raise AssertionError('helm lint 失败:\n' + lint_res.stdout + '\n' + lint_res.stderr)

        tpl_res = subprocess.run(
            ['helm', 'template', 'fusion', str(CHART), '-n', 'fusion'] + file_args,
            capture_output=True,
            text=True,
        )
        if tpl_res.returncode != 0:
            raise AssertionError('helm template 失败:\n' + tpl_res.stderr)
        return {(d['kind'], d['metadata']['name']): d for d in yaml.safe_load_all(tpl_res.stdout) if d}


class AliyunSuiteTests(unittest.TestCase):
    def test_bootstrap_profile_skips_lightrag_and_keeps_core_e2b_mcp(self):
        objects = render_aliyun(extra_files=['values-bootstrap.yaml'])
        self.assertNotIn(('Deployment', 'lightrag-data-plane'), objects)
        self.assertIn(('Deployment', 'fusion-mcp-gateway'), objects)
        self.assertIn(('SandboxSet', 'fusion-task-e2b'), objects)
        self.assertIn(('SandboxSet', 'fusion-automation-e2b'), objects)
        self.assertIn(('HTTPRoute', 'fusion-http'), objects)

    def test_full_base_profile_configures_arm64_nas_mcp_e2b_and_gateway_api(self):
        objects = render_aliyun()
        self.assertIn(('Deployment', 'fusion-control-plane'), objects)
        self.assertIn(('Deployment', 'fusion-mcp-gateway'), objects)
        self.assertIn(('Deployment', 'lightrag-data-plane'), objects)
        self.assertIn(('StatefulSet', 'fusion-postgresql'), objects)
        self.assertIn(('StatefulSet', 'fusion-greptimedb'), objects)
        self.assertIn(('Deployment', 'fusion-otel-collector'), objects)
        self.assertNotIn(('Deployment', 'fusion-ministack'), objects)
        self.assertNotIn(('Deployment', 'fusion-maas-gateway'), objects)
        self.assertNotIn(('Deployment', 'fusion-embedding-runtime'), objects)
        self.assertNotIn(('Deployment', 'fusion-edge'), objects)
        self.assertFalse(any(kind == 'Ingress' for kind, _ in objects))

        for (kind, name), obj in objects.items():
            if kind == 'Service':
                self.assertEqual(obj['spec'].get('type', 'ClusterIP'), 'ClusterIP',
                                 'Service/%s 不应申请独立 CLB/NodePort' % name)

        route = objects[('HTTPRoute', 'fusion-http')]['spec']
        self.assertEqual(route['hostnames'], ['fusion.example.com'])
        self.assertEqual(route['parentRefs'], [
            {'name': 'fusion-alb-gateway', 'sectionName': 'https'},
            {'name': 'fusion-alb-gateway', 'sectionName': 'http'},
        ])
        self.assertEqual(route['rules'][0]['backendRefs'], [{'name': 'fusion-http', 'port': 8080}])

        mcp = objects[('Deployment', 'fusion-mcp-gateway')]
        self.assertEqual(mcp['spec']['replicas'], 1)
        self.assertEqual(mcp['spec']['template']['spec']['nodeSelector'], {'kubernetes.io/arch': 'amd64'})

        cp_spec = objects[('Deployment', 'fusion-control-plane')]['spec']['template']['spec']
        self.assertEqual(cp_spec['nodeSelector'], {'kubernetes.io/arch': 'amd64'})
        cp_args = cp_spec['containers'][0]['args']
        self.assertIn('-development-environment-storage-class=fusion-nas', cp_args)
        self.assertIn('-sandbox-runtime-class=gvisor', cp_args)
        self.assertIn('-task-sandbox-provider=e2b', cp_args)
        cp_env = {item['name']: item.get('value') for item in cp_spec['containers'][0]['env']}
        self.assertEqual(cp_env['FUSION_WORKSPACE_SOURCE_CSI_DRIVERS'], 'nasplugin.csi.alibabacloud.com')
        self.assertEqual(cp_env['FUSION_MANAGED_E2B_API_URL'], 'http://sandbox-manager.sandbox-system.svc.cluster.local:8080')
        self.assertEqual(cp_env['FUSION_MANAGED_E2B_DATA_PROXY_ADDR'], 'sandbox-gateway.sandbox-system.svc.cluster.local:7788')

        for pool_name in ('fusion-task-e2b', 'fusion-automation-e2b'):
            pool = objects[('SandboxSet', pool_name)]
            self.assertEqual(pool['spec']['replicas'], 1)
            self.assertEqual(pool['spec']['template']['spec']['nodeSelector'], {'kubernetes.io/arch': 'amd64'})
            self.assertEqual(pool['spec']['template']['spec']['runtimeClassName'], 'gvisor')

        swr_prefix = 'swr.cn-north-4.myhuaweicloud.com/skymythos-zh/'
        pg_img = objects[('StatefulSet', 'fusion-postgresql')]['spec']['template']['spec']['containers'][0]['image']
        gt_img = objects[('StatefulSet', 'fusion-greptimedb')]['spec']['template']['spec']['containers'][0]['image']
        otel_img = objects[('Deployment', 'fusion-otel-collector')]['spec']['template']['spec']['containers'][0]['image']
        cp_img = objects[('Deployment', 'fusion-control-plane')]['spec']['template']['spec']['containers'][0]['image']
        mcp_img = objects[('Deployment', 'fusion-mcp-gateway')]['spec']['template']['spec']['containers'][0]['image']
        lr_img = objects[('Deployment', 'lightrag-data-plane')]['spec']['template']['spec']['containers'][0]['image']
        lr_cfg = objects[('ConfigMap', 'lightrag-data-plane-config')]['data']
        self.assertEqual(lr_cfg['EMBEDDING_BINDING_HOST'], 'http://fusion-knowledge-model.fusion.svc:8083/internal/lightrag/v1')
        lr_env = {item['name']: item for item in objects[('Deployment', 'lightrag-data-plane')]['spec']['template']['spec']['containers'][0]['env']}
        self.assertEqual(
            lr_env['EMBEDDING_BINDING_API_KEY']['valueFrom']['secretKeyRef'],
            {'name': 'fusion-lightrag-auth', 'key': 'model-bridge-token'},
        )
        pool_img = objects[('SandboxSet', 'fusion-task-e2b')]['spec']['template']['spec']['containers'][0]['image']
        for img in (pg_img, gt_img, otel_img, cp_img, mcp_img, lr_img, pool_img):
            self.assertTrue(img.startswith(swr_prefix), '默认镜像应使用华为云 SWR 地址: %s' % img)
            self.assertIn('@sha256:', img, '默认镜像应锁定 @sha256 digest: %s' % img)
            self.assertNotIn('docker.io', img)
            self.assertNotIn('apigo-acr-registry', img)

        expected_pull_secrets = [{'name': 'fusion-swr-pull'}]
        self.assertEqual(objects[('ServiceAccount', 'fusion-runner')]['imagePullSecrets'], expected_pull_secrets)
        for workload in (
            ('Deployment', 'fusion-control-plane'),
            ('Deployment', 'fusion-mcp-gateway'),
            ('Deployment', 'lightrag-data-plane'),
            ('StatefulSet', 'fusion-postgresql'),
            ('StatefulSet', 'fusion-greptimedb'),
            ('Deployment', 'fusion-otel-collector'),
            ('SandboxSet', 'fusion-task-e2b'),
            ('SandboxSet', 'fusion-automation-e2b'),
        ):
            self.assertEqual(
                objects[workload]['spec']['template']['spec'].get('imagePullSecrets'),
                expected_pull_secrets,
                '%s 缺少 fusion-swr-pull' % (workload,),
            )

    def test_webhook_httproute_shares_same_alb_gateway(self):
        objects = render_aliyun(overrides={
            'httpRoute': {
                'hostnames': ['fusion.example.com'],
                'webhook': {
                    'enabled': True,
                    'hostnames': ['webhook.fusion.example.com'],
                },
            },
        })
        webhook_route = objects[('HTTPRoute', 'fusion-webhook')]['spec']
        self.assertEqual(webhook_route['hostnames'], ['webhook.fusion.example.com'])
        self.assertEqual(webhook_route['parentRefs'], [
            {'name': 'fusion-alb-gateway', 'sectionName': 'https'},
            {'name': 'fusion-alb-gateway', 'sectionName': 'http'},
        ])
        self.assertEqual(webhook_route['rules'][0]['backendRefs'], [{'name': 'fusion-control-plane', 'port': 8081}])

    def test_alb_gateway_example_defines_single_internet_alb_on_80_443(self):
        docs = [d for d in yaml.safe_load_all((ALIYUN_DIR / 'alb-gateway.example.yaml').read_text()) if d]
        by_kind = {d['kind']: d for d in docs}
        self.assertEqual(len(docs), 2)
        self.assertEqual(by_kind['AlbInstance']['spec']['config']['addressType'], 'Internet')
        gw = by_kind['Gateway']
        self.assertEqual(gw['spec']['gatewayClassName'], 'alb')
        self.assertEqual(gw['spec']['infrastructure']['parametersRef']['kind'], 'AlbInstance')
        ports = sorted(item['port'] for item in gw['spec']['listeners'])
        self.assertEqual(ports, [80, 443])

    def test_nfs_csi_and_server_node_local_overlay(self):
        objects = render_aliyun(extra_files=['values-nfs-csi.yaml', 'values-server-node-local.yaml'])
        cp_spec = objects[('Deployment', 'fusion-control-plane')]['spec']['template']['spec']
        self.assertIn('-development-environment-storage-class=fusion-nfs', cp_spec['containers'][0]['args'])
        cp_env = {item['name']: item.get('value') for item in cp_spec['containers'][0]['env']}
        self.assertEqual(cp_env['FUSION_WORKSPACE_SOURCE_CSI_DRIVERS'], 'nfs.csi.k8s.io')

        expected_claims = {
            ('StatefulSet', 'fusion-postgresql'): ('data', 'fusion-local-postgresql'),
            ('StatefulSet', 'fusion-greptimedb'): ('data', 'fusion-local-greptimedb'),
            ('Deployment', 'fusion-otel-collector'): ('quality-queue', 'fusion-local-otel-queue'),
            ('Deployment', 'lightrag-data-plane'): ('runtime', 'fusion-local-lightrag'),
        }
        for key, (vol_name, claim_name) in expected_claims.items():
            vols = {v['name']: v for v in objects[key]['spec']['template']['spec']['volumes']}
            self.assertEqual(vols[vol_name]['persistentVolumeClaim']['claimName'], claim_name)
        self.assertFalse(any(kind == 'PersistentVolumeClaim' for kind, _ in objects))

    def test_elastic_e2b_overlay_isolates_only_warm_pools(self):
        objects = render_aliyun(extra_files=['values-elastic-e2b.yaml'])
        for pool_name in ('fusion-task-e2b', 'fusion-automation-e2b'):
            pool = objects[('SandboxSet', pool_name)]
            self.assertEqual(pool['spec']['replicas'], 0)
            pod_spec = pool['spec']['template']['spec']
            self.assertEqual(pod_spec['nodeSelector'], {'kubernetes.io/arch': 'amd64', 'fusion.io/node-pool': 'elastic-e2b'})
            self.assertEqual(pod_spec['tolerations'], [{'key': 'fusion.io/workload', 'operator': 'Equal',
                                                        'value': 'elastic-e2b', 'effect': 'NoSchedule'}])

        for workload in (('Deployment', 'fusion-control-plane'),
                         ('Deployment', 'fusion-mcp-gateway'),
                         ('Deployment', 'lightrag-data-plane')):
            pod_spec = objects[workload]['spec']['template']['spec']
            self.assertEqual(pod_spec.get('tolerations') or [], [])

    def test_ip_access_overlay_exposes_loadbalancer_without_httproute(self):
        objects = render_aliyun(
            extra_files=['values-ip-access.yaml'],
            overrides={
                'publicURL': 'http://203.0.113.10:8080',
                'httpRoute': {'hostnames': []},
            },
        )
        self.assertEqual(objects[('Service', 'fusion-http')]['spec']['type'], 'LoadBalancer')
        for (kind, name), obj in objects.items():
            if kind == 'Service' and name != 'fusion-http':
                self.assertEqual(obj['spec'].get('type', 'ClusterIP'), 'ClusterIP')
        self.assertFalse(any(kind in ('HTTPRoute', 'Ingress') for kind, _ in objects))
        cp_args = objects[('Deployment', 'fusion-control-plane')]['spec']['template']['spec']['containers'][0]['args']
        self.assertIn('-sandbox-gateway-url=http://fusion-sandbox-gateway.fusion.svc:8083', cp_args)
        gw_args = objects[('Deployment', 'fusion-sandbox-gateway')]['spec']['template']['spec']['containers'][0]['args']
        self.assertIn('-insecure-cookie', gw_args)

    def test_builtin_embedding_uses_swr_digest_and_hf_mirror(self):
        objects = render_aliyun(
            overrides={
                'embedding': {
                    'enabled': True,
                    'apiKey': 'test-emb-key',
                },
                'lightrag': {
                    'embedding': {
                        'useBuiltin': True,
                        'model': 'BAAI/bge-m3',
                        'dimensions': 1024,
                    },
                },
            },
        )
        dep = objects[('Deployment', 'fusion-embedding-runtime')]
        pod_spec = dep['spec']['template']['spec']
        self.assertEqual(pod_spec.get('imagePullSecrets'), [{'name': 'fusion-swr-pull'}])
        container_img = pod_spec['containers'][0]['image']
        self.assertTrue(
            container_img.startswith('swr.cn-north-4.myhuaweicloud.com/skymythos-zh/fusion-embedding-runtime@sha256:'),
            '内置 Embedding 应使用华为云 SWR digest 镜像: %s' % container_img,
        )
        init_env = {item['name']: item.get('value') for item in pod_spec['initContainers'][0]['env']}
        self.assertTrue(init_env['MODEL_URL'].startswith('https://hf-mirror.com/'))

    def test_explicit_external_embedding_url_uses_secret_embedding_key(self):
        objects = render_aliyun(
            overrides={
                'lightrag': {
                    'embedding': {
                        'useBuiltin': False,
                        'baseURL': 'https://dashscope.aliyuncs.com/compatible-mode/v1',
                        'model': 'text-embedding-v4',
                        'dimensions': 1024,
                    },
                },
            },
        )
        lr_cfg = objects[('ConfigMap', 'lightrag-data-plane-config')]['data']
        self.assertEqual(lr_cfg['EMBEDDING_BINDING_HOST'], 'https://dashscope.aliyuncs.com/compatible-mode/v1')
        lr_env = {item['name']: item for item in objects[('Deployment', 'lightrag-data-plane')]['spec']['template']['spec']['containers'][0]['env']}
        self.assertEqual(
            lr_env['EMBEDDING_BINDING_API_KEY']['valueFrom']['secretKeyRef'],
            {'name': 'fusion-lightrag-auth', 'key': 'embedding-api-key'},
        )


if __name__ == '__main__':
    unittest.main(verbosity=2)
