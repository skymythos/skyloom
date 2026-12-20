"""Run the native integration against new disposable databases and local secrets."""
from pathlib import Path
import json
import os
import secrets
import socket
import subprocess
import sys
import urllib.request

ROOT = Path(__file__).resolve().parents[5]
SCRIPTS = Path(__file__).resolve().parent
STATE = Path(os.environ.get('FUSION_MAAS_REVIEW_STATE', str(ROOT / '.fusion/local-verify/maas-integrated-pages'))).resolve()
CONFIG = STATE / 'integration.json'


def port():
    with socket.socket() as connection:
        connection.bind(('127.0.0.1', 0))
        return connection.getsockname()[1]


def private_json(path, value):
    path.write_text(json.dumps(value, indent=2))
    path.chmod(0o600)


def configuration():
    if CONFIG.exists():
        return json.loads(CONFIG.read_text())
    STATE.mkdir(parents=True, exist_ok=True)
    value = {'fusion_port': port(), 'maas_port': port(), 'gateway_port': port(),
             'client_secret': secrets.token_urlsafe(32), 'integration_token': secrets.token_urlsafe(32)}
    private_json(CONFIG, value)
    return value


def addresses(config):
    return {name: 'http://127.0.0.1:%s' % config[name + '_port'] for name in ('fusion', 'maas', 'gateway')}


def environment(config):
    return {**os.environ, 'FUSION_MAAS_REVIEW_STATE': str(STATE),
            'FUSION_MAAS_REVIEW_FUSION_PORT': str(config['fusion_port']),
            'FUSION_MAAS_REVIEW_MAAS_PORT': str(config['maas_port']),
            'FUSION_MAAS_REVIEW_GATEWAY_PORT': str(config['gateway_port'])}


def run_stack(name, action, config):
    subprocess.run([sys.executable, '-I', str(SCRIPTS / (name + '-stack.py')), action],
                   cwd=ROOT, env=environment(config), check=True)


def up(config):
    for name in ('fusion-env.json', 'maas-env.json'):
        if not (STATE / name).is_file():
            raise RuntimeError('Missing private integration environment: ' + name)
    action = 'resume' if (STATE / 'fusion/state.json').exists() else 'up'
    run_stack('fusion', action, config)
    run_stack('maas', 'up', config)
    run_stack('maas', 'gateway', config)
    status(config)


def status(config):
    urls = addresses(config)
    for name, suffix in (('fusion', '/healthz'), ('maas', '/healthz'), ('gateway', '/health')):
        with urllib.request.urlopen(urls[name] + suffix, timeout=5) as response:
            if response.status != 200:
                raise RuntimeError(name + ' is not healthy')
    print(json.dumps({'urls': urls, 'state': str(STATE), 'status': 'healthy'}, ensure_ascii=False))


def stop(config):
    if (STATE / 'fusion/state.json').exists():
        run_stack('fusion', 'stop', config)
    if (STATE / 'maas-state.json').exists():
        run_stack('maas', 'stop', config)


def main():
    config = configuration()
    action = sys.argv[1] if len(sys.argv) > 1 else 'status'
    if action == 'prepare':
        print(json.dumps({'urls': addresses(config), 'state': str(STATE)}, ensure_ascii=False))
    elif action == 'up':
        up(config)
    elif action == 'refresh':
        run_stack('fusion', 'refresh', config)
        run_stack('maas', 'refresh', config)
        status(config)
    elif action == 'status':
        status(config)
    elif action == 'stop':
        stop(config)
    else:
        raise SystemExit('Usage: integrated-stack.py prepare|up|refresh|status|stop')


if __name__ == '__main__':
    main()
