#!/usr/bin/env python3
"""只读检查 ACK NAS 的节点驱动与 StorageClass；不读取 Secret，不创建资源。"""
import argparse
import json
import subprocess
import sys


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--context', required=True)
    parser.add_argument('--storage-class', default='fusion-nas')
    args = parser.parse_args()

    def get(*resource):
        result = subprocess.run(['kubectl', '--context', args.context, 'get', *resource, '-o', 'json'],
                                capture_output=True, text=True, check=True)
        return json.loads(result.stdout)

    driver = 'nasplugin.csi.alibabacloud.com'
    get('csidriver', driver)
    status = get('daemonset', 'csi-plugin', '-n', 'kube-system').get('status', {})
    desired = status.get('desiredNumberScheduled', 0)
    if desired < 1 or status.get('numberReady', 0) != desired:
        raise ValueError('csi-plugin 尚未在全部目标节点就绪')
    sc = get('storageclass', args.storage_class)
    if sc.get('provisioner') != driver:
        raise ValueError('指定 StorageClass 不是阿里云 NAS CSI')
    if sc.get('parameters', {}).get('volumeAs') != 'subpath':
        raise ValueError('Sandbox NAS 必须按 PVC 使用独立 subpath')
    if not sc.get('parameters', {}).get('server'):
        raise ValueError('StorageClass 缺少 NAS 挂载点')
    if sc.get('reclaimPolicy') != 'Retain':
        raise ValueError('Sandbox NAS 必须设置 Retain 回收策略')
    print('NAS CSI 节点组件与 StorageClass 静态检查通过。')
    print('还需在 ACK 组件管理确认 csi-provisioner 正常（托管版 Pod 可能不可见），并验证实际 PVC 挂载、读写和重建后数据保留。')


if __name__ == '__main__':
    try:
        main()
    except (ValueError, OSError, subprocess.CalledProcessError) as error:
        print(f'NAS 预检失败：{error}', file=sys.stderr)
        sys.exit(1)
