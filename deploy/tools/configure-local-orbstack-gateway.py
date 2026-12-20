#!/usr/bin/env python3
"""为现有共享 Gateway 配置 Fusion HTTPS，保留其他 listener 和并发变更。

输入：已创建的 tidemind/fusion-localhost-tls Secret 与声明式 listener 文件。
输出：只更新命名 listener；缺少 Secret、Gateway 类型不符或并发修改时非零退出。
重复执行无变更。此脚本不创建证书、不改系统信任、不启动常驻服务。
"""
import argparse
import json
from pathlib import Path
import subprocess


def listener_patch(current, desired):
    """保留未知 listener；以 UID/spec 前置条件拒绝覆盖并发修改。"""
    if current['spec']['gatewayClassName'] != desired['spec']['gatewayClassName']:
        raise ValueError('现有 GatewayClass 与配置不一致')
    listener, = desired['spec']['listeners']
    listeners = current['spec'].get('listeners', [])
    replacement = [listener if item['name'] == listener['name'] else item for item in listeners]
    if not any(item['name'] == listener['name'] for item in listeners):
        replacement.append(listener)
    if replacement == listeners:
        return []
    return [
        {'op': 'test', 'path': '/metadata/uid', 'value': current['metadata']['uid']},
        {'op': 'test', 'path': '/spec', 'value': current['spec']},
        {'op': 'add', 'path': '/spec/listeners', 'value': replacement},
    ]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--context', default='orbstack')
    parser.add_argument('--dry-run', action='store_true')
    args = parser.parse_args()
    kubectl = ['kubectl', '--context', args.context]
    source = Path(__file__).resolve().parents[1] / 'prerequisites/local-orbstack-https-gateway.yaml'

    def read(*options):
        return json.loads(subprocess.check_output([*kubectl, *options, '-o', 'json']))

    desired = read('create', '--dry-run=client', '-f', str(source))
    namespace, name = desired['metadata']['namespace'], desired['metadata']['name']
    secret = desired['spec']['listeners'][0]['tls']['certificateRefs'][0]['name']
    secret_type = subprocess.check_output([
        *kubectl, '-n', namespace, 'get', 'secret', secret, '-o', 'jsonpath={.type}',
    ]).decode()
    if secret_type != 'kubernetes.io/tls':
        raise ValueError('HTTPS listener 必须引用 kubernetes.io/tls Secret')
    current = read('-n', namespace, 'get', 'gateway', name)
    patch = listener_patch(current, desired)
    if not patch:
        print('Fusion HTTPS listener 已配置，无需更新。')
        return
    command = [*kubectl, '-n', namespace, 'patch', 'gateway', name,
               '--type=json', '-p', json.dumps(patch)]
    subprocess.run([*command, '--dry-run=server'], check=True)
    if not args.dry_run:
        subprocess.run(command, check=True)


if __name__ == '__main__':
    main()
