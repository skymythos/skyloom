#!/usr/bin/env python3
"""Run the native MaaS product against caller-owned disposable local storage."""
import argparse
import json
import os
from pathlib import Path
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import time
import urllib.request
from http.server import BaseHTTPRequestHandler, HTTPServer

ROOT = Path(__file__).resolve().parents[5]
STATE = Path(os.environ.get('FUSION_MAAS_REVIEW_STATE', str(ROOT / '.fusion/local-verify/maas-real-pages'))).resolve()


def gateway_source():
    configured = os.environ.get('AI_GATEWAY_SOURCE')
    if configured:
        return Path(configured).resolve()
    for parent in ROOT.parents:
        candidate = parent / 'opensource/ai-gateway'
        if (candidate / 'control-plane').is_dir():
            return candidate
    raise RuntimeError('Set AI_GATEWAY_SOURCE to the local ai-gateway repository')


SOURCE = gateway_source()
MANIFEST = STATE / 'maas-state.json'
LABEL = 'fusion.maas-real-pages'


def run(args, **kwargs):
    return subprocess.run(args, check=True, **kwargs)


def port():
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        return sock.getsockname()[1]


def load():
    return json.loads(MANIFEST.read_text())


def save(data):
    MANIFEST.write_text(json.dumps(data, indent=2))
    MANIFEST.chmod(0o600)


def wait(predicate, title, seconds=60):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        if predicate():
            return
        time.sleep(0.3)
    raise RuntimeError('Timed out: ' + title)


def healthy(url):
    try:
        with urllib.request.urlopen(url, timeout=2) as response:
            return response.status == 200
    except OSError:
        return False


def spawn(command, log):
    with (STATE / log).open('ab') as output:
        process = subprocess.Popen(command, cwd=STATE, stdout=output, stderr=output,
                                   start_new_session=True, env=environment(load()))
    return process.pid


def environment(data):
    env = {key: value for key, value in os.environ.items()
           if not key.startswith(('PLATFORM_', 'TURNSTILE_', 'OTEL_'))}
    env.update({
        'GOWORK': 'off', 'PLATFORM_ENV': 'smoke', 'PLATFORM_BOOTSTRAP_SECRET_ID': '',
        'PLATFORM_AUTH_JWT_SECRET': data['jwt'],
        'PLATFORM_AUTH_INTERNAL_API_TOKEN': data['internal_token'],
        'PLATFORM_CONFIG_ENCRYPT_KEY': data['encrypt_key'],
        'PLATFORM_DATA_GATEWAY_CALLBACK_TOKEN': data['gateway_token'],
        'PLATFORM_DATA_DATABASE_PRIMARY_DSN': f"postgres://controlplane:{data['db_password']}@127.0.0.1:{data['pg_port']}/controlplane?sslmode=disable",
        'PLATFORM_DATA_DATABASE_ANALYTICS_DSN': '',
        'PLATFORM_DATA_REDIS_ADDR': f"127.0.0.1:{data['redis_port']}",
        'PLATFORM_DATA_REDIS_PASSWORD': '', 'PLATFORM_DATA_REDIS_DB': '0',
        'PLATFORM_DATA_REDIS_TLS': 'false',
        'PLATFORM_SERVER_PUBLIC_HTTP_ADDR': f"127.0.0.1:{data['public_port']}",
        'PLATFORM_SERVER_INTERNAL_HTTP_ADDR': f"127.0.0.1:{data['inner_port']}",
        'PLATFORM_SERVER_CORS_ALLOWED_ORIGINS': data['url'],
        'PLATFORM_DATA_MODEL_CATALOG_BASE_URL': '',
        'PLATFORM_DATA_MODEL_CATALOG_API_KEY': '',
        'PLATFORM_DATA_LLM_GATEWAY_BASE_URL': '',
        'PLATFORM_DATA_LLM_GATEWAY_API_KEY': '',
        'PLATFORM_DATA_PROMETHEUS_BASE_URL': '',
        'PLATFORM_DATA_GATEWAY_INTERNAL_BASE_URL': data['upstream'],
    })
    overlay = STATE / 'maas-env.json'
    if overlay.exists():
        env.update(json.loads(overlay.read_text()))
    return env


def owned_container(name):
    result = subprocess.run(['docker', 'inspect', '--format', '{{index .Config.Labels "fusion.maas-real-pages"}}', name], capture_output=True, text=True)
    if result.returncode or result.stdout.strip() != str(STATE):
        raise RuntimeError('Container ownership does not match: ' + name)


