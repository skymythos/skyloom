#!/usr/bin/env python3
"""验证一键本地部署的配置顺序、只读预检、失败传播和敏感输出边界；不连接集群。"""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


REPO_ROOT = Path(__file__).resolve().parents[2]
ROOT = REPO_ROOT / 'deploy' / 'helm'
FAKE_TOOL = '''#!/usr/bin/env python3
import json, os, sys
name = os.path.basename(sys.argv[0])
with open(os.environ['CALLS'], 'a') as stream:
    stream.write(json.dumps([name] + sys.argv[1:]) + '\\n')
if name == 'helm' and '--dry-run=server' in sys.argv:
    print('fixture-secret-must-not-appear-in-output')
if name == os.environ.get('FAIL_TOOL'):
    sys.exit(17)
'''


class LocalDeployTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.bin = self.root / 'bin'
        self.bin.mkdir()
        self.script = self.root / 'deploy/helm/deploy-local.sh'
        self.script.parent.mkdir(parents=True)
        shutil.copyfile(ROOT / 'deploy-local.sh', self.script)
        guard = self.root / 'deploy/tools/check-capability-materializer-deployment.sh'
        guard.parent.mkdir(parents=True)
        guard.write_text(FAKE_TOOL)
        guard.chmod(0o755)
        bridge = self.root / 'deploy/tools/deploy-lyra-bridge.sh'
        bridge.write_text(FAKE_TOOL)
        bridge.chmod(0o755)
        for name in ['helm', 'kubectl', 'jq']:
            path = self.bin / name
            path.write_text(FAKE_TOOL)
            path.chmod(0o755)
        self.private = self.root / 'private values.yaml'
        self.private.write_text('secrets: {setupToken: fixture-only}\n')
        self.site = self.root / 'site values.yaml'
        self.site.write_text('lightrag: {required: false}\n')
        self.calls_file = self.root / 'calls.jsonl'
        self.env = {key: value for key, value in os.environ.items()
                    if not key.startswith('FUSION_')}
        self.env.update(PATH=str(self.bin) + ':' + os.environ['PATH'],
                        CALLS=str(self.calls_file))

    def run_script(self, *args, **env):
        return subprocess.run(['bash', str(self.script), *map(str, args)],
                              env=dict(self.env, **env), capture_output=True, text=True)

    def calls(self, name=None):
        rows = [json.loads(line) for line in self.calls_file.read_text().splitlines()] \
            if self.calls_file.exists() else []
        return [row for row in rows if name is None or row[0] == name]

    def test_install_preserves_value_order_and_final_delivery_gate(self):
        images = self.root / 'images.yaml'
        images.write_text('images: {}\n')
        result = self.run_script(self.private, '-f', images, '--values', self.site)
        self.assertEqual(result.returncode, 0, result.stderr)
        args = self.calls('helm')[0]
        files = [args[i + 1] for i, arg in enumerate(args) if arg == '--values']
        self.assertEqual(files, [str(self.root / 'deploy/helm/environments/local.yaml'),
                                 str(self.private), str(images), str(self.site)])
        self.assertGreater(args.index('lightrag.required=true'), args.index(str(self.site)))
        self.assertNotIn('--dry-run=server', args)
        self.assertEqual(len(self.calls('check-capability-materializer-deployment.sh')), 1)

    def test_default_target_and_orbstack_override_choose_matching_presets(self):
        for context, preset in [('minikube', 'minikube'), ('minikube-ubuntu', 'minikube'), ('orbstack', 'local')]:
            with self.subTest(context=context):
                result = self.run_script(self.private, FUSION_KUBE_CONTEXT=context)
                self.assertEqual(result.returncode, 0, result.stderr)
                args = self.calls('helm')[-1]
                self.assertEqual(args[args.index('--kube-context') + 1], context)
                self.assertEqual(args[args.index('--values') + 1],
                                 str(self.root / f'deploy/helm/environments/{preset}.yaml'))
        self.assertIn('context=orbstack', self.run_script('--help').stdout)

    def test_environment_file_and_explicit_target_are_forwarded(self):
        result = self.run_script('-f', self.site, FUSION_HELM_VALUES=str(self.private),
                                 FUSION_KUBE_CONTEXT='test-context', FUSION_HELM_NAMESPACE='test-ns',
                                 FUSION_HELM_RELEASE='test-release', FUSION_HELM_TIMEOUT='20m')
        self.assertEqual(result.returncode, 0, result.stderr)
        for row in self.calls():
            self.assertIn('test-context', row)
        args = self.calls('helm')[0]
        for value in ['test-ns', 'test-release', '20m', str(self.private)]:
            self.assertIn(value, args)

    def test_check_uses_server_lookup_without_install_or_guard_or_secret_output(self):
        result = self.run_script('--check', self.private)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(self.calls('helm')), 1)
        self.assertIn('--dry-run=server', self.calls('helm')[0])
        self.assertIn('--hide-secret', self.calls('helm')[0])
        self.assertEqual(self.calls('check-capability-materializer-deployment.sh'), [])
        self.assertNotIn('fixture-secret', result.stdout + result.stderr)
        self.assertTrue(all('get' in row for row in self.calls('kubectl')))

    def test_positional_private_file_overrides_environment(self):
        result = self.run_script(self.private, FUSION_HELM_VALUES='/does/not/exist')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn(str(self.private), self.calls('helm')[0])

    def test_bad_arguments_fail_before_any_cluster_access(self):
        for args in [[], [self.private, '-f'], [self.private, '-f', '/missing'],
                     [self.private, self.site], [self.private, '--unknown'], ['/missing']]:
            with self.subTest(args=args):
                result = self.run_script(*args)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(self.calls(), [])

    def test_help_needs_neither_configuration_nor_cluster(self):
        result = self.run_script('--help')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('--check', result.stdout)
        self.assertEqual(self.calls(), [])

    def test_cluster_failure_stops_before_helm(self):
        result = self.run_script(self.private, FAIL_TOOL='kubectl')
        self.assertEqual(result.returncode, 17)
        self.assertEqual(self.calls('helm'), [])

    def test_helm_failure_stops_before_post_deploy_check(self):
        for mode in [[], ['--check']]:
            with self.subTest(mode=mode):
                result = self.run_script(self.private, *mode, FAIL_TOOL='helm')
                self.assertEqual(result.returncode, 17)
                self.assertEqual(self.calls('check-capability-materializer-deployment.sh'), [])

    def test_post_deploy_failure_is_not_reported_as_success(self):
        result = self.run_script(self.private, FAIL_TOOL='check-capability-materializer-deployment.sh')
        self.assertEqual(result.returncode, 17)
        self.assertNotIn('安装/升级及部署配置检查通过', result.stdout)


    def test_with_lyra_runs_bridge_phases_in_order(self):
        result = self.run_script('--with-lyra', self.private, '-f', self.site)
        self.assertEqual(result.returncode, 0, result.stderr)
        names = [row[0] for row in self.calls() if row[0] in ('deploy-lyra-bridge.sh', 'helm', 'check-capability-materializer-deployment.sh')]
        self.assertEqual(names, ['deploy-lyra-bridge.sh', 'helm', 'deploy-lyra-bridge.sh', 'check-capability-materializer-deployment.sh'])
        bridges = self.calls('deploy-lyra-bridge.sh')
        self.assertEqual(bridges[0][1:3], ['--phase', 'pre-secrets'])
        self.assertEqual(bridges[1][1:3], ['--phase', 'install'])

    def test_with_lyra_check_runs_preflight_only_without_mutating(self):
        result = self.run_script('--with-lyra', '--check', self.private)
        self.assertEqual(result.returncode, 0, result.stderr)
        bridges = self.calls('deploy-lyra-bridge.sh')
        self.assertEqual(len(bridges), 1)
        self.assertEqual(bridges[0][1:3], ['--phase', 'check'])
        self.assertEqual(self.calls('check-capability-materializer-deployment.sh'), [])
        self.assertNotIn('fixture-secret', result.stdout + result.stderr)


if __name__ == '__main__':
    unittest.main()
