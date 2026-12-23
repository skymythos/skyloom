#!/usr/bin/env python3
"""用假的 helm、kubectl、curl 和镜像推送脚本离线检查 deploy-agents-e2e.sh。依赖 jq。"""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent
SCRIPT = ROOT / 'deploy-agents-e2e.sh'
API_KEY = 'test-apigo-key-DO-NOT-LEAK-0123456789'
PRODUCER = 'localhost:5001/fusion-control-plane@sha256:' + 'a' * 64
CATALOG = json.loads((ROOT / 'agents_e2e/models.json').read_text())

# 每个假命令把 argv 追加到 calls.jsonl，测试据此检查参数顺序和密钥不进入 argv。
RECORD = '''#!/usr/bin/env python3
import json, os, sys
with open(os.environ['FAKE_CALLS'], 'a') as log:
    log.write(json.dumps([os.path.basename(sys.argv[0])] + sys.argv[1:]) + '\\n')
'''

FAKE_KUBECTL = RECORD + '''
import time
args = sys.argv[1:]
captures = os.environ['FAKE_SECRETS']
if 'port-forward' in args:
    time.sleep(60)
elif 'create' in args and 'secret' in args:
    name = args[args.index('generic') + 1]
    data = {}
    for arg in args:
        if arg.startswith('--from-file='):
            key, path = arg[len('--from-file='):].split('=', 1)
            data[key] = sys.stdin.read() if path == '/dev/stdin' else open(path).read()
    with open(os.path.join(captures, name + '.json'), 'w') as out:
        json.dump(data, out)
    print('kind: Secret')
elif 'apply' in args:
    sys.stdin.read()
'''

# 假的 Control Plane API。请求追加到 requests.jsonl；网关和平台凭据保存在 FAKE_API 目录中，所以重复运行能读到上一次的结果。
FAKE_CURL = RECORD + '''
from pathlib import Path
args = sys.argv[1:]
url = next(a for a in args if a.startswith('http://'))
method = args[args.index('--request') + 1] if '--request' in args else 'GET'
body = sys.stdin.read() if '--data-binary' in args else ''
path, _, query = ('/' + url.split('/', 3)[3]).partition('?')
headers = [args[i + 1] for i, a in enumerate(args) if a == '--header']
api = Path(os.environ['FAKE_API'])
with open(api / 'requests.jsonl', 'a') as log:
    log.write(json.dumps({'method': method, 'path': path, 'query': query, 'body': body, 'headers': headers}) + '\\n')
gateway, credential, runtime = api / 'gateway.json', api / 'credential.json', api / 'runtime.json'
workspace_credential = api / 'workspace-credential.json'
fixed = {
    ('GET', '/readyz'): {'status': 'ready'},
    ('POST', '/auth/setup'): {'userId': 'admin-1'},
    ('POST', '/auth/login'): {},
    ('GET', '/api/v1/auth/me'): {'data': {'workspaceMemberships': [
        {'workspaceId': 'ws-other', 'workspacePublic': False},
        {'workspaceId': 'ws-public', 'workspacePublic': True}]}},
    ('POST', '/api/v1/workspace-access/member-create'): {'data': {'initialPassword': 'member-initial-secret'}},
}
status, value = 200, fixed.get((method, path))
if (method, path) == ('GET', '/api/v1/llm-gateway/get'):
    status = int(os.environ.get('FAKE_GATEWAY_STATUS', '200' if gateway.exists() else '404'))
    value = {'data': json.loads(gateway.read_text())} if status == 200 else {'code': 'not_found'}
elif (method, path) == ('POST', '/api/v1/llm-gateway/save'):
    saved = json.loads(body)['gateway']
    saved['revision'] += 1
    gateway.write_text(json.dumps(saved))
    value = {'data': saved}
elif (method, path) == ('GET', '/api/v1/platform-llm-credential/status'):
    value = {'data': [json.loads(credential.read_text())] if credential.exists() else []}
elif (method, path) == ('POST', '/api/v1/platform-llm-credential/set'):
    request = json.loads(body)
    state = {'gatewayId': request['gatewayId'], 'configured': True, 'revision': request['expectedRevision'] + 1}
    credential.write_text(json.dumps(state))
    value = {'data': state}
elif (method, path) == ('GET', '/api/v1/workspace-llmcredential/status'):
    value = {'data': [json.loads(workspace_credential.read_text())] if workspace_credential.exists() else []}
elif (method, path) == ('POST', '/api/v1/workspace-llmcredential/set'):
    request = json.loads(body)
    state = {'workspaceId': request['workspaceId'], 'gatewayId': request['gatewayId'], 'configured': True, 'revision': request['expectedRevision'] + 1}
    workspace_credential.write_text(json.dumps(state))
    value = {'data': state}
elif (method, path) == ('GET', '/api/v1/sandbox-runtime/get'):
    stored = json.loads(runtime.read_text()) if runtime.exists() else {'revision': 3, 'workflow': {'image': 'img'}, 'development': {'images': [{'id': 'ubuntu-24-04', 'image': 'dev-img'}]}, 'agents': {'image': 'img', 'resources': {'id': 'agents', 'name': 'Agents', 'cpuRequestMillis': 2000, 'memoryRequestMiB': 4096, 'cpuLimitMillis': 2000, 'memoryLimitMiB': 4096}}}
    value = {'data': stored}
elif (method, path) == ('POST', '/api/v1/sandbox-runtime/save'):
    request = json.loads(body)
    saved = dict(request['catalog'], revision=request['expectedRevision'] + 1)
    runtime.write_text(json.dumps(saved))
    value = {'data': saved}
elif value is None:
    status, value = 404, {'code': 'not_found'}
if '--write-out' in args:
    Path(args[args.index('--output') + 1]).write_text(json.dumps(value))
    print(status, end='')
elif status >= 400:
    sys.exit(22)
elif '--output' not in args:
    print(json.dumps(value))
'''

