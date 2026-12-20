"""在隔离数据库运行正式 Fusion 页面；非本任务的集群和存储不被访问。"""
from pathlib import Path
import json
import os
import secrets
import socket
import subprocess
import sys
import time
import urllib.request

ROOT = Path(__file__).resolve().parents[5]
STATE = Path(os.environ.get('FUSION_MAAS_REVIEW_STATE', str(ROOT / '.fusion/local-verify/maas-real-pages'))).resolve() / 'fusion'
RECEIPT = STATE / 'state.json'
LABEL = 'fusion.maas-real-pages=fusion'


def run(args, **kwargs):
    return subprocess.run(args, check=True, text=True, **kwargs)


def free_port():
    with socket.socket() as connection:
        connection.bind(('127.0.0.1', 0))
        return connection.getsockname()[1]


def write_private(path, value):
    if not path.exists():
        path.write_text(value)
    path.chmod(0o600)


def wait_postgres(container):
    for _ in range(120):
        result = subprocess.run(['docker', 'exec', container, 'psql', '-U', 'postgres', '-d', 'fusion', '-tAc', 'SELECT 1'], capture_output=True, text=True)
        if result.returncode == 0 and result.stdout.strip() == '1':
            return
        time.sleep(0.5)
    raise RuntimeError('隔离 PostgreSQL 未就绪')


def wait_http(url, container):
    for _ in range(120):
        running = subprocess.check_output(['docker', 'inspect', '-f', '{{.State.Running}}', container], text=True).strip()
        if running != 'true':
            raise RuntimeError('服务已退出；查看状态目录中的日志')
        try:
            with urllib.request.urlopen(url, timeout=1) as response:
                if response.status == 200:
                    return
        except OSError:
            time.sleep(0.5)
    raise RuntimeError('服务启动超时')


def stop(state):
    for name in state['containers']:
        label = subprocess.check_output(['docker', 'inspect', '-f', '{{index .Config.Labels "fusion.maas-real-pages"}}', name], text=True).strip()
        if label != 'fusion':
            raise RuntimeError('Refusing to stop an unrelated container')
        run(['docker', 'stop', name], stdout=subprocess.DEVNULL)
    print('已停止本任务 Fusion 服务；数据库容器和数据已保留。')


def build(image):
    STATE.mkdir(parents=True, exist_ok=True)
    target = subprocess.check_output(['docker', 'image', 'inspect', '-f', '{{.Architecture}}', image], text=True).strip()
    env = {**os.environ, 'GOOS': 'linux', 'GOARCH': target, 'CGO_ENABLED': '0', 'GOWORK': 'off'}
    with (STATE / 'build.log').open('w') as output:
        run(['go', 'build', '-o', str(STATE / 'control-plane'), './cmd/control-plane'], cwd=ROOT / 'components/control-plane', env=env, stdout=output, stderr=output)
    with (STATE / 'web-build.log').open('w') as output:
        run(['pnpm', '--dir', 'components/console/web', 'build'], cwd=ROOT, stdout=output, stderr=output)
    return target