def build_native(data, force=False):
    snapshot = STATE / 'source/control-plane'
    binary = STATE / 'maas-server'
    if binary.exists() and not force:
        return snapshot, binary
    print('Building native MaaS source snapshot', flush=True)
    if snapshot.exists():
        shutil.rmtree(snapshot)
    shutil.copytree(SOURCE / 'control-plane', snapshot,
                    ignore=shutil.ignore_patterns('node_modules', 'dist', '.react-router', 'bin', 'logs', '.cache'))
    (snapshot / 'console/node_modules').symlink_to(SOURCE / 'control-plane/console/node_modules', target_is_directory=True)
    with (STATE / 'maas-build.log').open('wb') as log:
        run(['npm', 'run', 'build'], cwd=snapshot / 'console', stdout=log, stderr=log, env=environment(data))
        run(['go', 'build', '-o', str(binary), './cmd/server'], cwd=snapshot, stdout=log, stderr=log, env=environment(data))
    return snapshot, binary


def refresh():
    data = load()
    snapshot, binary = build_native(data, force=True)
    pid = data.get('server_pid')
    if pid:
        command = subprocess.run(['ps', '-p', str(pid), '-o', 'command='], capture_output=True, text=True).stdout
        if command.strip():
            if str(STATE) not in command:
                raise RuntimeError('Refusing to replace an unrelated MaaS process')
            os.killpg(pid, signal.SIGTERM)
            wait(lambda: subprocess.run(['ps', '-p', str(pid)], stdout=subprocess.DEVNULL).returncode != 0,
                 'owned MaaS process termination', seconds=15)
    data['server_pid'] = spawn([str(binary), '-conf', str(snapshot / 'configs')], 'maas-server.log')
    save(data)
    wait(lambda: healthy(data['url'] + '/healthz'), 'refreshed MaaS health')
    print('MaaS refreshed with database retained: ' + data['url'])


