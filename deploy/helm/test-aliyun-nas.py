#!/usr/bin/env python3
"""离线验证 ACK NAS 前置 Chart 及只读预检，不连接集群。"""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
import yaml

ROOT = Path(__file__).resolve().parent
CHART = ROOT / 'fusion-aliyun-nas'
CHECK = ROOT.parent / 'prerequisites/aliyun-nas/check.py'


class NasTests(unittest.TestCase):
    def render(self, *args):
        return subprocess.run(['helm', 'template', 'fusion-nas', str(CHART), *args], capture_output=True, text=True)

    def test_storage_lifecycle_and_protocol(self):
        for version in ('3', '4.0'):
            result = self.render('--set-string', 'server=nas.example.com:/fusion', '--set-string', f'nfsVersion={version}')
            self.assertEqual(result.returncode, 0, result.stderr)
            resources = list(yaml.safe_load_all(result.stdout))
            self.assertEqual(len(resources), 1)
            sc = resources[0]
            self.assertEqual(sc['kind'], 'StorageClass')
            self.assertEqual(sc['metadata']['name'], 'fusion-nas')
            self.assertEqual(sc['metadata']['annotations']['helm.sh/resource-policy'], 'keep')
            self.assertNotIn('namespace', sc['metadata'])
            self.assertEqual(sc['provisioner'], 'nasplugin.csi.alibabacloud.com')
            self.assertEqual(sc['parameters']['volumeAs'], 'subpath')
            self.assertEqual(sc['parameters']['server'], 'nas.example.com:/fusion')
            self.assertEqual(sc['reclaimPolicy'], 'Retain')
            self.assertIn(f'vers={version}', sc['mountOptions'])

    def test_missing_or_invalid_configuration_fails(self):
        for args in [[], ['--set-string', 'server=https://nas.example.com'],
                     ['--set-string', 'server=nas.example.com:/fusion', '--set-string', 'nfsVersion=2'],
                     ['--set-string', 'server=nas.example.com:/fusion', '--set-string', 'storageClassName=Bad_Name']]:
            self.assertNotEqual(self.render(*args).returncode, 0)

    def test_ack_uses_nas_only_for_sandbox(self):
        spec = importlib.util.spec_from_file_location('chart_tests', ROOT / 'test-chart.py')
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        objects = module.render(module.cloud_values(), 'aliyun')
        self.assertIn('-development-environment-storage-class=fusion-nas', module.cp(objects)['containers'][0]['args'])
        pg = objects['StatefulSet', 'fusion-postgresql']
        self.assertEqual(pg['spec']['volumeClaimTemplates'][0]['spec']['storageClassName'], 'alicloud-disk-topology-alltype')
        for profile in ('local', 'aws'):
            values = yaml.safe_load((ROOT / 'environments' / f'{profile}.yaml').read_text())
            self.assertNotEqual(values['sandbox']['storageClass'], 'fusion-nas')

    def test_read_only_preflight_handles_managed_provisioner_and_failures(self):
        with tempfile.TemporaryDirectory() as tmp:
            fake = Path(tmp) / 'kubectl'
            fake.write_text('''#!/usr/bin/env python3
import json,os,sys
a=sys.argv[1:]
assert a[:3]==['--context','fixture','get'], a
assert 'secret' not in a and 'deployment' not in a, a
mode=os.environ['NAS_TEST_MODE']
if mode=='forbidden': sys.exit(1)
if a[3]=='csidriver': data={}
elif a[3]=='daemonset': data={'status':{'desiredNumberScheduled':2,'numberReady':0 if mode=='unready' else 2}}
elif a[3]=='storageclass': data={'provisioner':'wrong' if mode=='wrong-driver' else 'nasplugin.csi.alibabacloud.com','parameters':{'volumeAs':'sharepath' if mode=='shared' else 'subpath','server':'nas.example:/fusion'},'reclaimPolicy':'Delete' if mode=='delete' else 'Retain'}
else: sys.exit(2)
print(json.dumps(data))
''')
            fake.chmod(0o755)
            for mode in ('ok', 'forbidden', 'unready', 'wrong-driver', 'shared', 'delete'):
                result = subprocess.run(['python3', str(CHECK), '--context', 'fixture'], capture_output=True, text=True,
                                        env=dict(os.environ, PATH=tmp + os.pathsep + os.environ['PATH'], NAS_TEST_MODE=mode))
                self.assertEqual(result.returncode == 0, mode == 'ok', result.stderr)


if __name__ == '__main__':
    unittest.main(verbosity=2)