FAKE_PUSH = RECORD + f'''
with open(sys.argv[1], 'w') as out:
    out.write('images:\\n  controlPlane: {PRODUCER}\\n  runtime: localhost:5001/runtime@sha256:{'c' * 64}\\n')
'''


@unittest.skipUnless(shutil.which('jq'), 'jq is required')
class DeployAgentsE2ETests(unittest.TestCase):
    def setUp(self):
        self.temp = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.temp)
        bin_dir = self.temp / 'bin'
        bin_dir.mkdir()
        for name, body in (('helm', RECORD), ('kubectl', FAKE_KUBECTL), ('curl', FAKE_CURL), ('push', FAKE_PUSH)):
            fake = bin_dir / name
            fake.write_text(body)
            fake.chmod(0o755)
        for name in ('secrets', 'api'):
            (self.temp / name).mkdir()
        (self.temp / '.config' / 'fusion').mkdir(parents=True, exist_ok=True)
        self.key = self.temp / '.config' / 'fusion' / 'llm-api-key'
        self.key.write_text(API_KEY + '\n')
        self.state = self.temp / 'state'
        self.env = dict(os.environ, PATH=f'{bin_dir}:{os.environ["PATH"]}',
                        FAKE_CALLS=str(self.temp / 'calls.jsonl'), FAKE_SECRETS=str(self.temp / 'secrets'),
                        FAKE_API=str(self.temp / 'api'),
                        FUSION_PUSH_LOCAL_REGISTRY=str(bin_dir / 'push'), FUSION_AGENTS_E2E_STATE=str(self.state),
                        HOME=str(self.temp), FUSION_AGENTS_E2E_READY_ATTEMPTS='1')

    def run_script(self):
        return subprocess.run(['sh', str(SCRIPT)], env=self.env, capture_output=True, text=True, timeout=60)

    def calls(self, tool=None):
        path = self.temp / 'calls.jsonl'
        rows = [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []
        return [row if tool is None else row[1:] for row in rows if tool is None or row[0] == tool]

    def requests(self, method=None, path=None):
        log = self.temp / 'api/requests.jsonl'
        rows = [json.loads(line) for line in log.read_text().splitlines()] if log.exists() else []
        return [r for r in rows if (method is None or r['method'] == method) and (path is None or r['path'] == path)]

    def secret(self, name):
        return json.loads((self.temp / 'secrets' / f'{name}.json').read_text())

    def test_missing_key_file_stops_before_cluster_changes(self):
        for value in (None, ''):
            with self.subTest(value=value):
                if value is None:
                    self.key.unlink()
                else:
                    self.key.write_text(value)
                result = self.run_script()
                self.assertNotEqual(result.returncode, 0)
                self.assertIn('.config/fusion/llm-api-key', result.stderr)
                self.assertEqual(self.calls(), [])

    def test_single_install_order_and_credentials(self):
        result = self.run_script()
        self.assertEqual(result.returncode, 0, result.stderr)
        installs = self.calls('helm')
        self.assertEqual(len(installs), 1)
        args = installs[0]
        self.assertEqual(args[:2], ['upgrade', '--install'])
        preset = args.index(str(ROOT / 'agents-e2e.yaml'))
        self.assertLess(preset, args.index(str(self.state / 'images.yaml')))
        self.assertLess(args.index(str(self.state / 'images.yaml')), args.index(str(self.state / 'private-values.json')))
        self.assertEqual(args[args.index('--kube-context') + 1], 'orbstack')
        self.assertNotIn('lightrag.required=true', args)
        self.assertIn('managedAgents.e2b.existingSecret=fusion-agents-e2e-e2b', args)
        self.assertFalse(any(arg.startswith('automation.enabled=') or arg.startswith('automation.existingSecret') or arg.startswith('automation.controlPlane') for arg in args))
        self.assertFalse(any('rollout' in args and 'restart' in args for args in self.calls('kubectl')))
        rows = self.calls()
        install_idx = next(i for i, row in enumerate(rows) if row[0] == 'helm')
        credential = next(i for i, row in enumerate(rows) if row[0] == 'curl' and any('platform-llm-credential/set' in a for a in row))
        self.assertLess(install_idx, credential)
        self.assertEqual(len(self.requests('POST', '/api/v1/platform-llm-credential/set')), 1)

    def test_secrets_stay_out_of_argv_output_and_kubernetes(self):
        result = self.run_script()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse((self.temp / 'secrets' / 'fusion-automation-control-plane.json').exists())
        self.assertFalse((self.state / 'routine-ingress-secret').exists())
        self.assertFalse((self.state / 'routine-producer-image').exists())
        self.assertFalse((self.temp / 'secrets' / 'fusion-worker-secrets.json').exists())
        argv = json.dumps(self.calls())
        credentials = (self.state / 'credentials.env').read_text()
        for value in (API_KEY, PRODUCER, 'member-initial-secret'):
            with self.subTest(value=value[:12]):
                self.assertNotIn(value, argv)
                self.assertNotIn(value, result.stdout + result.stderr)
        # ApiGo 密钥不进入任何 Kubernetes Secret 或状态目录。
        for path in list((self.temp / 'secrets').iterdir()) + list(self.state.iterdir()):
            self.assertNotIn(API_KEY, path.read_text(errors='replace'), path.name)
        self.assertFalse((self.state / 'admin.cookies').exists())
        self.assertIn("FUSION_E2E_MEMBER_PASSWORD='member-initial-secret'", credentials)
        self.assertEqual((self.state / 'credentials.env').stat().st_mode & 0o777, 0o600)

    def test_platform_gateway_and_credential_contract(self):
        result = self.run_script()
        self.assertEqual(result.returncode, 0, result.stderr)
        saves = self.requests('POST', '/api/v1/llm-gateway/save')
        self.assertEqual(len(saves), 1)
        save = json.loads(saves[0]['body'])
        gateway = save['gateway']
        self.assertEqual((save['expectedRevision'], gateway['revision'], gateway['id'], gateway['baseUrl']),
                         (0, 0, 'apigo', 'https://api.apigo.ai'))
        self.assertEqual(gateway['protocols'], ['anthropic-messages', 'openai-chat-completions', 'openai-responses'])
        models = {m['logicalName']: m for m in gateway['models']}
        self.assertEqual(set(models), {m['name'] for m in CATALOG['models']})
        self.assertEqual(models['claude-sonnet-5'], {
            'logicalName': 'claude-sonnet-5', 'providerId': 'apigo', 'modelId': 'claude-sonnet-5', 'protocol': 'anthropic-messages',
            'pricing': {'inputUsdPerMillion': 2, 'outputUsdPerMillion': 10, 'cacheReadUsdPerMillion': 0.2, 'cacheWriteUsdPerMillion': 2.5}})
        self.assertEqual((models['gpt-5.6-luna-chat']['contextWindowTokens'], models['gpt-5.6-luna-chat']['maxOutputTokens']), (1050000, 128000))
        self.assertNotIn('baseUrl', models['gpt-5.6-luna'])
        credential = self.requests('POST', '/api/v1/platform-llm-credential/set')[0]
        self.assertEqual(json.loads(credential['body']), {'gatewayId': 'apigo', 'apiKey': API_KEY, 'expectedRevision': 0})
        workspace = self.requests('POST', '/api/v1/workspace-llmcredential/set')[0]
        self.assertEqual(json.loads(workspace['body']), {'workspaceId': 'ws-public', 'gatewayId': 'apigo', 'apiKey': API_KEY, 'expectedRevision': 0})
        self.assertTrue(any(h.startswith('Idempotency-Key: ') and len(h) > 20 for h in credential['headers']))
        self.assertNotIn(API_KEY, json.dumps(credential['headers']) + credential['query'])
        login = self.requests('POST', '/auth/login')[-1]
        self.assertEqual(json.loads(login['body'])['email'], 'admin@fusion-e2e.test')

    def test_rerun_keeps_gateway_and_rotates_credential_revision(self):
        self.assertEqual(self.run_script().returncode, 0)
        first = (self.state / 'credentials.env').read_text()
        private_values = (self.state / 'private-values.json').read_text()
        (self.temp / 'calls.jsonl').unlink()
        (self.temp / 'api/requests.jsonl').unlink()
        result = self.run_script()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.state / 'credentials.env').read_text(), first)
        self.assertEqual((self.state / 'private-values.json').read_text(), private_values)
        self.assertEqual(self.requests('POST', '/api/v1/sandbox-runtime/save'), [])
        self.assertEqual(len(self.calls('helm')), 1)
        self.assertFalse(any('/auth/setup' in ' '.join(args) for args in self.calls('curl')))
        self.assertEqual(self.requests('POST', '/api/v1/llm-gateway/save'), [])
        credential = json.loads(self.requests('POST', '/api/v1/platform-llm-credential/set')[0]['body'])
        self.assertEqual(credential['expectedRevision'], 1)
        workspace = json.loads(self.requests('POST', '/api/v1/workspace-llmcredential/set')[0]['body'])
        self.assertEqual(workspace['expectedRevision'], 1)

    def test_run_sandbox_fits_the_local_node_and_uses_the_deployed_runtime(self):
        result = self.run_script()
        self.assertEqual(result.returncode, 0, result.stderr)
        saves = self.requests('POST', '/api/v1/sandbox-runtime/save')
        self.assertEqual(len(saves), 1)
        save = json.loads(saves[0]['body'])
        self.assertEqual(save['expectedRevision'], 3)
        self.assertEqual(save['catalog']['agents']['resources'], {'id': 'agents', 'name': 'Agents', 'cpuRequestMillis': 250, 'memoryRequestMiB': 768, 'cpuLimitMillis': 2000, 'memoryLimitMiB': 4096})
        runtime = 'localhost:5001/runtime@sha256:' + 'c' * 64
        self.assertEqual(save['catalog']['agents']['image'], runtime)
        self.assertEqual(save['catalog']['workflow']['image'], runtime)
        self.assertEqual(save['catalog']['development']['images'][0], {'id': 'ubuntu-24-04', 'image': runtime})
        self.assertNotIn('serverless', save['catalog'])

    def test_gateway_lookup_error_stops_the_script(self):
        self.env['FAKE_GATEWAY_STATUS'] = '500'
        result = self.run_script()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('HTTP 500', result.stderr)
        self.assertEqual(self.requests('POST', '/api/v1/platform-llm-credential/set'), [])


if __name__ == '__main__':
    unittest.main()