def environment(web_port, runner):
    env = {
        'FUSION_DATABASE_URL': 'postgres://postgres@review-postgres:5432/fusion?sslmode=disable',
        'FUSION_PUBLIC_BASE_URL': 'http://127.0.0.1:%s' % web_port,
        'FUSION_ENCRYPTION_KEY_FILE': '/state/platform.key', 'FUSION_SETUP_TOKEN': 'maas-real-pages-local-setup',
        'FUSION_PROJECT_MEMORY_URL': 'http://127.0.0.1:8085',
        'FUSION_PROJECT_MEMORY_LISTEN': '127.0.0.1:8085', 'FUSION_PROJECT_MEMORY_MASTER_TOKEN_FILE': '/state/memory.token',
        'OTEL_SDK_DISABLED': 'true', 'FUSION_MEMORY_ENABLED': 'true',
        'FUSION_LIGHTRAG_NAMESPACE_ASSERTION_KEY': secrets.token_hex(16),
        'FUSION_KNOWLEDGE_S3_ENDPOINT': 'http://127.0.0.1:8001',
        'FUSION_KNOWLEDGE_S3_BUCKET': 'knowledge', 'FUSION_KNOWLEDGE_S3_ACCESS_KEY': 'review-access', 'FUSION_KNOWLEDGE_S3_SECRET_KEY': 'review-secret',
        'FUSION_CAPABILITY_S3_ENDPOINT': '127.0.0.1:8001',
        'FUSION_CAPABILITY_S3_BUCKET': 'capabilities', 'FUSION_CAPABILITY_S3_ACCESS_KEY': 'review-access', 'FUSION_CAPABILITY_S3_SECRET_KEY': 'review-secret',
        'FUSION_CAPABILITY_S3_REGION': 'us-east-1', 'FUSION_CAPABILITY_S3_SECURE': '0',
        'FUSION_SANDBOX_TOKEN_KEY': secrets.token_hex(16), 'FUSION_SANDBOX_ACCESS_KEY': 'MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY',
        'FUSION_SANDBOX_GATEWAY_RESOLVER_TOKEN': secrets.token_hex(24), 'FUSION_POD_NAMESPACE': 'fusion-real-pages',
        'KUBERNETES_SERVICE_HOST': '127.0.0.1', 'KUBERNETES_SERVICE_PORT_HTTPS': '8002',
        'FUSION_AUTOMATION_ROUTINE_PRODUCER_IMAGE': runner,
        'OTEL_SDK_DISABLED': 'true',
    }
    overlay = STATE.parent / 'fusion-env.json'
    if overlay.exists():
        env.update(json.loads(overlay.read_text()))
    return env


def runner_digest(image):
    digests = json.loads(subprocess.check_output(['docker', 'image', 'inspect', '-f', '{{json .RepoDigests}}', image], text=True))
    if not digests:
        raise RuntimeError('运行镜像需要本地已有 RepoDigest，设置 FUSION_REVIEW_RUNTIME_IMAGE')
    return digests[0]


def runtime_image():
    explicit = os.environ.get('FUSION_REVIEW_RUNTIME_IMAGE')
    if explicit:
        return explicit
    rows = subprocess.check_output(['docker', 'image', 'ls', '--format', '{{.Repository}} {{.ID}}'], text=True).splitlines()
    for row in rows:
        repository, image = row.split()
        if repository != 'fusion-runtime' and not repository.endswith('/fusion-runtime'):
            continue
        digests = json.loads(subprocess.check_output(['docker', 'image', 'inspect', '-f', '{{json .RepoDigests}}', image], text=True))
        if digests:
            return image
    raise RuntimeError('需要本地带 RepoDigest 和 Python 的运行镜像，设置 FUSION_REVIEW_RUNTIME_IMAGE')


