"""共享 Gateway 合同：添加、幂等、更新不删除其他 listener，并保护并发写入。"""
import copy
import importlib.util
from pathlib import Path
import unittest

source = Path(__file__).resolve().parents[2] / 'deploy/tools/configure-local-orbstack-gateway.py'
spec = importlib.util.spec_from_file_location('local_gateway', source)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class ListenerPatchTest(unittest.TestCase):
    def setUp(self):
        self.current = {'metadata': {'uid': 'shared-gateway'}, 'spec': {
            'gatewayClassName': 'envoy-gateway', 'listeners': [
                {'name': 'http', 'port': 80, 'protocol': 'HTTP'},
                {'name': 'another-team', 'port': 8443, 'protocol': 'HTTPS'},
            ], 'addresses': [{'type': 'IPAddress', 'value': '127.0.0.1'}],
        }}
        self.desired = {'spec': {'gatewayClassName': 'envoy-gateway', 'listeners': [
            {'name': 'fusion-https', 'port': 443, 'protocol': 'HTTPS'},
        ]}}

    def test_add_preserves_existing_and_checks_identity_and_spec(self):
        before = copy.deepcopy(self.current)
        patch = module.listener_patch(self.current, self.desired)
        self.assertEqual(patch[0], {'op': 'test', 'path': '/metadata/uid', 'value': 'shared-gateway'})
        self.assertEqual(patch[1], {'op': 'test', 'path': '/spec', 'value': before['spec']})
        self.assertEqual(patch[2]['value'][:2], before['spec']['listeners'])
        self.assertEqual(len(patch[2]['value']), 3)
        self.assertEqual(self.current, before)

    def test_repeat_is_noop_and_updates_only_owned_listener(self):
        self.current['spec']['listeners'] += copy.deepcopy(self.desired['spec']['listeners'])
        self.assertEqual(module.listener_patch(self.current, self.desired), [])
        self.desired['spec']['listeners'][0]['hostname'] = 'fusion.localhost'
        patch = module.listener_patch(self.current, self.desired)
        self.assertEqual(patch[2]['value'][:2], self.current['spec']['listeners'][:2])
        self.assertEqual(patch[2]['value'][2]['hostname'], 'fusion.localhost')

    def test_different_gateway_class_fails(self):
        self.current['spec']['gatewayClassName'] = 'another-controller'
        with self.assertRaises(ValueError):
            module.listener_patch(self.current, self.desired)


if __name__ == '__main__':
    unittest.main()
