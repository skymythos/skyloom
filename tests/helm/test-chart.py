#!/usr/bin/env python3
"""离线验证 Helm 三环境、连接分支及运行时资源合同。依赖 Helm、PyYAML。"""
import json
import copy
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest
from urllib.parse import urlsplit, unquote
import yaml

REPO_ROOT = Path(__file__).resolve().parents[2]
ROOT = REPO_ROOT / 'deploy' / 'helm'
CHART = ROOT / 'fusion-harness'
FIXTURE = CHART / 'ci/test-values.yaml'
HAS_GREPTIME_BUNDLE = (CHART / 'files/observability/collector-greptimedb.yaml').exists()


def render(values=None, profile=None, failure=False, upgrade=False):
    with tempfile.TemporaryDirectory() as temp:
        overrides = Path(temp) / 'overrides.json'
        overrides.write_text(json.dumps(values or {}))
        args = ['helm', 'template', 'fusion', str(CHART), '-n', 'chart-test', '-f', str(FIXTURE)]
        if profile:
            profile_file = (REPO_ROOT / 'tests' / 'e2e' / 'agents' / 'agents-e2e.yaml') if profile == 'agents-e2e' else (ROOT / 'environments' / f'{profile}.yaml')
            args += ['-f', str(profile_file)]
        args += ['-f', str(overrides)]
        if upgrade:
            args += ['--is-upgrade']
        result = subprocess.run(args, capture_output=True, text=True)
        if failure:
            if result.returncode == 0:
                raise AssertionError('无效配置未被拒绝')
            return result.stderr
        if result.returncode:
            raise AssertionError(result.stderr)
        return {(d['kind'], d['metadata']['name']): d for d in yaml.safe_load_all(result.stdout) if d}


def cloud_values():
    return {'images': {'controlPlane': 'registry.example/fusion@sha256:' + 'a'*64,
                       'runtime': 'registry.example/runtime@sha256:' + 'e'*64},
            'capabilityS3': {'existingSecret': 'capability-external'},
            'knowledge': {'s3': {'existingSecret': 'knowledge-external'}}}


def profile_values(profile):
    if profile == 'kubernetes':
        return cloud_values()
    if profile == 'agents-e2e':
        return {'automation': {}}
    return {}


def component_values():
    return yaml.safe_load((CHART / 'ci/components-values.yaml').read_text())


def cp(objects):
    return objects['Deployment', 'fusion-control-plane']['spec']['template']['spec']


def resource_amount(value):
    match = re.fullmatch(r'(\d+(?:\.\d+)?)(m|Ki|Mi|Gi|Ti)?', str(value))
    if not match:
        raise AssertionError(f'无法解析资源数量: {value}')
    factors = {'m': 0.001, 'Ki': 1024, 'Mi': 1024**2,
               'Gi': 1024**3, 'Ti': 1024**4, None: 1}
    return float(match[1]) * factors[match[2]]