def up():
    if RECEIPT.exists():
        state = json.loads(RECEIPT.read_text())
        wait_http(state['url'] + '/healthz', state['containers'][0])
        print(state['url'])
        return
    image = runtime_image()
    runner = runner_digest(image)
    target = build(image)
    suffix = secrets.token_hex(4)
    database, control = 'maas-pages-fusion-pg-' + suffix, 'maas-pages-fusion-cp-' + suffix
    network = 'maas-pages-fusion-' + suffix
    run(['docker', 'network', 'create', '--label', LABEL, network], stdout=subprocess.DEVNULL)
    for name, value in [('platform.key', secrets.token_hex(16)), ('memory.token', secrets.token_hex(32)), ('token', 'local-review-service-account'), ('namespace', 'fusion-real-pages')]:
        write_private(STATE / name, value)
    run(['openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-keyout', str(STATE / 'k8s.key'), '-out', str(STATE / 'ca.crt'), '-days', '30', '-subj', '/CN=127.0.0.1', '-addext', 'subjectAltName=IP:127.0.0.1'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    run(['docker', 'run', '-d', '--name', database, '--network', network, '--network-alias', 'review-postgres', '--label', LABEL, '-e', 'POSTGRES_HOST_AUTH_METHOD=trust', '-e', 'POSTGRES_DB=fusion', 'postgres:16'], stdout=subprocess.DEVNULL)
    wait_postgres(database)
    web_port = int(os.environ.get('FUSION_MAAS_REVIEW_FUSION_PORT') or free_port())
    env = environment(web_port, runner)
    write_private(STATE / 'runtime-isolated.env', '\n'.join(key + '=' + value for key, value in env.items()) + '\n')
    mounts = ['-v', str(STATE) + ':/state', '-v', str(ROOT / 'components/console/web/dist') + ':/web:ro', '-v', str(ROOT / 'scripts/local-verify') + ':/reviewdeps:ro']
    for name in ('token', 'namespace', 'ca.crt'):
        mounts.extend(['-v', str(STATE / name) + ':/var/run/secrets/kubernetes.io/serviceaccount/' + name + ':ro'])
    state = {'containers': [control, database], 'network': network, 'image': image, 'url': env['FUSION_PUBLIC_BASE_URL']}
    RECEIPT.write_text(json.dumps(state, indent=2))
    entry = 'python3 -I /reviewdeps/fake_s3.py 8001 & python3 -I /reviewdeps/fake_k8s.py 8002 /state/ca.crt /state/k8s.key & exec /state/control-plane "$@"'
    run(['docker', 'run', '-d', '--name', control, '--label', LABEL, '--user', '0', '--platform', 'linux/' + target, '--network', network, '--env-file', str(STATE / 'runtime-isolated.env'), '-p', '127.0.0.1:%s:8080' % web_port, *mounts, '--entrypoint', '/bin/sh', image, '-c', entry, 'fusion-real-pages', '--address', '0.0.0.0:8080', '--git-proxy-address', '0.0.0.0:8082', '--runtime-dir', '/state/runtime', '--web-dir', '/web', '--sandbox-gateway-url', 'http://127.0.0.1:8080', '--runner-image', runner, '--development-environment-image', runner, '--sandbox-runtime-class', 'default'], stdout=subprocess.DEVNULL)
    try:
        wait_http(state['url'] + '/healthz', control)
    finally:
        with (STATE / 'server.log').open('w') as output:
            subprocess.run(['docker', 'logs', control], stdout=output, stderr=output)
    print(json.dumps({'url': state['url'], 'status': 'ready'}, ensure_ascii=False))


def refresh(state):
    control = state['containers'][0]
    inspected = json.loads(subprocess.check_output(['docker', 'inspect', control], text=True))[0]
    owned = inspected['Config'].get('Labels', {}).get('fusion.maas-real-pages') == 'fusion'
    mounted = any(item['Destination'] == '/state' and Path(item['Source']).resolve() == STATE
                  for item in inspected['Mounts'])
    if not owned or not mounted:
        raise RuntimeError('Refusing to replace an unrelated control plane')
    target = build(state['image'])
    from urllib.parse import urlparse
    web_port = urlparse(state['url']).port
    env = environment(web_port, runner_digest(state['image']))
    runtime_env = STATE / 'runtime-isolated.env'
    runtime_env.write_text('\n'.join(key + '=' + value for key, value in env.items()) + '\n')
    runtime_env.chmod(0o600)
    if inspected['State']['Running']:
        run(['docker', 'stop', control], stdout=subprocess.DEVNULL)
    run(['docker', 'rm', control], stdout=subprocess.DEVNULL)
    mounts = [part for bind in inspected['HostConfig']['Binds'] for part in ('-v', bind)]
    run(['docker', 'run', '-d', '--name', control, '--label', LABEL, '--user', '0',
         '--platform', 'linux/' + target, '--network', state['network'], '--env-file', str(runtime_env),
         '-p', '127.0.0.1:%s:8080' % web_port, *mounts, '--entrypoint', '/bin/sh',
         state['image'], *inspected['Config']['Cmd']], stdout=subprocess.DEVNULL)
    try:
        wait_http(state['url'] + '/healthz', control)
    finally:
        with (STATE / 'server.log').open('w') as output:
            subprocess.run(['docker', 'logs', control], stdout=output, stderr=output)
    print(state['url'])


def resume(state):
    for name in reversed(state['containers']):
        run(['docker', 'start', name], stdout=subprocess.DEVNULL)
        if name == state['containers'][-1]:
            wait_postgres(name)
    wait_http(state['url'] + '/healthz', state['containers'][0])
    print(state['url'])


if __name__ == '__main__':
    action = sys.argv[1] if len(sys.argv) > 1 else 'up'
    if action == 'up':
        up()
    elif action == 'stop':
        stop(json.loads(RECEIPT.read_text()))
    elif action == 'resume':
        resume(json.loads(RECEIPT.read_text()))
    elif action == 'refresh':
        refresh(json.loads(RECEIPT.read_text()))
    elif action == 'status':
        print(RECEIPT.read_text())
    else:
        raise SystemExit('用法：fusion-stack.py up|stop|resume|refresh|status')