def up():
    STATE.mkdir(parents=True, exist_ok=True)
    if MANIFEST.exists():
        data = load()
        for name in (data['postgres'], data['redis']):
            owned_container(name)
            run(['docker', 'start', name], stdout=subprocess.DEVNULL)
        if healthy(data['url'] + '/healthz'):
            print('MaaS ready: ' + data['url'])
            return
    else:
        suffix = secrets.token_hex(4)
        data = {key: secrets.token_hex(32) for key in ('jwt', 'internal_token', 'encrypt_key', 'gateway_token', 'db_password')}
        data.update({'postgres': 'fusion-maas-pages-pg-' + suffix, 'redis': 'fusion-maas-pages-redis-' + suffix,
                     'public_port': int(os.environ.get('FUSION_MAAS_REVIEW_MAAS_PORT') or port()), 'inner_port': port(), 'upstream_port': port(),
                     'schema_applied': False})
        data['url'] = f"http://127.0.0.1:{data['public_port']}"
        data['upstream'] = f"http://127.0.0.1:{data['upstream_port']}"
        save(data)
        run(['docker', 'run', '-d', '--name', data['postgres'], '--label', LABEL + '=' + str(STATE),
             '-e', 'POSTGRES_USER=controlplane', '-e', 'POSTGRES_DB=controlplane',
             '-e', 'POSTGRES_PASSWORD=' + data['db_password'], '-p', '127.0.0.1::5432', 'postgres:16-alpine'], stdout=subprocess.DEVNULL)
        run(['docker', 'run', '-d', '--name', data['redis'], '--label', LABEL + '=' + str(STATE),
             '-p', '127.0.0.1::6379', 'redis:7-alpine'], stdout=subprocess.DEVNULL)
    for key, number in (('postgres', 5432), ('redis', 6379)):
        address = subprocess.check_output(['docker', 'port', data[key], str(number) + '/tcp'], text=True).strip()
        if not address.startswith('127.0.0.1:') or '\n' in address:
            raise RuntimeError('Expected loopback-only container port')
        data['pg_port' if key == 'postgres' else 'redis_port'] = int(address.rsplit(':', 1)[1])
    save(data)
    wait(lambda: subprocess.run(['docker', 'exec', '-e', 'PGPASSWORD=' + data['db_password'], data['postgres'], 'psql', '-h', '127.0.0.1', '-U', 'controlplane', '-d', 'controlplane', '-At', '-c', 'SELECT 1'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0, 'PostgreSQL database readiness')
    if not data['schema_applied']:
        with (SOURCE / 'control-plane/migrations/001_schema.sql').open('rb') as schema, (STATE / 'maas-schema.log').open('wb') as log:
            run(['docker', 'exec', '-i', data['postgres'], 'psql', '-U', 'controlplane', '-d', 'controlplane', '-v', 'ON_ERROR_STOP=1'], stdin=schema, stdout=log, stderr=log)
        data['schema_applied'] = True
        save(data)
    snapshot, binary = build_native(data)
    data['upstream_pid'] = spawn([sys.executable, '-I', str(Path(__file__).resolve()), 'upstream', '--port', str(data['upstream_port']), '--state', str(STATE)], 'maas-upstream.log')
    save(data)
    data['server_pid'] = spawn([str(binary), '-conf', str(snapshot / 'configs')], 'maas-server.log')
    save(data)
    wait(lambda: healthy(data['url'] + '/healthz'), 'MaaS health')
    print('MaaS ready: ' + data['url'], flush=True)
    print('Local upstream: ' + data['upstream'], flush=True)
    if data.get('gateway_url'):
        gateway()


def gateway():
    data = load()
    if data.get('gateway_url') and healthy(data['gateway_url'] + '/health'):
        print('Gateway ready: ' + data['gateway_url'])
        return
    binary = STATE / 'maas-gateway'
    if not binary.exists():
        shutil.copy2(SOURCE / 'target/debug/tclaw-gateway', binary)
    data['gateway_port'] = data.get('gateway_port', int(os.environ.get('FUSION_MAAS_REVIEW_GATEWAY_PORT') or port()))
    data['gateway_metrics_port'] = data.get('gateway_metrics_port', port())
    data['gateway_url'] = f"http://127.0.0.1:{data['gateway_port']}"
    env = {key: value for key, value in os.environ.items() if not key.startswith(('PLATFORM_', 'REDIS_', 'LYRA_', 'GATEWAY_', 'OTEL_'))}
    env.update({'ADDR': f"127.0.0.1:{data['gateway_port']}",
                'METRICS_ADDR': f"127.0.0.1:{data['gateway_metrics_port']}",
                'REDIS_ADDR': f"127.0.0.1:{data['redis_port']}",
                'PLATFORM_GATEWAY_TOKEN': data['gateway_token'],
                'PLATFORM_USAGE_REPORT_URL': f"http://127.0.0.1:{data['inner_port']}/inner/api/v1/gateway/usage/report",
                'PLATFORM_HYDRATE_URL': f"http://127.0.0.1:{data['inner_port']}/inner/api/v1/apikey/hydrate",
                'GATEWAY_INSTANCE_ID': 'fusion-maas-real-pages',
                'GATEWAY_RUNTIME_SECRET_ID': '', 'RUNTIME_SECRET_ID': '',
                'LYRA_ENGINE_URL': '', 'RUST_LOG': 'info'})
    with (STATE / 'maas-gateway.log').open('ab') as output:
        process = subprocess.Popen([str(binary)], cwd=STATE, env=env, stdout=output, stderr=output, start_new_session=True)
    data['gateway_pid'] = process.pid
    save(data)
    wait(lambda: healthy(data['gateway_url'] + '/health'), 'Gateway health')
    print('Gateway ready: ' + data['gateway_url'])


def stop():
    data = load()
    for key in ('server_pid', 'upstream_pid', 'gateway_pid'):
        pid = data.get(key)
        if not pid:
            continue
        command = subprocess.run(['ps', '-p', str(pid), '-o', 'command='], capture_output=True, text=True).stdout
        if str(STATE) in command:
            try:
                os.killpg(pid, signal.SIGTERM)
            except ProcessLookupError:
                pass
    for name in (data['postgres'], data['redis']):
        owned_container(name)
        run(['docker', 'stop', name], stdout=subprocess.DEVNULL)
    print('Stopped only owned MaaS processes/containers; database data retained.')


def upstream(number):
    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            body = json.dumps({'object': 'list', 'data': [{'id': 'demo-local-model', 'object': 'model', 'owned_by': 'local-demo'}]}).encode()
            self.send_response(200)
            self.send_header('Content-Type', 'application/json')
            self.send_header('Content-Length', str(len(body)))
            self.end_headers()
            self.wfile.write(body)
    HTTPServer(('127.0.0.1', number), Handler).serve_forever()


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('action', choices=('up', 'stop', 'status', 'upstream', 'gateway', 'refresh'))
    parser.add_argument('--port', type=int)
    parser.add_argument('--state', type=Path)
    arguments = parser.parse_args()
    if arguments.state is not None and arguments.state.resolve() != STATE:
        raise RuntimeError('Process state does not match the selected environment')
    if arguments.action == 'up':
        up()
    elif arguments.action == 'stop':
        stop()
    elif arguments.action == 'refresh':
        refresh()
    elif arguments.action == 'gateway':
        gateway()
    elif arguments.action == 'upstream':
        upstream(arguments.port)
    else:
        current = load()
        print(json.dumps({'url': current['url'], 'healthy': healthy(current['url'] + '/healthz')}, indent=2))