class ChartTests(unittest.TestCase):
    def assert_im_transport(self, objects, port=8085, secret='fusion-control-plane-secrets'):
        gateway = objects['Deployment', 'fusion-sandbox-gateway']['spec']['template']['spec']['containers'][0]
        cp_env = {item['name']: item for item in cp(objects)['containers'][0]['env']}
        gateway_env = {item['name']: item for item in gateway['env']}
        self.assertEqual(cp_env['FUSION_IM_TRANSPORT_ENDPOINT']['value'],
                         f'http://fusion-sandbox-gateway:{port}')
        self.assertEqual(gateway_env['FUSION_IM_TRANSPORT_ADDRESS']['value'], f'0.0.0.0:{port}')
        reference = {'secretKeyRef': {'name': secret, 'key': 'sandbox-gateway-resolver-token'}}
        for env in (cp_env, gateway_env):
            self.assertEqual(env['FUSION_IM_TRANSPORT_TOKEN']['valueFrom'], reference)
            self.assertNotIn('value', env['FUSION_IM_TRANSPORT_TOKEN'])
        self.assertIn({'name': 'im-transport', 'containerPort': port}, gateway['ports'])
        service = objects['Service', 'fusion-sandbox-gateway']['spec']
        self.assertEqual(service.get('type', 'ClusterIP'), 'ClusterIP')
        self.assertIn({'name': 'im-transport', 'port': port, 'targetPort': 'im-transport'}, service['ports'])
        for flag in ('-address=0.0.0.0:8083', '-runner-address=0.0.0.0:8084',
                     '-control-plane-resolver=http://fusion-control-plane.chart-test.svc:8080'):
            self.assertIn(flag, gateway['args'])
        ingress = objects['NetworkPolicy', 'fusion-sandbox-gateway']['spec']['ingress']
        allowed = [rule for rule in ingress if any(
            item.get('port', 0) <= port <= item.get('endPort', item.get('port', 0))
            for item in rule.get('ports', []))]
        self.assertEqual(len(allowed), 1)
        self.assertEqual(allowed[0]['from'], [{'podSelector': {
            'matchLabels': {'app.kubernetes.io/name': 'fusion-control-plane'}}}])
        self.assertTrue(all(rule.get('ports') for rule in ingress))
        egress = objects['NetworkPolicy', 'fusion-sandbox-gateway']['spec']['egress']
        public_rules = [rule for rule in egress if any('ipBlock' in peer
                        for peer in rule.get('to', []))]
        self.assertEqual(public_rules, [{
            'to': [{'ipBlock': {'cidr': '0.0.0.0/0', 'except': [
                '10.0.0.0/8', '100.64.0.0/10', '127.0.0.0/8',
                '169.254.0.0/16', '172.16.0.0/12', '192.168.0.0/16']}}],
            'ports': [{'protocol': 'TCP', 'port': 443}],
        }])
        self.assertTrue(all(rule.get('to') for rule in egress))
        for (kind, name), item in objects.items():
            if kind == 'Service' and name != 'fusion-sandbox-gateway':
                self.assertFalse(any(p.get('targetPort') == 'im-transport'
                                     for p in item['spec']['ports']))
                if item['spec'].get('type', 'ClusterIP') != 'ClusterIP':
                    self.assertNotIn(port, [p['port'] for p in item['spec']['ports']])
            if kind in ('Ingress', 'HTTPRoute'):
                self.assertNotIn('im-transport', json.dumps(item))

    def test_im_transport_enabled_by_default_across_profiles(self):
        for profile in ('local', 'minikube', 'kubernetes'):
            with self.subTest(profile=profile):
                values = cloud_values() if profile == 'minikube' else profile_values(profile)
                self.assert_im_transport(render(values, profile))

    def test_im_transport_disabled_preserves_gateway_http_and_runner(self):
        objects = render({'gateway': {'imTransport': {'enabled': False}}})
        gateway = objects['Deployment', 'fusion-sandbox-gateway']['spec']['template']['spec']['containers'][0]
        for container in (cp(objects)['containers'][0], gateway):
            self.assertFalse(any(e['name'].startswith('FUSION_IM_TRANSPORT_') for e in container['env']))
        self.assertEqual(gateway['ports'], [{'name': 'http', 'containerPort': 8083},
                                           {'name': 'runner', 'containerPort': 8084}])
        service = objects['Service', 'fusion-sandbox-gateway']['spec']
        self.assertEqual({p['port'] for p in service['ports']}, {8083, 8084})
        self.assertIn('-address=0.0.0.0:8083', gateway['args'])
        self.assertIn('-runner-address=0.0.0.0:8084', gateway['args'])
        egress = objects['NetworkPolicy', 'fusion-sandbox-gateway']['spec']['egress']
        self.assertFalse(any('ipBlock' in peer for rule in egress
                             for peer in rule.get('to', [])))

    def test_im_transport_custom_port_excluded_from_compatibility_ranges(self):
        for port in (9095, 32768, 45000, 65535):
            with self.subTest(port=port):
                self.assert_im_transport(render({'gateway': {'imTransport': {'port': port}}}), port)

    def test_im_transport_existing_secret_and_missing_token(self):
        objects = render({'secrets': {'existingSecret': 'existing-internal', 'gatewayResolverToken': ''}})
        self.assert_im_transport(objects, secret='existing-internal')
        self.assertNotIn(('Secret', 'fusion-control-plane-secrets'), objects)
        self.assertIn('secrets.gatewayResolverToken', render(
            {'secrets': {'gatewayResolverToken': ''}}, failure=True))

    def test_im_transport_rejects_invalid_ports_and_env_overrides(self):
        for port in (0, 65536, '8085', 8083, 8084):
            with self.subTest(port=port):
                self.assertIn('imTransport', render(
                    {'gateway': {'imTransport': {'port': port}}}, failure=True))
        for name in ('FUSION_IM_TRANSPORT_ENDPOINT', 'FUSION_IM_TRANSPORT_TOKEN',
                     'FUSION_IM_TRANSPORT_ADDRESS'):
            with self.subTest(name=name):
                self.assertIn('不得覆盖 IM transport', render(
                    {'controlPlane': {'extraEnv': [{'name': name, 'value': ''}]}}, failure=True))

    def test_flow_schedule_uses_platform_configuration(self):
        objects = render()
        container = next(c for c in cp(objects)['containers'] if c['name'] == 'control-plane')
        env = {e['name']: e for e in container['env']}
        self.assertEqual(env['FUSION_AUTOMATION_ROUTINE_PRODUCER_IMAGE']['value'], container['image'])
        self.assertNotIn('FUSION_AUTOMATION_ROUTINE_NAMESPACE', env)
        self.assertIn('FUSION_POD_NAMESPACE', env)
        self.assertFalse(env['FUSION_SANDBOX_TOKEN_KEY']['valueFrom']['secretKeyRef'].get('optional', False))
        self.assertNotIn(('Secret', 'fusion-automation-control-plane'), objects)
        # 只读取旧密钥以保留已有 Webhook，不再依赖单独部署调度镜像和根密钥。
        legacy = env['FUSION_AUTOMATION_ROUTINE_INGRESS_SECRET']['valueFrom']['secretKeyRef']
        self.assertEqual(legacy['key'], 'routine-ingress-secret')
        self.assertTrue(legacy['optional'])

    def test_minikube_uses_external_storage_and_persistent_nfs_claims(self):
        objects = render(cloud_values(), 'minikube')
        self.assertNotIn(('Deployment', 'fusion-ministack'), objects)
        args = cp(objects)['containers'][0]['args']
        self.assertIn('-development-environment-storage-class=fusion-nfs', args)
        self.assertIn('-sandbox-gateway-url=https://harness.example.com', args)
        self.assertNotIn('-insecure-cookie', args)
        gateway = objects['Deployment', 'fusion-sandbox-gateway']['spec']['template']['spec']
        self.assertNotIn('-insecure-cookie', gateway['containers'][0]['args'])
        claims = [item for (kind, _), item in objects.items()
                  if kind == 'PersistentVolumeClaim']
        self.assertTrue(claims)
        for claim in claims:
            self.assertEqual(claim['spec']['storageClassName'], 'fusion-nfs')
            self.assertEqual(claim['metadata']['annotations']['helm.sh/resource-policy'], 'keep')
        stateful_names = ('fusion-postgresql', 'fusion-greptimedb') if HAS_GREPTIME_BUNDLE else ('fusion-postgresql',)
        for name in stateful_names:
            workload = objects['StatefulSet', name]
            self.assertEqual(workload['spec']['persistentVolumeClaimRetentionPolicy'],
                             {'whenDeleted': 'Retain', 'whenScaled': 'Retain'})
            for claim in workload['spec']['volumeClaimTemplates']:
                self.assertEqual(claim['spec']['storageClassName'], 'fusion-nfs')
        if not HAS_GREPTIME_BUNDLE:
            self.assertNotIn(('StatefulSet', 'fusion-greptimedb'), objects)
            self.assertNotIn(('NetworkPolicy', 'fusion-greptimedb'), objects)
        env = {item['name']: item for item in cp(objects)['containers'][0]['env']}
        self.assertEqual(env['FUSION_PUBLIC_BASE_URL']['value'], 'https://harness.example.com')
        self.assertEqual(env['FUSION_WEBHOOK_ADDRESS']['value'], '0.0.0.0:8081')
        self.assertNotIn('FUSION_WEBHOOK_PUBLIC_BASE_URL', env)
        ports = {port['name']: port for port in objects['Service', 'fusion-control-plane']['spec']['ports']}
        self.assertEqual((ports['webhook']['port'], ports['webhook']['targetPort']), (8081, 'webhook'))
        self.assertEqual(env['FUSION_CAPABILITY_S3_ENDPOINT']['valueFrom']['secretKeyRef']['name'],
                         'capability-external')
        self.assertEqual(env['FUSION_RUNTIME_SNAPSHOT_S3_ENDPOINT']['valueFrom']['secretKeyRef']['name'],
                         'capability-external')
        self.assertEqual(env['FUSION_RUNTIME_SNAPSHOT_S3_PREFIX']['value'], 'runtime-snapshots')

        override_values = cloud_values()
        override_values['runtimeSnapshotS3'] = {'existingSecret': 'snapshot-external'}
        override_objects = render(override_values, 'minikube')
        override_env = {item['name']: item for item in cp(override_objects)['containers'][0]['env']}
        self.assertEqual(override_env['FUSION_RUNTIME_SNAPSHOT_S3_ENDPOINT']['valueFrom']['secretKeyRef']['name'],
                         'snapshot-external')

    def test_minikube_gateway_terminates_https_with_external_certificate(self):
        path = ROOT.parent / 'prerequisites/local-minikube-gateway.yaml'
        objects = {(item['kind'], item['metadata']['name']): item
                   for item in yaml.safe_load_all(path.read_text()) if item}
        gateway = objects['Gateway', 'fusion-gateway']
        self.assertEqual(gateway['metadata']['namespace'], 'fusion')
        listeners = {item['name']: item for item in gateway['spec']['listeners']}
        expected_hosts = {
            'http': ('HTTP', 80, 'harness.example.com'),
            'https': ('HTTPS', 443, 'harness.example.com'),
            'maas-http': ('HTTP', 80, 'maas.example.com'),
            'maas-https': ('HTTPS', 443, 'maas.example.com'),
            'models-http': ('HTTP', 80, 'models.example.com'),
            'models-https': ('HTTPS', 443, 'models.example.com'),
        }
        self.assertEqual(set(listeners), set(expected_hosts))
        for name, (protocol, port, hostname) in expected_hosts.items():
            listener = listeners[name]
            self.assertEqual((listener['protocol'], listener['port']), (protocol, port))
            self.assertEqual(listener['hostname'], hostname)
            self.assertEqual(listener['allowedRoutes']['namespaces']['from'], 'Same')
            if protocol == 'HTTPS':
                self.assertEqual(listener['tls'], {
                    'mode': 'Terminate',
                    'certificateRefs': [{'group': '', 'kind': 'Secret', 'name': 'fusion-gateway-tls'}],
                })
        self.assertFalse(any(kind == 'Secret' for kind, _ in objects))

    def test_minikube_gateway_nodeports_and_routes_preserve_both_listeners(self):
        path = ROOT.parent / 'prerequisites/local-minikube-gateway.yaml'
        objects = {(item['kind'], item['metadata']['name']): item
                   for item in yaml.safe_load_all(path.read_text()) if item}
        service = objects['EnvoyProxy', 'fusion-minikube']['spec']['provider']['kubernetes']['envoyService']
        self.assertEqual(service['type'], 'NodePort')
        self.assertEqual(service['externalTrafficPolicy'], 'Cluster')
        ports = service['patch']['value']['spec']['ports']
        self.assertEqual({item['name']: (item['port'], item['targetPort'], item['nodePort'], item['protocol'])
                          for item in ports},
                         {'http': (80, 10080, 30080, 'TCP'), 'https': (443, 10443, 30443, 'TCP')})
        route = objects['HTTPRoute', 'fusion-console']['spec']
        self.assertEqual(route['hostnames'], ['harness.example.com'])
        self.assertEqual(route['parentRefs'], [
            {'name': 'fusion-gateway', 'sectionName': 'http'},
            {'name': 'fusion-gateway', 'sectionName': 'https'},
        ])
        rules = {item['matches'][0]['path']['value']: item for item in route['rules']}
        self.assertEqual(set(rules), {'/api/v1/machines/connect', '/'})
        self.assertEqual(rules['/api/v1/machines/connect']['timeouts'],
                         {'request': '0s', 'backendRequest': '0s'})
        self.assertEqual(rules['/']['timeouts'], {'request': '3600s', 'backendRequest': '3600s'})
        for rule in rules.values():
            self.assertEqual(rule['backendRefs'], [{'name': 'fusion-control-plane', 'port': 8080}])
        maas_console = objects['HTTPRoute', 'fusion-maas-console']['spec']
        self.assertEqual(maas_console['hostnames'], ['maas.example.com'])
        self.assertEqual(maas_console['parentRefs'], [
            {'name': 'fusion-gateway', 'sectionName': 'maas-http'},
            {'name': 'fusion-gateway', 'sectionName': 'maas-https'},
        ])
        self.assertEqual(maas_console['rules'][0]['backendRefs'],
                         [{'name': 'lyra-ai-gateway-control-plane', 'port': 18888}])
        maas_models = objects['HTTPRoute', 'fusion-maas-models']['spec']
        self.assertEqual(maas_models['hostnames'], ['models.example.com'])
        self.assertEqual(maas_models['parentRefs'], [
            {'name': 'fusion-gateway', 'sectionName': 'models-http'},
            {'name': 'fusion-gateway', 'sectionName': 'models-https'},
        ])
        self.assertEqual(maas_models['rules'][0]['backendRefs'],
                         [{'name': 'lyra-ai-gateway-gateway', 'port': 8080}])

    def test_all_container_budgets_allow_overcommit_and_keep_large_limits(self):
        values = component_values()
        values.update({
            'mcpGateway': {'enabled': True, 'existingSecret': 'gateway-secret'},
            'sandbox': {
                'runtimeClass': 'default',
            },
        })
        local = render(values, 'local')
        values.update(cloud_values())
        values['sandbox']['publicGateway'] = False
        values.update({
            'publicURL': 'https://fusion.example.com',
            'httpRoute': {
                'enabled': True,
                'hostnames': ['fusion.example.com'],
                'parentRefs': [{'name': 'fusion-alb-gateway', 'sectionName': 'https'}],
                'preview': {
                    'enabled': True,
                    'hostnames': ['*.preview.fusion.example.com'],
                },
            },
            'gateway': {
                'topology': 'split',
                'ingress': {'enabled': True, 'existingSecret': 'gw-ingress-secret', 'consoleHost': 'fusion.example.com'},
                'egress': {'enabled': True, 'existingSecret': 'gw-egress-secret'},
            },
        })
        cloud = render(values, 'kubernetes')
        self.assertIn(('Deployment', 'fusion-sandbox-gateway'), local)
        self.assertNotIn(('Deployment', 'fusion-edge'), cloud)
        self.assertIn(('Deployment', 'fusion-gateway-ingress'), cloud)
        self.assertIn(('Deployment', 'fusion-gateway-egress'), cloud)
        for profile, objects in [('local', local), ('kubernetes-gateway-api', cloud)]:
            self.assertNotIn(('DaemonSet', 'fusion-writer-seccomp'), objects)
            self.assertIn(('Deployment', 'fusion-mcp-gateway'), objects)
            self.assertEqual(cp(objects)['containers'][0]['resources']['limits'],
                             {'cpu': '4', 'memory': '5Gi'})
            embedding = objects['Deployment', 'fusion-embedding-runtime']['spec']['template']['spec']
            self.assertEqual(embedding['containers'][0]['resources']['limits'],
                             {'cpu': '4', 'memory': '8Gi'})
            for (kind, name), obj in objects.items():
                if kind not in ('Deployment', 'StatefulSet', 'DaemonSet', 'Job'):
                    continue
                pod = obj['spec']['template']['spec']
                for container in pod.get('containers', []) + pod.get('initContainers', []):
                    for resource, minimum in [('cpu', 2), ('memory', 4 * 1024**3)]:
                        with self.subTest(profile=profile, workload=name,
                                          container=container['name'], resource=resource):
                            budget = container.get('resources', {})
                            self.assertIn(resource, budget.get('limits', {}))
                            self.assertIn(resource, budget.get('requests', {}))
                            limit = resource_amount(budget['limits'][resource])
                            request = resource_amount(budget['requests'][resource])
                            self.assertGreaterEqual(limit, minimum)
                            self.assertGreater(request, 0)
                            self.assertLess(request, limit)

    def test_ministack_bucket_metadata_uses_persistent_volume(self):
        for profile in ('local', 'agents-e2e'):
            with self.subTest(profile=profile):
                values = component_values() if profile == 'local' else profile_values(profile)
                objects = render(values, profile)
                deployment = objects['Deployment', 'fusion-ministack']['spec']
                self.assertEqual(deployment['strategy']['type'], 'Recreate')
                spec = deployment['template']['spec']
                container = spec['containers'][0]
                env = {item['name']: item.get('value') for item in container['env']}
                self.assertEqual(env['S3_PERSIST'], '1')
                self.assertEqual(env.get('PERSIST_STATE'), '1')
                self.assertEqual(env.get('STATE_DIR'), '/tmp/ministack-data/state')
                mount = next(item for item in container['volumeMounts']
                             if item['mountPath'] == '/tmp/ministack-data')
                volume = next(item for item in spec['volumes'] if item['name'] == mount['name'])
                self.assertEqual(volume['persistentVolumeClaim']['claimName'], 'fusion-ministack-data')

    def test_mcp_gateway_pins_sse_get_and_post_to_same_replica(self):
        objects = render({'mcpGateway': {'enabled': True, 'existingSecret': 'gateway-secret',
                                         'replicas': 2}})
        service = objects['Service', 'fusion-mcp-gateway']['spec']
        self.assertEqual(service['sessionAffinity'], 'ClientIP')
        self.assertEqual(service['sessionAffinityConfig']['clientIP']['timeoutSeconds'], 3600)
        self.assertEqual(objects['Deployment', 'fusion-mcp-gateway']['spec']['replicas'], 2)

    def test_mcp_gateway_requires_secrets_and_connects_to_database(self):
        self.assertIn('mcpGateway.existingSecret is required',
                      render({'mcpGateway': {'enabled': True}}, failure=True))
        objects = render({'mcpGateway': {'enabled': True, 'existingSecret': 'gateway-secret',
                                         'nodeSelector': {'kubernetes.io/arch': 'arm64'},
                                         'tolerations': [{'key': 'dedicated', 'operator': 'Equal',
                                                          'value': 'mcp', 'effect': 'NoSchedule'}]}})
        gateway = objects['Deployment', 'fusion-mcp-gateway']['spec']['template']['spec']
        self.assertEqual(gateway['nodeSelector'], {'kubernetes.io/arch': 'arm64'})
        self.assertEqual(gateway['tolerations'], [{'key': 'dedicated', 'operator': 'Equal',
                                                   'value': 'mcp', 'effect': 'NoSchedule'}])
        self.assertFalse(gateway['automountServiceAccountToken'])
        env = {e['name']: e for e in gateway['containers'][0]['env']}
        for variable, key in [('FUSION_MCP_GATEWAY_TOKEN', 'management-token'),
                              ('FUSION_MCP_GATEWAY_ENCRYPTION_KEY', 'encryption-key')]:
            self.assertEqual(env[variable]['valueFrom']['secretKeyRef'],
                             {'name': 'gateway-secret', 'key': key})
        cp_env = {e['name']: e for e in cp(objects)['containers'][0]['env']}
        self.assertEqual(cp_env['FUSION_MCP_GATEWAY_URL']['value'],
                         env['FUSION_MCP_GATEWAY_URL']['value'])
        self.assertEqual(cp_env['FUSION_MCP_GATEWAY_TOKEN']['valueFrom']['secretKeyRef'],
                         env['FUSION_MCP_GATEWAY_TOKEN']['valueFrom']['secretKeyRef'])
        policy = objects['NetworkPolicy', 'fusion-postgresql']['spec']['ingress'][0]
        selectors = [v['podSelector']['matchLabels'] for v in policy['from'] if 'podSelector' in v]
        self.assertIn({'app.kubernetes.io/name': 'fusion-mcp-gateway'}, selectors)
        objects = render({'mcpGateway': {'enabled': True, 'existingSecret': 'gateway-secret',
                                         'databaseExistingSecret': 'gateway-database'}})
        env = objects['Deployment', 'fusion-mcp-gateway']['spec']['template']['spec']['containers'][0]['env']
        database = next(e for e in env if e['name'] == 'FUSION_MCP_GATEWAY_DATABASE_URL')
        self.assertEqual(database['valueFrom']['secretKeyRef'],
                         {'name': 'gateway-database', 'key': 'database-url'})

    def test_mcp_gateway_disabled_preserves_existing_install(self):
        objects = render()
        self.assertNotIn(('Deployment', 'fusion-mcp-gateway'), objects)
        self.assertNotIn(('Deployment', 'fusion-lark-mcp'), objects)
        env = {e['name'] for e in cp(objects)['containers'][0]['env']}
        self.assertNotIn('FUSION_MCP_GATEWAY_URL', env)
        policy = objects['NetworkPolicy', 'fusion-postgresql']['spec']['ingress'][0]
        self.assertNotIn({'podSelector': {'matchLabels': {'app.kubernetes.io/name': 'fusion-mcp-gateway'}}},
                         policy['from'])

    def test_lark_mcp_renders_behind_mcp_gateway_without_prestop(self):
        objects = render({'mcpGateway': {'enabled': True, 'existingSecret': 'gateway-secret'}})
        self.assertIn(('Deployment', 'fusion-lark-mcp'), objects)
        self.assertIn(('Service', 'fusion-lark-mcp'), objects)
        self.assertIn(('NetworkPolicy', 'fusion-lark-mcp'), objects)
        lark_ctr = objects['Deployment', 'fusion-lark-mcp']['spec']['template']['spec']['containers'][0]
        self.assertEqual(lark_ctr['command'], ['/fusion-lark-mcp'])
        self.assertNotIn('lifecycle', lark_ctr)
        gw_env = {e['name']: e.get('value') for e in objects['Deployment', 'fusion-mcp-gateway']['spec']['template']['spec']['containers'][0]['env']}
        self.assertEqual(gw_env.get('FUSION_MCP_LARK_URL'), 'http://fusion-lark-mcp.chart-test.svc:8094/mcp')
        cp_env = {e['name']: e.get('value') for e in cp(objects)['containers'][0]['env']}
        self.assertEqual(cp_env.get('FUSION_CONTROL_PLANE_INTERNAL_URL'), 'http://fusion-control-plane.chart-test.svc:8080')

    def test_sandbox_manager_can_fence_lifecycle_resources(self):
        resources = {
            ('', 'secrets'),
            ('', 'services'),
            ('', 'persistentvolumeclaims'),
            ('agents.x-k8s.io', 'sandboxes'),
            ('networking.k8s.io', 'networkpolicies'),
        }
        for profile in ('local', 'kubernetes', 'agents-e2e'):
            with self.subTest(profile=profile):
                objects = render(profile_values(profile), profile)
                role = objects['Role', 'fusion-sandbox-manager']
                granted = {(group, resource, verb)
                           for rule in role['rules']
                           for group in rule['apiGroups']
                           for resource in rule['resources']
                           for verb in rule['verbs']}
                # 生命周期锁以 CAS 写入上述资源的版本；缺任一权限都会阻断停止。
                for group, resource in resources:
                    self.assertIn((group, resource, 'patch'), granted)
                binding = objects['RoleBinding', 'fusion-control-plane-sandbox-manager']
                self.assertEqual(binding['roleRef']['name'], role['metadata']['name'])
                self.assertIn({'kind': 'ServiceAccount', 'name': 'fusion-control-plane',
                               'namespace': 'chart-test'}, binding['subjects'])

    def test_native_machine_routes_disabled_in_all_profiles(self):
        for profile in ('local', 'kubernetes', 'agents-e2e'):
            with self.subTest(profile=profile):
                objects = render(profile_values(profile), profile)
                deployment = objects['Deployment', 'fusion-control-plane']
                self.assertEqual(deployment['spec']['replicas'], 1)
                container = cp(objects)['containers'][0]
                self.assertFalse(any(arg.startswith('-sandbox-node-host=') for arg in container['args']))
                env = {item['name']: item.get('value') for item in container['env']}
                self.assertNotIn('FUSION_NATIVE_MACHINES_ENABLED', env)
                self.assertNotIn('FUSION_MACHINE_DOWNLOAD_DIR', env)
                self.assertFalse(any(mount['mountPath'] == '/app/machine-downloads'
                                     for mount in container['volumeMounts']))

    def test_project_preview_uses_console_ingress(self):
        objects = render({'ingress': {'enabled': True, 'host': 'console.example.com'}})
        env = {item['name']: item for item in cp(objects)['containers'][0]['env']}
        self.assertNotIn('FUSION_PREVIEW_BASE_URL', env)
        self.assertNotIn('FUSION_PREVIEW_MODE', env)
        ingress = objects['Ingress', 'fusion-http']
        hosts = [rule['host'] for rule in ingress['spec']['rules']]
        self.assertEqual(hosts, ['console.example.com'])
        self.assertEqual(ingress['metadata']['annotations']['nginx.ingress.kubernetes.io/proxy-body-size'], '40m')
        custom = render({'ingress': {'enabled': True, 'host': 'console.example.com', 'annotations': {'nginx.ingress.kubernetes.io/proxy-body-size': '64m'}}})
        self.assertEqual(custom['Ingress', 'fusion-http']['metadata']['annotations']['nginx.ingress.kubernetes.io/proxy-body-size'], '64m')

    def test_control_plane_timezone_sets_tz(self):
        default = {item['name']: item for item in cp(render({}))['containers'][0]['env']}
        self.assertEqual(default['TZ']['value'], 'UTC')
        objects = render({'controlPlane': {'timezone': 'Asia/Shanghai'}})
        env = {item['name']: item for item in cp(objects)['containers'][0]['env']}
        self.assertEqual(env['TZ']['value'], 'Asia/Shanghai')

    def test_skill_materializer_contract(self):
        for profile in ('local', 'kubernetes'):
            selected = cloud_values() if profile != 'local' else {'images': cloud_values()['images']}
            args = cp(render(selected, profile))['containers'][0]['args']
            self.assertEqual([x for x in args if x.startswith('-capability-materializer-image=')],
                             ['-capability-materializer-image=' + selected['images']['controlPlane']])
            custom = 'registry.example/materializer@sha256:' + 'c' * 64
            selected['images']['capabilityMaterializer'] = custom
            self.assertIn('-capability-materializer-image=' + custom,
                          cp(render(selected, profile))['containers'][0]['args'])
            for invalid in ('registry.example/materializer:latest', 'registry.example/materializer@sha256:bad'):
                selected['images']['capabilityMaterializer'] = invalid
                self.assertIn('capabilityMaterializer', render(selected, profile, failure=True))
            selected['images']['capabilityMaterializer'] = ''
            for arg in ('-capability-materializer-image=bad', '--capability-materializer-image', '-capability-materializer-image'):
                selected['controlPlane'] = {'extraArgs': [arg]}
                self.assertIn('extraArgs', render(selected, profile, failure=True))
        self.assertIn('capabilityMaterializer', render({'images': {'controlPlane': 'fusion:local'}}, 'local', failure=True))

    def test_runtime_image_contract(self):
        for profile in ('local', 'kubernetes'):
            selected = cloud_values() if profile != 'local' else {'images': cloud_values()['images']}
            images = selected['images']
            args = cp(render(selected, profile))['containers'][0]['args']
            self.assertEqual([x for x in args if x.startswith('-runner-image=')],
                             ['-runner-image=' + images['runtime']])
            # 开发机默认复用运行时镜像；单独填写时使用填写的值。
            self.assertIn('-development-environment-image=' + images['runtime'], args)
            separate = copy.deepcopy(selected)
            separate['images']['developmentEnvironment'] = 'registry.example/development@sha256:' + 'b'*64
            self.assertIn('-development-environment-image=' + separate['images']['developmentEnvironment'],
                          cp(render(separate, profile))['containers'][0]['args'])
            for invalid in ('registry.example/runtime:latest', 'registry.example/runtime@sha256:bad'):
                bad = copy.deepcopy(selected)
                bad['images']['runtime'] = invalid
                self.assertIn('images.runtime', render(bad, profile, failure=True))
            bad = copy.deepcopy(selected)
            bad['images']['runtime'] = images['controlPlane']
            self.assertIn('images.runtime', render(bad, profile, failure=True))
            bad = copy.deepcopy(selected)
            bad['images']['developmentEnvironment'] = images['controlPlane']
            self.assertIn('images.developmentEnvironment', render(bad, profile, failure=True))
            for arg in ('-runner-image=x', '--runner-image'):
                bad = copy.deepcopy(selected)
                bad['controlPlane'] = {'extraArgs': [arg]}
                self.assertIn('runner-image', render(bad, profile, failure=True))

    def test_ssh_gateway_is_not_rendered(self):
        for profile in ('local', 'kubernetes', 'agents-e2e'):
            with self.subTest(profile=profile):
                objects = render(profile_values(profile), profile)
                self.assertFalse(any('ssh-gateway' in name for _, name in objects))
                container = cp(objects)['containers'][0]
                self.assertFalse(any(item['name'].startswith('FUSION_SSH_') for item in container['env']))
                self.assertFalse(any(port['name'] == 'ssh-authorize' for port in container['ports']))
                self.assertFalse(any(port['name'] == 'ssh-authorize' for port in objects['Service', 'fusion-control-plane']['spec']['ports']))
        self.assertIn('sshGateway', render({'sshGateway': {'enabled': True}}, failure=True))
        legacy = cp(render({'sandbox': {'nodeHost': '127.0.0.1'}}))['containers'][0]
        self.assertFalse(any(arg.startswith('-sandbox-node-host=') for arg in legacy['args']))

    def test_builtin_embedding_bootstrap_uses_runtime_secret(self):
        values = component_values()
        for profile in ('local', 'kubernetes'):
            for secret in ('', 'existing-embedding-key'):
                selected = copy.deepcopy(values)
                if profile != 'local':
                    selected.update(cloud_values())
                if secret:
                    selected['embedding']['apiKey'] = ''
                    selected['embedding']['existingSecret'] = secret
                objects = render(selected, profile)
                env = {x['name']: x for x in cp(objects)['containers'][0]['env']}
                self.assertEqual(env['FUSION_BUILTIN_EMBEDDING_BASE_URL']['value'],
                                 'http://fusion-embedding-runtime.chart-test.svc:8080/v1')
                runtime_env = objects['Deployment', 'fusion-embedding-runtime']['spec']['template']['spec']['containers'][0]['env']
                runtime_key = next(x for x in runtime_env if x['name'] == 'EMBEDDING_API_KEY')
                self.assertEqual(env['FUSION_BUILTIN_EMBEDDING_API_KEY']['valueFrom'], runtime_key['valueFrom'])
                self.assertNotIn('value', env['FUSION_BUILTIN_EMBEDDING_API_KEY'])
        for selected in ({}, {'embedding': {'bootstrapGateway': False}}, {'embedding': {'enabled': False}}):
            if selected.get('embedding', {}).get('bootstrapGateway') is False:
                selected = {**values, 'embedding': {**values['embedding'], 'bootstrapGateway': False}}
            objects = render(selected)
            self.assertFalse(any(x['name'].startswith('FUSION_BUILTIN_EMBEDDING_') for x in cp(objects)['containers'][0]['env']))

    def test_local_clone_dns_and_lightrag_data_plane_contract(self):
        objects = render(component_values(), 'local')
        self.assertEqual(cp(objects)['containers'][0]['args'].count(
            '-git-clone-dns-over-https=https://1.1.1.1/dns-query'), 1)
        config = objects['ConfigMap', 'lightrag-data-plane-config']['data']
        for key, expected in {
            'LIGHTRAG_KV_STORAGE': 'PGKVStorage',
            'LIGHTRAG_DOC_STATUS_STORAGE': 'PGDocStatusStorage',
            'LIGHTRAG_VECTOR_STORAGE': 'PGVectorStorage',
            'LIGHTRAG_GRAPH_STORAGE': 'PGTableGraphStorage',
            'EMBEDDING_MODEL': 'BAAI/bge-m3',
            'EMBEDDING_DIM': '1024',
            'FUSION_NAMESPACE_GATEWAY_ENABLED': 'true',
            'WHITELIST_PATHS': '/health',
        }.items():
            self.assertEqual(config[key], expected)
        self.assertEqual(objects['Service', 'lightrag-data-plane']['spec'].get('type', 'ClusterIP'), 'ClusterIP')
        env = objects['Deployment', 'lightrag-data-plane']['spec']['template']['spec']['containers'][0]['env']
        bridge_ref = next(x for x in env if x['name'] == 'LLM_BINDING_API_KEY')['valueFrom']['secretKeyRef']
        cp_ref = next(x for x in cp(objects)['containers'][0]['env'] if x['name'] == 'FUSION_LIGHTRAG_MODEL_BRIDGE_TOKEN')['valueFrom']['secretKeyRef']
        self.assertEqual(bridge_ref, cp_ref)
        seed_init = next(
            x for x in objects['Deployment', 'lightrag-data-plane']['spec']['template']['spec']['initContainers']
            if x['name'] == 'seed-tiktoken-cache'
        )
        self.assertEqual(seed_init['image'], component_values()['lightrag']['image'])
        self.assertEqual(seed_init['volumeMounts'], [{'name': 'runtime', 'mountPath': '/mnt/data'}])
        values = component_values()
        values['lightrag']['vlm'] = {'enabled': True, 'baseURL': 'https://vlm.example/v1', 'model': 'test-vlm', 'apiKey': 'fixture-only'}
        config = render(values)['ConfigMap', 'lightrag-data-plane-config']['data']
        self.assertEqual(config['VLM_LLM_BINDING'], 'openai')

    def test_local_delivery_requires_lightrag(self):
        objects = render({}, 'local')
        self.assertIn(('Deployment', 'lightrag-data-plane'), objects)
        self.assertIn('当前交付配置要求 LightRAG',
                      render({'lightrag': {'enabled': False}}, 'local', failure=True))
        self.assertIn('lightrag.orgId',
                      render({'lightrag': {'orgId': ''}}, 'local', failure=True))
        self.assertNotIn(('Deployment', 'lightrag-data-plane'),
                         render({'lightrag': {'required': False, 'enabled': False}}, 'local'))
        self.assertNotIn(('Deployment', 'lightrag-data-plane'), render())

    def test_local_entrypoint_enforces_required_after_private_values(self):
        with tempfile.TemporaryDirectory() as temp:
            private = Path(temp) / 'private.yaml'
            private.write_text('lightrag: {required: false, enabled: false}\n')
            helm = Path(temp) / 'helm'
            helm.write_text('#!/bin/sh\nprintf "%s\\n" "$@" > "$HELM_ARGS"\nexit 17\n')
            helm.chmod(0o755)
            kubectl = Path(temp) / 'kubectl'
            kubectl.write_text('#!/bin/sh\nexit 0\n')
            kubectl.chmod(0o755)
            args_file = Path(temp) / 'helm-args'
            env = dict(os.environ, PATH=temp + ':' + os.environ['PATH'], HELM_ARGS=str(args_file))
            result = subprocess.run(['bash', str(ROOT / 'deploy-local.sh'), str(private)],
                                    env=env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 17)
            args = args_file.read_text().splitlines()
            self.assertGreater(args.index('lightrag.required=true'), args.index(str(private)))

    def test_agents_e2e_profile_runs_only_agent_workloads(self):
        objects = render(profile_values('agents-e2e'), 'agents-e2e')
        for name in ('fusion-control-plane', 'fusion-ministack'):
            self.assertIn(('Deployment', name), objects)
        self.assertIn(('StatefulSet', 'fusion-postgresql'), objects)
        names = ' '.join(name for _, name in objects)
        for absent in ('mem0', 'lightrag', 'embedding', 'greptimedb', 'otel-collector', 'fusion-worker'):
            self.assertNotIn(absent, names)
        env = {x['name']: x.get('value') for x in cp(objects)['containers'][0]['env']}
        self.assertEqual(env['FUSION_PUBLIC_BASE_URL'], 'http://localhost:18080')
        self.assertEqual(env['FUSION_AUTOMATION_ENABLED'], 'true')
        self.assertEqual(env['FUSION_AUTOMATION_SANDBOXES_PER_WORKSPACE'], '4')

    def test_lark_open_base_url_is_only_set_for_agents_e2e(self):
        for profile in ('local', 'kubernetes', 'agents-e2e'):
            with self.subTest(profile=profile):
                env = {x['name']: x.get('value') for x in cp(render(profile_values(profile), profile))['containers'][0]['env']}
                if profile == 'agents-e2e':
                    self.assertEqual(env['FUSION_LARK_OPEN_BASE_URL'], 'http://fake-lark.fusion.svc.cluster.local:8080')
                else:
                    self.assertNotIn('FUSION_LARK_OPEN_BASE_URL', env)

    def test_automation_runs_each_run_in_its_own_sandbox(self):
        # 没有长期运行的 Worker：控制面不需要 Worker 地址表，Chart 不渲染 Worker 的 Deployment、Service、PVC 和 Secret。
        # agents-e2e 把 lostGrace 调短为 45s，场景 sandbox-lost 不用等 2 分钟；其他环境使用默认值。
        for values, profile, lost_grace in ((profile_values('agents-e2e'), 'agents-e2e', '45s'), (cloud_values(), 'kubernetes', '2m'), (component_values(), None, '2m')):
            with self.subTest(profile=profile):
                objects = render(values, profile)
                text = json.dumps(list(objects.values()))
                for absent in ('fusion-worker', 'FUSION_AUTOMATION_WORKERS_JSON', 'FUSION_AUTOMATION_WORKSPACE_ID', 'FUSION_AUTOMATION_WORKER_TOKEN'):
                    self.assertNotIn(absent, text)
                env = {x['name']: x.get('value') for x in cp(objects)['containers'][0]['env']}
                self.assertEqual((env['FUSION_AUTOMATION_ENABLED'], env['FUSION_AUTOMATION_SANDBOXES_PER_WORKSPACE'], env['FUSION_AUTOMATION_SANDBOX_START_TIMEOUT'], env['FUSION_AUTOMATION_SANDBOX_LOST_GRACE'], env['FUSION_AUTOMATION_SANDBOX_MAX_LIFETIME']), ('true', '4', '5m', lost_grace, '6h'))
        objects = render({'automation': {'sandbox': {'maxPerWorkspace': 2, 'startTimeout': '90s', 'lostGrace': '1m', 'maxLifetime': '2h'}}})
        env = {x['name']: x.get('value') for x in cp(objects)['containers'][0]['env']}
        self.assertEqual((env['FUSION_AUTOMATION_SANDBOXES_PER_WORKSPACE'], env['FUSION_AUTOMATION_SANDBOX_START_TIMEOUT']), ('2', '90s'))
        # 只有控制面能访问 Run Sandbox 的 Worker；任务 Sandbox 的策略不选中 Run Sandbox。
        policy = objects['NetworkPolicy', 'fusion-agent-run-sandbox']['spec']
        self.assertEqual(policy['podSelector'], {'matchLabels': {'fusion.io/sandbox-purpose': 'agent-run'}})
        self.assertEqual(policy['ingress'][0], {'from': [{'podSelector': {'matchLabels': {'app.kubernetes.io/name': 'fusion-control-plane'}}}], 'ports': [{'protocol': 'TCP', 'port': 8081}]})
        runner = objects['NetworkPolicy', 'fusion-sandbox-runner-ingress']['spec']['podSelector']['matchExpressions']
        self.assertIn({'key': 'fusion.io/sandbox-purpose', 'operator': 'DoesNotExist'}, runner)
        for removed in ({'workspaceId': 'w'}, {'workerToken': 't' * 32}, {'persistence': {'size': '5Gi'}}, {'modelsJSON': '{}'}, {'sandbox': {'maxPerWorkspace': 0}}):
            with self.subTest(removed=removed):
                render({'automation': removed}, failure=True)

    def test_automation_artifacts_wire_control_plane_for_sandboxes(self):
        objects = render(profile_values('agents-e2e'), 'agents-e2e')
        cp_env = {x['name']: x.get('value') for x in cp(objects)['containers'][0]['env']}
        # ENDPOINT 是 Run Sandbox 在集群内访问的地址，PUBLIC_ENDPOINT 是浏览器签名用的地址。
        self.assertEqual(cp_env['FUSION_AUTOMATION_ARTIFACT_ENDPOINT'], 'http://fusion-ministack.chart-test.svc.cluster.local:4566')
        self.assertEqual(cp_env['FUSION_AUTOMATION_ARTIFACT_PUBLIC_ENDPOINT'], 'http://localhost:14566')
        self.assertEqual(cp_env['FUSION_AUTOMATION_ARTIFACT_BUCKET'], 'fusion-artifacts')
        self.assertEqual(cp_env['FUSION_AUTOMATION_ARTIFACT_PATH_STYLE'], 'true')
        self.assertEqual(cp_env['FUSION_AUTOMATION_ARTIFACT_SECRET_ACCESS_KEY_FILE'], '/var/run/secrets/fusion-artifacts/secret-key')
        volume = next(v for v in cp(objects)['volumes'] if v['name'] == 'automation-artifacts')
        self.assertEqual(volume['secret']['secretName'], 'fusion-knowledge-s3')
        self.assertEqual({i['key'] for i in volume['secret']['items']}, {'access-key', 'secret-key'})
        ingress = objects['NetworkPolicy', 'fusion-ministack']['spec']['ingress'][0]['from']
        self.assertNotIn({'podSelector': {'matchLabels': {'fusion.io/sandbox-purpose': 'agent-run'}}}, ingress)
        wait = next(c for c in cp(objects)['initContainers'] if c['name'] == 'wait-for-ministack-buckets')
        self.assertIn({'name': 'ARTIFACT_BUCKET', 'value': 'fusion-artifacts'}, wait['env'])
        self.assertIn('os.environ["ARTIFACT_BUCKET"]', wait['args'][0])
        job = next(o for (k, _), o in objects.items() if k == 'Job')
        self.assertIn('os.environ["ARTIFACT_BUCKET"]', job['spec']['template']['spec']['containers'][0]['args'][0])
        values = profile_values('agents-e2e')
        values['automation']['artifacts'] = {'endpoint': 'https://s3.example', 'publicEndpoint': '', 'bucket': 'runs', 'existingSecret': 'runs-s3'}
        external = render({**values, 'ministack': {'enabled': False}, **cloud_values()}, 'agents-e2e')
        env = {x['name']: x.get('value') for x in cp(external)['containers'][0]['env']}
        self.assertEqual((env['FUSION_AUTOMATION_ARTIFACT_PUBLIC_ENDPOINT'], env['FUSION_AUTOMATION_ARTIFACT_PATH_STYLE']), ('https://s3.example', 'false'))
        del values['automation']['artifacts']['existingSecret']
        self.assertIn('existingSecret is required', render({**values, 'ministack': {'enabled': False}, **cloud_values()}, 'agents-e2e', failure=True))

    def test_mcp_plaintext_switch_reaches_control_plane(self):
        for values, expected in (({}, 'true'), ({'mcp': {'allowPlaintext': False}}, 'false')):
            with self.subTest(values=values):
                objects = render({**profile_values('agents-e2e'), **values}, 'agents-e2e')
                env = {x['name']: x.get('value') for x in cp(objects)['containers'][0]['env']}
                self.assertEqual(env['FUSION_MCP_ALLOW_PLAINTEXT'], expected)

    def test_automation_ignores_legacy_disabled_flags(self):
        values = profile_values('agents-e2e')
        values['automation'] = {'enabled': False, 'artifacts': {'enabled': False}}
        objects = render(values, 'agents-e2e')
        env = {x['name']: x.get('value') for x in cp(objects)['containers'][0]['env']}
        self.assertEqual(env['FUSION_AUTOMATION_ENABLED'], 'true')
        self.assertEqual(env['FUSION_AUTOMATION_SANDBOXES_PER_WORKSPACE'], '4')
        self.assertEqual(env['FUSION_AUTOMATION_ARTIFACT_BUCKET'], 'fusion-artifacts')
        self.assertTrue(any(v['name'] == 'automation-artifacts' for v in cp(objects)['volumes']))
        self.assertNotIn('agent-run', json.dumps(objects['NetworkPolicy', 'fusion-ministack']))

    def test_automation_artifacts_reuse_existing_storage(self):
        def artifact_env(objects):
            return {x['name']: x for x in cp(objects)['containers'][0]['env'] if x['name'].startswith('FUSION_AUTOMATION_ARTIFACT_')}

        def ref(item):
            return item.get('valueFrom', {}).get('secretKeyRef')
        # local 预设默认开启产物，复用 Ministack 的知识库桶；Ministack 不再创建单独的产物桶。
        local = render(None, 'local')
        env = artifact_env(local)
        self.assertEqual(ref(env['FUSION_AUTOMATION_ARTIFACT_BUCKET']), {'name': 'fusion-knowledge-s3', 'key': 'bucket'})
        self.assertEqual(env['FUSION_AUTOMATION_ARTIFACT_ENDPOINT']['value'], 'http://fusion-ministack.chart-test.svc.cluster.local:4566')
        self.assertEqual(env['FUSION_AUTOMATION_ARTIFACT_PUBLIC_ENDPOINT']['value'], 'http://localhost:14566')
        wait = next(c for c in cp(local)['initContainers'] if c['name'] == 'wait-for-ministack-buckets')
        self.assertNotIn('ARTIFACT_BUCKET', json.dumps(wait))
        # kubernetes 预设复用知识库 Secret：S3 兼容地址、桶和区域来自 Secret，使用虚拟主机风格。
        cloud = render(cloud_values(), 'kubernetes')
        env = artifact_env(cloud)
        for name, key in (('FUSION_AUTOMATION_ARTIFACT_ENDPOINT', 'endpoint'), ('FUSION_AUTOMATION_ARTIFACT_PUBLIC_ENDPOINT', 'endpoint'), ('FUSION_AUTOMATION_ARTIFACT_BUCKET', 'bucket')):
            self.assertEqual(ref(env[name]), {'name': 'knowledge-external', 'key': key})
        self.assertEqual(ref(env['FUSION_AUTOMATION_ARTIFACT_REGION']), {'name': 'knowledge-external', 'key': 'region', 'optional': True})
        self.assertEqual(env['FUSION_AUTOMATION_ARTIFACT_PATH_STYLE']['value'], 'false')
        volume = next(v for v in cp(cloud)['volumes'] if v['name'] == 'automation-artifacts')
        self.assertEqual(volume['secret']['secretName'], 'knowledge-external')
        public = render({**cloud_values(), 'automation': {'artifacts': {'publicEndpoint': 'https://s3.public.example'}}}, 'kubernetes')
        self.assertEqual(artifact_env(public)['FUSION_AUTOMATION_ARTIFACT_PUBLIC_ENDPOINT']['value'], 'https://s3.public.example')
        # 能力 Secret 的 endpoint 不含协议，所以 reuse=capability 需要显式的 endpoint。
        capability = {**cloud_values(), 'automation': {'artifacts': {'reuse': 'capability'}}}
        self.assertIn('automation.artifacts.endpoint', render(capability, 'kubernetes', failure=True))
        capability['automation']['artifacts']['endpoint'] = 'https://s3.example'
        env = artifact_env(render(capability, 'kubernetes'))
        self.assertEqual(env['FUSION_AUTOMATION_ARTIFACT_ENDPOINT']['value'], 'https://s3.example')
        self.assertEqual(ref(env['FUSION_AUTOMATION_ARTIFACT_BUCKET']), {'name': 'capability-external', 'key': 'bucket'})
        for artifacts in ({'reuse': 'other'}, {'reuse': 'knowledge', 'existingSecret': 'runs-s3'}):
            with self.subTest(artifacts=artifacts):
                render({'automation': {'artifacts': artifacts}}, 'local', failure=True)

    def test_three_profiles(self):
        for profile in ('local', 'kubernetes'):
            with self.subTest(profile=profile):
                objects = render(cloud_values() if profile != 'local' else {}, profile)
                self.assertIn(('StatefulSet', 'fusion-postgresql'), objects)
                if HAS_GREPTIME_BUNDLE:
                    self.assertIn(('StatefulSet', 'fusion-greptimedb'), objects)
                else:
                    self.assertNotIn(('StatefulSet', 'fusion-greptimedb'), objects)
                    self.assertNotIn(('NetworkPolicy', 'fusion-greptimedb'), objects)
                self.assertIn(('Deployment', 'fusion-otel-collector'), objects)
                for (kind, _), obj in objects.items():
                    if kind not in ('ClusterRole', 'ClusterRoleBinding'):
                        self.assertEqual(obj['metadata'].get('namespace'), 'chart-test')
                container = cp(objects)['containers'][0]
                self.assertIn('-sandbox-namespace=chart-test', container['args'])
                self.assertIn('-task-sandbox-provider=e2b', container['args'])
                self.assertFalse(any(arg.startswith('-sandbox-provider=') for arg in container['args']))
                self.assertIn('-development-sandbox-provider=agent-sandbox', container['args'])
                self.assertIn('-sandbox-runtime-class=' + ('default' if profile == 'local' else 'gvisor'),
                              container['args'])
                self.assertFalse(any(arg.startswith('-task-sandbox-provider-protocol') for arg in container['args']))
                self.assertFalse(any(c['name'] == 'fusion-opensandbox-provider' for c in cp(objects)['containers']))
                self.assertIn('-sandbox-gateway-proxy-upstream=http://fusion-sandbox-gateway.chart-test.svc:8083', container['args'])
                self.assertNotIn('.fusion.svc', json.dumps(list(objects.values())))
                self.assertFalse(any(x['name'] == 'migrate-memory-database' for x in (cp(objects).get('initContainers') or [])))
                self.assertNotIn(('Deployment', 'fusion-everos'), objects)
                self.assertNotIn(('PersistentVolumeClaim', 'fusion-memory'), objects)
                gw = objects['Deployment', 'fusion-sandbox-gateway']['spec']['template']['spec']['containers'][0]
                self.assertIn('-control-plane-resolver=http://fusion-control-plane.chart-test.svc:8080', gw['args'])
                self.assertEqual('-insecure-cookie' in gw['args'], profile == 'local')
                self.assertEqual([p['port'] for p in objects['Service', 'fusion-http']['spec']['ports']], [8080])
                self.assertNotIn(('Deployment', 'fusion-edge'), objects)
                if profile != 'local':
                    self.assertNotIn('endPort', json.dumps([o for (k, _), o in objects.items() if k == 'NetworkPolicy']))
                    self.assertNotIn(('Deployment', 'fusion-ministack'), objects)

    def test_legacy_and_retired_task_providers_require_explicit_e2b_migration(self):
        for retired in ('agent-sandbox', 'kubernetes', 'external'):
            with self.subTest(retired=retired):
                legacy = {'sandbox': {'taskProvider': {'type': retired}}}
                for profile in ('local', 'kubernetes'):
                    with self.subTest(profile=profile):
                        selected = copy.deepcopy(legacy)
                        if profile != 'local':
                            selected.update(cloud_values())
                        error = render(selected, profile, failure=True)
                        self.assertIn('e2b', error)
        self.assertIn('只支持 e2b',
                      render({'sandbox': {'taskProvider': {'type': 'unknown'}}}, failure=True))
        error = render({'controlPlane': {'extraArgs': ['--task-sandbox-provider=agent-sandbox']}}, failure=True)
        self.assertIn('不得覆盖 task-sandbox-provider', error)

    def test_task_provider_protocol_rejects_retired_values(self):
        for protocol in ('legacy-v1', 'canonical-v1', 'fusion.provider/v1', ''):
            with self.subTest(protocol=protocol):
                error = render({'sandbox': {'taskProvider': {'protocol': protocol}}}, failure=True)
                self.assertIn('sandbox.taskProvider.protocol 已移除', error)
        error = render({'controlPlane': {'extraArgs': ['--task-sandbox-provider-protocol=fusion.provider/v1']}}, failure=True)
        self.assertIn('task-sandbox-provider-protocol 已移除', error)

    def test_external_pg_and_secret(self):
        objects = render({'postgresql': {'external': {'host': 'pg.example', 'username': 'user name', 'password': 'a b+/@:?%#', 'database': 'db name'}}})
        self.assertNotIn(('StatefulSet', 'fusion-postgresql'), objects)
        self.assertNotIn(('ConfigMap', 'fusion-postgresql-init'), objects)
        url = objects['Secret', 'fusion-postgres-secrets']['stringData']['database-url']
        parsed = urlsplit(url)
        self.assertEqual(unquote(parsed.password), 'a b+/@:?%#')
        self.assertEqual(unquote(parsed.username), 'user name')
        self.assertEqual(unquote(parsed.path), '/db name')
        self.assertEqual(parsed.hostname, 'pg.example')
        objects = render({'postgresql': {'external': {'existingSecret': 'external-pg'}}})
        self.assertNotIn(('Secret', 'fusion-postgres-secrets'), objects)
        for env in cp(objects)['containers'][0]['env']:
            if env['name'] == 'FUSION_DATABASE_URL':
                self.assertEqual(env['valueFrom']['secretKeyRef']['name'], 'external-pg')
        self.assertNotIn('memory-database-url', json.dumps(list(objects.values())))
        self.assertNotIn(('NetworkPolicy', 'fusion-postgresql'), objects)

    def test_internal_pg_ignores_external_defaults(self):
        objects = render({'postgresql': {'external': {'username': 'unused', 'port': 5444, 'database': 'unused'}}})
        url = urlsplit(objects['Secret', 'fusion-postgres-secrets']['stringData']['database-url'])
        self.assertEqual((url.username, url.port, url.path), ('fusion', 5432, '/fusion'))
        self.assertNotIn(('ConfigMap', 'fusion-postgresql-init'), objects)
        self.assertNotIn('memory-database-url', objects['Secret', 'fusion-postgres-secrets']['stringData'])

    def test_invalid_configs(self):
        invalid = [
            {'sandbox': {'writerIsolation': {'enabled': False}}},
            {'sandbox': {'writerIsolation': {'enabled': True, 'kubeletRootDir': '/var/lib/kubelet'}}},
            {'controlPlane': {'extraArgs': ['-sandbox-writer-seccomp-profile=fusion/writer-old.json']}},
            {'postgresql': {'external': {'host': 'pg.example', 'existingSecret': 'pg'}}},
            {'postgresql': {'external': {'host': 'pg.example', 'password': ''}}},
            {'postgresql': {'auth': {'password': ''}}},
            {'secrets': {'encryptionKeyBase64': 'dGVzdA=='}},
            *([{'observability': {'greptimeDB': {'enabled': False}}}] if HAS_GREPTIME_BUNDLE else []),
            {'observability': {'collector': {'enabled': False}}},
            {'ministack': {'enabled': False}},
            {'knowledge': {'lightrag': {'baseURL': 'https://rag.example'}}},
        ]
        for values in invalid:
            with self.subTest(values=values):
                render(values, failure=True)
        render({}, 'kubernetes', failure=True)
        overrides = cloud_values()
        overrides['gateway'] = {'insecureCookie': True}
        render(overrides, 'kubernetes', failure=True)

    def test_insecure_load_balancer_ip_contract(self):
        values = cloud_values()
        values.update({
            'publicURL': 'http://203.0.113.10:8080',
            'publicAccess': {'allowInsecureLoadBalancerIP': True},
            'service': {'type': 'LoadBalancer'},
            'ingress': {'enabled': False},
        })
        objects = render(values, 'kubernetes')
        args = cp(objects)['containers'][0]['args']
        env = {item['name']: item for item in cp(objects)['containers'][0]['env']}
        self.assertEqual(env['FUSION_PUBLIC_BASE_URL']['value'], '')
        self.assertIn('-sandbox-gateway-url=http://fusion-sandbox-gateway.chart-test.svc:8083', args)
        self.assertFalse(any(arg.startswith('-sandbox-gateway-proxy-upstream=') for arg in args))
        self.assertEqual(objects['Service', 'fusion-http']['spec']['type'], 'LoadBalancer')
        self.assertEqual(objects['Service', 'fusion-sandbox-gateway']['spec'].get('type', 'ClusterIP'), 'ClusterIP')
        self.assertFalse(any(kind == 'Ingress' for kind, _ in objects))

        invalid = cloud_values()
        invalid.update({
            'publicURL': 'http://203.0.113.10:8080',
            'publicAccess': {'allowInsecureLoadBalancerIP': True},
        })
        render(invalid, 'kubernetes', failure=True)
        invalid['service'] = {'type': 'LoadBalancer'}
        invalid['ingress'] = {'enabled': True}
        render(invalid, 'kubernetes', failure=True)
        invalid['ingress'] = {'enabled': False}
        invalid['publicURL'] = 'https://fusion.company.example'
        render(invalid, 'kubernetes', failure=True)
        render({'publicAccess': {'allowInsecureLoadBalancerIP': True}}, 'local', failure=True)

    def test_automatic_tls_edge_contract(self):
        # 单副本 Caddy edge.yaml 已下线；启用 edge.enabled 必须显式失败并引导迁移至 Gateway API HTTPRoute。
        values = cloud_values()
        values.update({
            'publicURL': 'https://fusion-dev.skymythos.ai',
            'service': {'type': 'LoadBalancer'},
            'sandbox': {'publicGateway': False},
            'edge': {
                'enabled': True,
                'host': 'fusion-dev.skymythos.ai',
                'image': 'ghcr.io/skymythos-ai/fusion-deps/caddy:2.11.4-alpine@sha256:' + 'c' * 64,
            },
        })
        self.assertIn('edge.enabled（单副本 Caddy）已下线', render(values, 'kubernetes', failure=True))

        # 标准 Gateway API HTTPRoute + 独立 fusion-gateway-ingress（DMZ 隔离，零 :8086、零 PG、零公网出站）。
        gw_values = cloud_values()
        gw_values.update({
            'publicURL': 'https://fusion-dev.skymythos.ai',
            'sandbox': {'publicGateway': False, 'developmentProvider': {'type': 'e2b'}},
            'httpRoute': {
                'enabled': True,
                'hostnames': ['fusion-dev.skymythos.ai'],
                'parentRefs': [{'name': 'fusion-gw', 'sectionName': 'https'}],
                'preview': {
                    'enabled': True,
                    'hostnames': ['*.preview.skymythos.ai'],
                },
            },
            'gateway': {
                'topology': 'split',
                'ingress': {
                    'enabled': True,
                    'existingSecret': 'gw-ingress-secret',
                    'consoleHost': 'fusion-dev.skymythos.ai',
                    'replicas': 2,
                },
                'egress': {
                    'enabled': True,
                    'existingSecret': 'gw-egress-secret',
                },
            },
        })
        objects = render(gw_values, 'kubernetes')
        self.assertNotIn(('Deployment', 'fusion-edge'), objects)
        self.assertIn(('HTTPRoute', 'fusion-http'), objects)
        self.assertIn(('HTTPRoute', 'fusion-preview'), objects)
        self.assertEqual(
            objects[('HTTPRoute', 'fusion-preview')]['spec']['rules'][0]['backendRefs'],
            [{'name': 'fusion-gateway-ingress', 'port': 8083}],
        )
        ing_dep = objects[('Deployment', 'fusion-gateway-ingress')]['spec']
        self.assertEqual(ing_dep['replicas'], 2)
        ing_pod = ing_dep['template']['spec']
        self.assertFalse(ing_pod['automountServiceAccountToken'])
        self.assertEqual(ing_pod['securityContext']['runAsUser'], 65532)
        ing_netpol = objects[('NetworkPolicy', 'fusion-gateway-ingress')]['spec']
        self.assertNotIn('8086', json.dumps(ing_netpol['egress']))
        self.assertIn('8087', json.dumps(ing_netpol['egress']))
        self.assertIn('7788', json.dumps(ing_netpol['egress']))
        self.assertNotIn('5432', json.dumps(ing_netpol['egress']))
        self.assertNotIn('0.0.0.0/0', json.dumps(ing_netpol['egress']))
        self.assertIn('-development-sandbox-provider=e2b', cp(objects)['containers'][0]['args'])

        # 预览域名与 Console 主站同源必须被 Helm 校验阻断（L2 源站隔离）。
        same_origin = copy.deepcopy(gw_values)
        same_origin['httpRoute']['preview']['hostnames'] = ['fusion-dev.skymythos.ai']
        self.assertIn('同源', render(same_origin, 'kubernetes', failure=True))

    def test_observability_modes_and_initialization(self):
        objects = render()
        if HAS_GREPTIME_BUNDLE:
            init = objects['ConfigMap', 'fusion-greptimedb-init']['data']['init.sh']
            for raw in re.findall(r"--data-binary '([^']+)'", init):
                data = json.loads(raw)
                nested = data.get('LogAttributes', {}).get('fusion.knowledge.event_json')
                if nested:
                    json.loads(nested)
            self.assertIn('X-Greptime-DB-Name', init)
            for (kind, name), obj in objects.items():
                if name != 'fusion-runtime-catalog-sync':
                    self.assertNotIn('helm.sh/hook', obj['metadata'].get('annotations', {}))
            collector = objects['Deployment', 'fusion-otel-collector']['spec']['template']['spec']
            self.assertTrue(collector['initContainers'])
            objects = render({'observability': {'greptimeDB': {'enabled': False, 'queryEndpoint': 'https://greptime.example'}}})
            self.assertNotIn(('StatefulSet', 'fusion-greptimedb'), objects)
            endpoint = next(x for x in cp(objects)['containers'][0]['env'] if x['name'] == 'FUSION_OBSERVABILITY_QUERY_ENDPOINT')['value']
            self.assertEqual(endpoint, 'https://greptime.example')
        else:
            self.assertIn(('ConfigMap', 'fusion-otel-collector-config'), objects)
            self.assertNotIn(('StatefulSet', 'fusion-greptimedb'), objects)
            self.assertNotIn(('NetworkPolicy', 'fusion-greptimedb'), objects)
            for (kind, name), obj in objects.items():
                if name != 'fusion-runtime-catalog-sync':
                    self.assertNotIn('helm.sh/hook', obj['metadata'].get('annotations', {}))
            collector = objects['Deployment', 'fusion-otel-collector']['spec']['template']['spec']
            self.assertFalse(collector.get('initContainers'))
        objects = render({'observability': {'enabled': False}})
        self.assertNotIn(('Deployment', 'fusion-otel-collector'), objects)
        self.assertFalse(any(x['name'].startswith('OTEL_') for x in cp(objects)['containers'][0]['env']))

    def test_greptime_init_survives_helm_wait(self):
        for upgrade in (False, True):
            with self.subTest(upgrade=upgrade):
                objects = render(upgrade=upgrade)
                jobs = [obj for (kind, _), obj in objects.items() if kind == 'Job'
                        and obj['metadata']['labels'].get('app.kubernetes.io/name') == 'fusion-greptimedb-init']
                if not HAS_GREPTIME_BUNDLE:
                    self.assertEqual(len(jobs), 0)
                    continue
                self.assertEqual(len(jobs), 1)
                self.assertNotIn('ttlSecondsAfterFinished', jobs[0]['spec'])
                self.assertNotIn('helm.sh/resource-policy', jobs[0]['metadata'].get('annotations', {}))

    def test_onboarding_lightrag_deployment_requirement(self):
        configurations = [({}, 'false'),
                          ({'knowledge': {'lightrag': {'baseURL': 'https://rag.example', 'orgId': 'org-test', 'apiKey': 'test-only'}}}, 'true'),
                          (component_values(), 'true')]
        for values, expected in configurations:
            with self.subTest(expected=expected, values=values):
                env = {item['name']: item for item in cp(render(values))['containers'][0]['env']}
                self.assertEqual(env['FUSION_LIGHTRAG_ENABLED']['value'], expected)

    def test_s3_contract_and_optional_lightrag(self):
        objects = render()
        capability = objects['Secret', 'fusion-capability-s3']['stringData']
        knowledge = objects['Secret', 'fusion-knowledge-s3']['stringData']
        self.assertNotIn('://', capability['endpoint'])
        self.assertEqual(capability['secure'], '0')
        self.assertTrue(knowledge['endpoint'].startswith('http://'))
        self.assertNotIn(('Secret', 'fusion-lightrag-bootstrap'), objects)
        objects = render({'knowledge': {'lightrag': {'baseURL': 'https://rag.example', 'orgId': 'org-test', 'apiKey': 'test-only', 'modelBridgeToken': 'test-bridge'}}})
        self.assertIn(('Secret', 'fusion-lightrag-bootstrap'), objects)
        self.assertTrue(any(x['name'] == 'FUSION_LIGHTRAG_MODEL_BRIDGE_TOKEN' for x in cp(objects)['containers'][0]['env']))

    def test_all_workloads_support_private_registry_credentials(self):
        values = component_values()
        values['images'] = {'pullSecrets': [{'name': 'acr-auth'}]}
        for (kind, name), obj in render(values).items():
            if kind in ('Deployment', 'StatefulSet', 'Job'):
                with self.subTest(kind=kind, name=name):
                    self.assertEqual(obj['spec']['template']['spec'].get('imagePullSecrets'), [{'name': 'acr-auth'}])

    def test_upgrade_stable_secrets_and_pull_credentials(self):
        values = {'images': {'pullSecrets': [{'name': 'registry-auth'}]}}
        a, b = render(values), render(values, upgrade=True)
        for key in a:
            if key[0] == 'Secret':
                self.assertEqual(a[key], b[key])
        self.assertEqual(a['ServiceAccount', 'fusion-runner']['imagePullSecrets'], [{'name': 'registry-auth'}])

    def test_init_scripts_and_failure_responses(self):
        objects = render()
        for (kind, _), obj in objects.items():
            if kind not in ('Deployment', 'Job'):
                continue
            pod = obj['spec']['template']['spec']
            for container in pod.get('containers', []) + pod.get('initContainers', []):
                if container.get('command') == ['python', '-c']:
                    compile(container['args'][0], '<chart-init>', 'exec')
        script = CHART / 'files/observability/init.sh'
        if HAS_GREPTIME_BUNDLE:
            subprocess.run(['sh', '-n', str(script)], check=True)
            with tempfile.TemporaryDirectory() as temp:
                curl = Path(temp) / 'curl'
                curl.write_text('#!/bin/sh\ncase "$*" in *health*) echo "{}";; *) echo "$TEST_GREPTIME_RESPONSE";; esac\n')
                curl.chmod(0o755)
                env = dict(os.environ, PATH=temp + ':' + os.environ['PATH'],
                           GREPTIMEDB_ENDPOINT='http://fixture', GREPTIMEDB_DATABASE='public')
                for response, success in [('{"code":0,"output":[]}', True),
                                          ('{"code":1000}', False),
                                          ('{"error":"test failure"}', False)]:
                    env['TEST_GREPTIME_RESPONSE'] = response
                    result = subprocess.run(['sh', str(script)], env=env, capture_output=True)
                    self.assertEqual(result.returncode == 0, success)

    def test_all_required_secret_keys_are_projected(self):
        objects = render()
        secrets = {name: set(obj.get('stringData', {})) | set(obj.get('data', {}))
                   for (kind, name), obj in objects.items() if kind == 'Secret'}
        external_secrets = {'test-only-embedding-secret': {'embedding-api-key', 'embedding-base-url', 'embedding-model'}}
        for (kind, _), obj in objects.items():
            if kind not in ('Deployment', 'StatefulSet', 'Job'):
                continue
            pod = obj['spec']['template']['spec']
            for container in (pod.get('containers') or []) + (pod.get('initContainers') or []):
                for env in container.get('env', []):
                    ref = env.get('valueFrom', {}).get('secretKeyRef')
                    if ref and not ref.get('optional'):
                        self.assertIn(ref['name'], secrets | external_secrets)
                        self.assertIn(ref['key'], (secrets | external_secrets)[ref['name']])

    def test_full_components_three_environments(self):
        for profile in ('local', 'kubernetes'):
            values = component_values()
            if profile != 'local':
                values.update(cloud_values())
            objects = render(values, profile)
            for name in ('lightrag-data-plane', 'fusion-embedding-runtime'):
                self.assertIn(('Deployment', name), objects)
            self.assertNotIn(('Deployment', 'fusion-worker'), objects)
            env = cp(objects)['containers'][0]['env']
            self.assertEqual(len(env), len({e['name'] for e in env}))
            env = {e['name']: e for e in env}
            self.assertEqual(env['FUSION_LIGHTRAG_BASE_URL']['value'], 'http://lightrag-data-plane.chart-test.svc:9621')
            key = env['FUSION_LIGHTRAG_API_KEY']['valueFrom']['secretKeyRef']
            self.assertEqual(key, {'name': 'lightrag-data-plane-secrets', 'key': 'api-key'})
            self.assertNotIn('FUSION_AUTOMATION_WORKERS_JSON', env)
            config = objects['ConfigMap', 'lightrag-data-plane-config']['data']
            self.assertEqual(config['EMBEDDING_BINDING_HOST'], 'http://fusion-embedding-runtime.chart-test.svc:8080/v1')
            self.assertEqual(config['EMBEDDING_TOKEN_LIMIT'], '8192')
            self.assertEqual(config['LLM_BINDING_HOST'], 'http://fusion-knowledge-model.chart-test.svc:8083/internal/lightrag/v1')
            embedding_pod = objects['Deployment', 'fusion-embedding-runtime']['spec']['template']['spec']
            self.assertNotIn('runtimeClassName', embedding_pod)
            embedding = embedding_pod['containers'][0]
            for arg in ('--ctx-size', '--batch-size', '--ubatch-size'):
                self.assertEqual(embedding['args'][embedding['args'].index(arg)+1], '8192')
            for (kind, _), obj in objects.items():
                if kind not in ('ClusterRole', 'ClusterRoleBinding'):
                    self.assertEqual(obj['metadata']['namespace'], 'chart-test')
                if kind in ('Deployment', 'StatefulSet', 'Job'):
                    pod = obj['spec']['template']['spec']
                    for container in (pod.get('containers') or []) + (pod.get('initContainers') or []):
                        for item in container.get('env', []):
                            ref = item.get('valueFrom', {}).get('secretKeyRef')
                            if ref and not ref.get('optional') and ('Secret', ref['name']) in objects:
                                secret = objects['Secret', ref['name']]
                                self.assertIn(ref['key'], set(secret.get('data', {})) | set(secret.get('stringData', {})))

    def test_embedding_max_input_tokens_configures_builtin_runtime_and_lightrag(self):
        values = component_values()
        values['embedding']['maxInputTokens'] = 2048
        objects = render(values)
        runtime = objects['Deployment', 'fusion-embedding-runtime']['spec']['template']['spec']['containers'][0]
        for arg in ('--ctx-size', '--batch-size', '--ubatch-size'):
            with self.subTest(arg=arg):
                self.assertEqual(runtime['args'].count(arg), 1)
                self.assertEqual(runtime['args'][runtime['args'].index(arg)+1], '2048')
        config = objects['ConfigMap', 'lightrag-data-plane-config']['data']
        self.assertEqual(config['EMBEDDING_TOKEN_LIMIT'], '2048')

    def test_external_embedding_does_not_render_builtin_token_limit(self):
        values = component_values()
        values['embedding'].update({'enabled': False, 'maxInputTokens': 0})
        values['lightrag']['embedding'] = {
            'useBuiltin': False,
            'baseURL': 'https://embedding.example/v1',
            'apiKey': 'test-only',
            'model': 'external-model',
            'dimensions': 1024,
        }
        objects = render(values)
        config = objects['ConfigMap', 'lightrag-data-plane-config']['data']
        self.assertNotIn('EMBEDDING_TOKEN_LIMIT', config)
        self.assertNotIn(('Deployment', 'fusion-embedding-runtime'), objects)

    def test_embedding_max_input_tokens_rejects_invalid_values(self):
        for invalid in (0, -1, 2.5, 'not-a-number', True):
            with self.subTest(value=invalid):
                values = component_values()
                values['embedding']['maxInputTokens'] = invalid
                message = render(values, failure=True)
                self.assertIn('embedding.maxInputTokens', message)

    def test_embedding_max_input_tokens_null_override_uses_default(self):
        values = component_values()
        values['embedding']['maxInputTokens'] = None
        objects = render(values)
        runtime = objects['Deployment', 'fusion-embedding-runtime']['spec']['template']['spec']['containers'][0]
        for arg in ('--ctx-size', '--batch-size', '--ubatch-size'):
            self.assertEqual(runtime['args'][runtime['args'].index(arg)+1], '8192')
        config = objects['ConfigMap', 'lightrag-data-plane-config']['data']
        self.assertEqual(config['EMBEDDING_TOKEN_LIMIT'], '8192')

    def test_embedding_gpu_runtime_preserves_model_contract(self):
        values = component_values()
        default = render(values)['Deployment', 'fusion-embedding-runtime']['spec']['template']['spec']
        self.assertNotIn('runtimeClassName', default)
        values['embedding'].update({
            'runtimeClassName': 'nvidia',
            'resources': {
                'requests': {'cpu': '250m', 'memory': '768Mi', 'nvidia.com/gpu': 1},
                'limits': {'cpu': '4', 'memory': '8Gi', 'nvidia.com/gpu': 1},
            },
        })
        gpu = render(values)['Deployment', 'fusion-embedding-runtime']['spec']['template']['spec']
        self.assertEqual(gpu['runtimeClassName'], 'nvidia')
        container = gpu['containers'][0]
        self.assertEqual(container['resources'], values['embedding']['resources'])
        self.assertEqual(container['args'], default['containers'][0]['args'])
        self.assertEqual(container['env'], default['containers'][0]['env'])
        self.assertEqual(gpu['volumes'], default['volumes'])

    def test_embedding_extra_arguments_append_after_fixed_model_arguments(self):
        values = component_values()
        default = render(values)['Deployment', 'fusion-embedding-runtime']['spec']['template']['spec']
        values['embedding']['extraArgs'] = ['--flash-attn', 'off']
        pod = render(values)['Deployment', 'fusion-embedding-runtime']['spec']['template']['spec']
        self.assertEqual(pod['containers'][0]['args'],
                         default['containers'][0]['args'] + ['--flash-attn', 'off'])
        self.assertEqual(pod['containers'][0]['env'], default['containers'][0]['env'])
        self.assertEqual(pod['volumes'], default['volumes'])

    def test_components_can_be_enabled_independently(self):
        fixture = component_values()
        objects = render({'embedding': fixture['embedding']})
        self.assertNotIn(('Deployment', 'lightrag-data-plane'), objects)
        lightrag = fixture['lightrag']
        lightrag['embedding'] = {'useBuiltin': False, 'baseURL': 'https://embedding.example/v1', 'apiKey': 'test-only'}
        objects = render({'lightrag': lightrag})
        self.assertIn(('Deployment', 'lightrag-data-plane'), objects)
        self.assertNotIn(('Deployment', 'fusion-embedding-runtime'), objects)

    def test_component_external_secrets_and_postgres(self):
        values = component_values()
        values['postgresql'] = {'external': {'existingSecret': 'external-pg'}}
        values['lightrag']['existingSecret'] = 'external-lightrag'
        values['lightrag']['postgresql'] = {'host': 'pg.example', 'database': 'tenantdb', 'port': 6432}
        values['embedding'] = {'enabled': True, 'existingSecret': 'external-embedding', 'storage': {'existingClaim': 'embedding-cache'}}
        objects = render(values)
        self.assertNotIn(('ConfigMap', 'lightrag-postgres-bootstrap'), objects)
        self.assertNotIn(('StatefulSet', 'fusion-postgresql'), objects)
        self.assertNotIn(('Secret', 'lightrag-data-plane-secrets'), objects)
        self.assertNotIn(('Secret', 'fusion-automation-control-plane'), objects)
        self.assertNotIn(('PersistentVolumeClaim', 'fusion-embedding-models'), objects)
        self.assertEqual(objects['ConfigMap', 'lightrag-data-plane-config']['data']['POSTGRES_DATABASE'], 'tenantdb')
        init = objects['Deployment', 'lightrag-data-plane']['spec']['template']['spec']['initContainers']
        self.assertNotIn('initialize-postgres-schema', [c['name'] for c in init])

    def test_component_fail_closed(self):
        invalid = [
            {'lightrag': {'enabled': True, 'orgId': ''}},
            {'automation': {'existingSecret': 'external-worker'}},
            {'embedding': {'enabled': True}},
            {'embedding': {'enabled': True, 'apiKey': 'test', 'model': {'file': '../escape'}}},
            {'embedding': {'enabled': True, 'apiKey': 'test', 'model': {'sha256': 'bad'}}},
        ]
        for value in invalid:
            render(value, failure=True)
        values = component_values()
        values['embedding']['enabled'] = False
        render(values, failure=True)
        values = component_values()
        values['knowledge'] = {'lightrag': {'baseURL': 'https://rag.example', 'orgId': 'other', 'apiKey': 'test'}}
        render(values, failure=True)
        values = component_values()
        values['lightrag']['embedding']['dimensions'] = 768
        render(values, failure=True)

    def test_lightrag_without_static_embedding_url_uses_platform_model_bridge(self):
        values = component_values()
        values['embedding'] = {'enabled': False}
        values['lightrag']['embedding'] = {'useBuiltin': False, 'baseURL': '', 'apiKey': ''}
        objects = render(values)
        secret_keys = set(objects['Secret', 'lightrag-data-plane-secrets']['stringData'])
        self.assertNotIn('embedding-api-key', secret_keys)
        config = objects['ConfigMap', 'lightrag-data-plane-config']['data']
        self.assertEqual(config['EMBEDDING_BINDING_HOST'], 'http://fusion-knowledge-model.chart-test.svc:8083/internal/lightrag/v1')
        lr_env = {item['name']: item for item in objects['Deployment', 'lightrag-data-plane']['spec']['template']['spec']['containers'][0]['env']}
        self.assertEqual(
            lr_env['EMBEDDING_BINDING_API_KEY']['valueFrom']['secretKeyRef'],
            {'name': 'lightrag-data-plane-secrets', 'key': 'model-bridge-token'},
        )
        values['lightrag']['embedding']['apiKey'] = 'orphan-key'
        render(values, failure=True)

    def test_component_update_checksums_and_secret_stability(self):
        values = component_values()
        before, upgraded = render(values), render(values, upgrade=True)
        for key in before:
            if key[0] == 'Secret':
                self.assertEqual(before[key], upgraded[key])
        for name in ('lightrag-data-plane-data', 'fusion-embedding-models'):
            self.assertEqual(before['PersistentVolumeClaim', name]['metadata']['annotations']['helm.sh/resource-policy'], 'keep')
        values['embedding']['apiKey'] = 'changed-test-key'
        after = render(values)
        for name in ('fusion-embedding-runtime', 'lightrag-data-plane'):
            self.assertNotEqual(before['Deployment', name]['spec']['template']['metadata']['annotations'], after['Deployment', name]['spec']['template']['metadata']['annotations'])

    def test_component_credentials_do_not_replace_platform_keys(self):
        with tempfile.TemporaryDirectory() as temp:
            target = Path(temp) / 'components.json'
            subprocess.run(['python3', str(ROOT / 'prepare-values.py'), '--components-only', str(target)], check=True, capture_output=True)
            values = json.loads(target.read_text())
            self.assertEqual(set(values), {'lightrag', 'embedding', 'lyra'})
            self.assertNotIn('orgId', values['lightrag'])
            self.assertGreaterEqual(len(values['lyra']['secrets']['encryptionKey']), 64)

    def test_generated_credentials_do_not_overwrite(self):
        with tempfile.TemporaryDirectory() as temp:
            target = Path(temp) / 'private.yaml'
            subprocess.run(['python3', str(ROOT / 'prepare-values.py'), str(target)], check=True, capture_output=True)
            self.assertEqual(target.stat().st_mode & 0o777, 0o600)
            before = target.read_bytes()
            result = subprocess.run(['python3', str(ROOT / 'prepare-values.py'), str(target)], capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(target.read_bytes(), before)

    def test_managed_agents_e2b_contract(self):
        default_rendered = render({})
        default_env = {item['name']: item['value'] for item in cp(default_rendered)['containers'][0]['env'] if 'value' in item}
        self.assertEqual(default_env['FUSION_MANAGED_E2B_ENABLED'], 'true')
        self.assertIn('-task-sandbox-provider=e2b', cp(default_rendered)['containers'][0]['args'])

        enabled = render({
            'sandbox': {'taskProvider': {'type': 'e2b'}},
            'managedAgents': {
                'e2b': {
                    'enabled': True,
                    'apiURL': 'http://sandbox-manager.sandbox-system.svc.cluster.local:7788',
                    'dataProxyAddr': 'sandbox-manager.sandbox-system.svc.cluster.local:7788',
                    'existingSecret': 'fusion-e2b-credentials',
                    'warmPools': {
                        'enabled': True,
                        'taskReplicas': 2,
                        'agentsReplicas': 1,
                        'nodeSelector': {'kubernetes.io/arch': 'arm64', 'fusion.io/node-pool': 'elastic-e2b'},
                        'tolerations': [{'key': 'fusion.io/workload', 'operator': 'Equal',
                                         'value': 'elastic-e2b', 'effect': 'NoSchedule'}],
                    },
                }
            },
        })
        pod_spec = cp(enabled)
        self.assertIn('-task-sandbox-provider=e2b', pod_spec['containers'][0]['args'])
        env = {item['name']: item['value'] for item in pod_spec['containers'][0]['env'] if 'value' in item}
        self.assertEqual(env['FUSION_MANAGED_E2B_ENABLED'], 'true')
        self.assertEqual(env['FUSION_MANAGED_E2B_API_URL'], 'http://sandbox-manager.sandbox-system.svc.cluster.local:7788')
        self.assertEqual(env['FUSION_MANAGED_E2B_API_KEY_FILE'], '/var/run/secrets/fusion-e2b/api-key')
        self.assertEqual(env['FUSION_MANAGED_TRANSCRIPT_RETENTION_DAYS'], '30')
        mounts = {m['name']: m for m in pod_spec['containers'][0]['volumeMounts']}
        self.assertTrue(mounts['managed-e2b-credentials']['readOnly'])
        vols = {v['name']: v for v in pod_spec['volumes']}
        self.assertEqual(vols['managed-e2b-credentials']['secret']['secretName'], 'fusion-e2b-credentials')
        self.assertIn(('SandboxSet', 'fusion-task-e2b'), enabled)
        self.assertIn(('SandboxSet', 'fusion-automation-e2b'), enabled)
        self.assertEqual(enabled[('SandboxSet', 'fusion-task-e2b')]['spec']['replicas'], 2)
        self.assertEqual(enabled[('SandboxSet', 'fusion-automation-e2b')]['spec']['replicas'], 1)
        for pool_name, role in (('fusion-task-e2b', 'task'), ('fusion-automation-e2b', 'automation')):
            tpl = enabled[('SandboxSet', pool_name)]['spec']['template']
            self.assertEqual(tpl['spec']['nodeSelector'], {'kubernetes.io/arch': 'arm64', 'fusion.io/node-pool': 'elastic-e2b'})
            self.assertEqual(tpl['spec']['tolerations'], [{'key': 'fusion.io/workload', 'operator': 'Equal',
                                                           'value': 'elastic-e2b', 'effect': 'NoSchedule'}])
            self.assertEqual(tpl['metadata']['labels']['fusion.io/e2b-sandbox'], 'true')
            self.assertEqual(tpl['metadata']['labels']['fusion.io/e2b-role'], role)
            self.assertFalse(tpl['spec']['automountServiceAccountToken'])
            self.assertEqual(tpl['spec']['securityContext'], {'runAsNonRoot': True, 'fsGroup': 10001, 'seccompProfile': {'type': 'RuntimeDefault'}})
            ctr = tpl['spec']['containers'][0]
            self.assertIn({'name': 'workspace', 'emptyDir': {}}, tpl['spec']['volumes'])
            self.assertIn({'name': 'workspace', 'mountPath': '/workspace'}, ctr['volumeMounts'])
            self.assertEqual(ctr['securityContext']['capabilities'], {'drop': ['ALL']})
            self.assertTrue(ctr['securityContext']['runAsNonRoot'])
            self.assertFalse(ctr['securityContext']['allowPrivilegeEscalation'])
            self.assertEqual(ctr['resources'], {'requests': {'cpu': '100m', 'memory': '256Mi'}, 'limits': {'cpu': '2', 'memory': '4Gi'}})

        netpol = enabled[('NetworkPolicy', 'fusion-e2b-sandbox')]['spec']
        self.assertEqual(netpol['podSelector'], {'matchLabels': {'fusion.io/e2b-sandbox': 'true'}})
        self.assertIn({'podSelector': {'matchLabels': {'app.kubernetes.io/name': 'fusion-control-plane'}}}, netpol['ingress'][0]['from'])
        self.assertIn({'podSelector': {'matchLabels': {'app.kubernetes.io/name': 'fusion-sandbox-gateway'}}}, netpol['ingress'][0]['from'])
        self.assertIn({'namespaceSelector': {'matchLabels': {'kubernetes.io/metadata.name': 'sandbox-system'}}}, netpol['ingress'][0]['from'])
        self.assertNotIn({}, netpol['egress'])
        self.assertIn({'namespaceSelector': {'matchLabels': {'kubernetes.io/metadata.name': 'kube-system'}}}, netpol['egress'][0]['to'])
        self.assertIn({'podSelector': {'matchLabels': {'app.kubernetes.io/name': 'fusion-control-plane'}}}, netpol['egress'][1]['to'])
        self.assertEqual(netpol['egress'][1]['ports'], [{'protocol': 'TCP', 'port': 8080}])
        self.assertNotIn('fusion-ministack', json.dumps(netpol['egress']))
        self.assertEqual(netpol['egress'][2]['to'][0]['ipBlock']['cidr'], '0.0.0.0/0')
        except_cidrs = netpol['egress'][2]['to'][0]['ipBlock']['except']
        for expected_cidr in ('10.0.0.0/8', '100.64.0.0/10', '127.0.0.0/8', '169.254.0.0/16', '172.16.0.0/12', '192.168.0.0/16', '169.254.169.254/32', '169.254.170.2/32'):
            self.assertIn(expected_cidr, except_cidrs)
        custom_egress = render({
            'sandbox': {'taskProvider': {'type': 'e2b'}},
            'managedAgents': {
                'e2b': {
                    'enabled': True,
                    'apiURL': 'http://sandbox-manager.sandbox-system.svc.cluster.local:7788',
                    'existingSecret': 'fusion-e2b-credentials',
                    'networkPolicy': {'allowedNamespaces': ['llm-gateway']},
                }
            },
        })
        custom_netpol = custom_egress[('NetworkPolicy', 'fusion-e2b-sandbox')]['spec']
        self.assertIn({'namespaceSelector': {'matchLabels': {'kubernetes.io/metadata.name': 'llm-gateway'}}}, custom_netpol['egress'][2]['to'])
        self.assertNotIn('fusion-mcp-gateway', json.dumps(netpol['egress']))
        mcp_enabled = render({
            'sandbox': {'taskProvider': {'type': 'e2b'}},
            'mcpGateway': {'enabled': True, 'existingSecret': 'mcp-gateway-secret'},
            'managedAgents': {
                'e2b': {
                    'enabled': True,
                    'apiURL': 'http://sandbox-manager.sandbox-system.svc.cluster.local:7788',
                    'existingSecret': 'fusion-e2b-credentials',
                }
            },
        })
        mcp_netpol = mcp_enabled[('NetworkPolicy', 'fusion-e2b-sandbox')]['spec']
        self.assertIn(
            {
                'to': [{'podSelector': {'matchLabels': {'app.kubernetes.io/name': 'fusion-mcp-gateway'}}}],
                'ports': [{'protocol': 'TCP', 'port': 8093}],
            },
            mcp_netpol['egress'],
        )
        self.assertNotIn('fusion-lark-mcp', json.dumps(mcp_netpol['egress']))
        self.assertNotIn({'podSelector': {'matchLabels': {'fusion.io/e2b-sandbox': 'true'}}},
                         enabled[('NetworkPolicy', 'fusion-ministack')]['spec']['ingress'][0]['from'])
        protected_targets = ('fusion-postgresql', 'fusion-greptimedb', 'fusion-ministack') if HAS_GREPTIME_BUNDLE else ('fusion-postgresql', 'fusion-ministack')
        for protected in protected_targets:
            self.assertNotIn('e2b-sandbox', json.dumps(enabled[('NetworkPolicy', protected)]))

        deduped = render({
            'sandbox': {'taskProvider': {'type': 'e2b'}},
            'managedAgents': {
                'e2b': {
                    'enabled': True,
                    'apiURL': 'http://sandbox-manager.sandbox-system.svc.cluster.local:7788',
                    'existingSecret': 'fusion-e2b-credentials',
                    'taskTemplateID': 'fusion-shared-e2b',
                    'agentsTemplateID': 'fusion-shared-e2b',
                    'warmPools': {'enabled': True, 'taskReplicas': 2, 'agentsReplicas': 3},
                }
            },
        })
        self.assertEqual(deduped[('SandboxSet', 'fusion-shared-e2b')]['spec']['replicas'], 5)

        for invalid in (
            {'sandbox': {'taskProvider': {'type': 'agent-sandbox'}}},
            {'managedAgents': {'e2b': {'enabled': False}}},
            {'managedAgents': {'e2b': {'apiURL': ''}}},
            {'managedAgents': {'e2b': {'existingSecret': ''}}},
        ):
            with self.subTest(invalid=invalid):
                render(invalid, failure=True)

    def test_control_plane_uses_rolling_update_strategy(self):
        objects = render()
        strategy = objects['Deployment', 'fusion-control-plane']['spec']['strategy']
        self.assertEqual(strategy['type'], 'RollingUpdate')
        self.assertEqual(strategy['rollingUpdate'], {'maxSurge': 1, 'maxUnavailable': 0})

    def test_httproute_gateway_api_contract(self):
        objects = render({
            'service': {'name': 'fusion-http-custom'},
            'httpRoute': {
                'enabled': True,
                'hostnames': ['fusion.example.com'],
                'parentRefs': [{'name': 'fusion-alb-gateway', 'sectionName': 'https'}],
                'webhook': {
                    'enabled': True,
                    'hostnames': ['webhook.example.com'],
                },
            },
        })
        main_route = objects[('HTTPRoute', 'fusion-http')]['spec']
        self.assertEqual(main_route['hostnames'], ['fusion.example.com'])
        self.assertEqual(main_route['parentRefs'], [{'name': 'fusion-alb-gateway', 'sectionName': 'https'}])
        self.assertEqual(main_route['rules'][0]['backendRefs'], [{'name': 'fusion-http-custom', 'port': 8080}])

        webhook_route = objects[('HTTPRoute', 'fusion-webhook')]['spec']
        self.assertEqual(webhook_route['hostnames'], ['webhook.example.com'])
        self.assertEqual(webhook_route['parentRefs'], [{'name': 'fusion-alb-gateway', 'sectionName': 'https'}])
        self.assertEqual(webhook_route['rules'][0]['backendRefs'], [{'name': 'fusion-control-plane', 'port': 8081}])

        for invalid in (
            {'httpRoute': {'enabled': True, 'hostnames': [], 'parentRefs': [{'name': 'gw'}]}},
            {'httpRoute': {'enabled': True, 'hostnames': ['a.example.com'], 'parentRefs': []}},
            {'httpRoute': {'enabled': True, 'hostnames': ['a.example.com'], 'parentRefs': [{'name': 'gw'}], 'webhook': {'enabled': True, 'hostnames': []}}},
            {'service': {'type': 'LoadBalancer'}, 'publicURL': 'https://fusion.example.com', 'sandbox': {'publicGateway': False},
             'edge': {'enabled': True, 'host': 'fusion.example.com', 'image': 'registry.example/caddy@sha256:' + 'c' * 64},
             'httpRoute': {'enabled': True, 'hostnames': ['fusion.example.com'], 'parentRefs': [{'name': 'gw'}]}},
        ):
            with self.subTest(invalid=invalid):
                render(invalid, failure=True)

    def test_fusion_gateway_topologies_split_unified_and_sidecar(self):
        self.assertIn(
            "value must be one of 'split', 'unified', 'sidecar'",
            render({'gateway': {'topology': 'invalid'}}, failure=True),
        )
        self.assertIn(
            'gateway.egress.existingSecret',
            render({'gateway': {'topology': 'split', 'egress': {'enabled': True}}}, failure=True),
        )
        split = render({
            'gateway': {
                'topology': 'split',
                'egress': {'enabled': True, 'existingSecret': 'gw-secret', 'replicas': 2},
            },
        })
        self.assertIn(('Deployment', 'fusion-gateway-egress'), split)
        dep = split[('Deployment', 'fusion-gateway-egress')]['spec']
        self.assertEqual(dep['replicas'], 2)
        pod = dep['template']['spec']
        self.assertFalse(pod['automountServiceAccountToken'])
        self.assertEqual(pod['securityContext']['runAsUser'], 65532)
        ctr = pod['containers'][0]
        self.assertTrue(ctr['securityContext']['readOnlyRootFilesystem'])
        self.assertIn('--role=egress', ctr['args'])
        env_names = {e['name'] for e in ctr['env']}
        self.assertNotIn('FUSION_DATABASE_URL', env_names)
        self.assertNotIn('FUSION_MCP_GATEWAY_DATABASE_URL', env_names)
        e2b_netpol = split[('NetworkPolicy', 'fusion-e2b-sandbox')]['spec']
        self.assertIn(
            {'podSelector': {'matchLabels': {'app.kubernetes.io/name': 'fusion-control-plane'}}},
            e2b_netpol['egress'][1]['to'],
        )
        self.assertEqual(e2b_netpol['egress'][1]['ports'], [{'protocol': 'TCP', 'port': 8080}])
        self.assertIn(
            {'podSelector': {'matchLabels': {'app.kubernetes.io/name': 'fusion-gateway-egress'}}},
            e2b_netpol['egress'][2]['to'],
        )
        self.assertEqual(e2b_netpol['egress'][2]['ports'], [{'protocol': 'TCP', 'port': 8090}])

        unified = render({
            'gateway': {
                'topology': 'unified',
                'egress': {'enabled': True, 'existingSecret': 'gw-secret'},
            },
        })
        self.assertIn('--role=all', unified[('Deployment', 'fusion-gateway-egress')]['spec']['template']['spec']['containers'][0]['args'])

        sidecar = render({
            'gateway': {
                'topology': 'sidecar',
                'egress': {'enabled': True, 'existingSecret': 'gw-secret'},
            },
            'managedAgents': {
                'e2b': {'warmPools': {'enabled': True}},
            },
        })
        self.assertNotIn(('Deployment', 'fusion-gateway-egress'), sidecar)
        sb_tpl = sidecar[('SandboxSet', 'fusion-task-e2b')]['spec']['template']['spec']
        self.assertEqual(len(sb_tpl['initContainers']), 1)
        sc = sb_tpl['initContainers'][0]
        self.assertEqual(sc['restartPolicy'], 'Always')
        self.assertIn('--role=egress-sidecar', sc['args'])
        self.assertEqual(sc['securityContext']['runAsUser'], 65532)
        self.assertTrue(sc['securityContext']['readOnlyRootFilesystem'])
        sc_envs = {e['name'] for e in sc['env']}
        self.assertIn('FUSION_GATEWAY_SERVICE_TOKEN', sc_envs)
        self.assertIn('FUSION_SIDECAR_CONTROL_TOKEN', sc_envs)
        self.assertNotIn('FUSION_DATABASE_URL', sc_envs)

    def test_runtime_memory_limits_prestop_and_pdb(self):
        defaults = render({
            'mcpGateway': {'enabled': True, 'existingSecret': 'mcp-secret'},
        })
        cp_ctr = defaults['Deployment', 'fusion-control-plane']['spec']['template']['spec']['containers'][0]
        cp_envs = {item['name']: item.get('value') for item in cp_ctr['env']}
        self.assertEqual(cp_envs.get('GOMEMLIMIT'), '4096MiB')
        self.assertEqual(cp_ctr['lifecycle']['preStop']['exec']['command'], ['/bin/sh', '-c', 'sleep 5'])

        sgw_ctr = defaults['Deployment', 'fusion-sandbox-gateway']['spec']['template']['spec']['containers'][0]
        sgw_envs = {item['name']: item.get('value') for item in sgw_ctr['env']}
        self.assertEqual(sgw_envs.get('GOMEMLIMIT'), '3200MiB')
        self.assertEqual(sgw_ctr['lifecycle']['preStop']['exec']['command'], ['/bin/sh', '-c', 'sleep 5'])

        # distroless 镜像不得配置依赖 /bin/sh 的 preStop
        mcp_ctr = defaults['Deployment', 'fusion-mcp-gateway']['spec']['template']['spec']['containers'][0]
        mcp_envs = {item['name']: item.get('value') for item in mcp_ctr['env']}
        self.assertEqual(mcp_envs.get('GOMEMLIMIT'), '3200MiB')
        self.assertNotIn('lifecycle', mcp_ctr)

        # 默认单副本不渲染 PodDisruptionBudget
        self.assertNotIn(('PodDisruptionBudget', 'fusion-control-plane'), defaults)
        self.assertNotIn(('PodDisruptionBudget', 'fusion-mcp-gateway'), defaults)

        ha = render({
            'controlPlane': {'replicas': 2},
            'mcpGateway': {'enabled': True, 'existingSecret': 'mcp-secret', 'replicas': 2},
            'pdb': {'enabled': True, 'minAvailable': 1},
        })
        self.assertEqual(ha['PodDisruptionBudget', 'fusion-control-plane']['spec']['minAvailable'], 1)
        self.assertEqual(ha['PodDisruptionBudget', 'fusion-mcp-gateway']['spec']['minAvailable'], 1)


if __name__ == '__main__':
    unittest.main(verbosity=2)
