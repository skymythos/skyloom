#!/usr/bin/env python3
"""生成本地私密 values（JSON 是 YAML 子集）；不连接集群、不输出凭据。"""
import argparse
import base64
import json
import os
import secrets

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('output', help='私密文件路径；拒绝覆盖，升级复用同一文件')
component_mode = parser.add_mutually_exclusive_group()
component_mode.add_argument('--with-components', action='store_true', help='同时生成 LightRAG、Automation、Embedding 的技术凭据；不生成业务 ID 或模型凭据')
component_mode.add_argument('--components-only', action='store_true', help='仅生成组件技术凭据，供已有安装追加，不包含平台和主数据库密钥')
args = parser.parse_args()
values = {
    'secrets': {
        'encryptionKeyBase64': base64.b64encode(secrets.token_bytes(32)).decode(),
        'namespaceAssertionKey': secrets.token_hex(32),
        'sandboxTokenKey': secrets.token_hex(32),
        'agentBotToken': secrets.token_hex(32),
        'setupToken': secrets.token_hex(24),
        'sandboxAccessKey': secrets.token_urlsafe(32),
        'gatewayResolverToken': secrets.token_hex(32),
    },
    'postgresql': {'auth': {'password': secrets.token_urlsafe(32)}},
    'ministack': {'credentials': {
        'accessKey': secrets.token_hex(16),
        'secretKey': secrets.token_urlsafe(32),
    }},
}
if args.components_only:
    values = {}
if args.with_components or args.components_only:
    values['lightrag'] = {
        'apiKey': secrets.token_urlsafe(32),
        'modelBridgeToken': secrets.token_urlsafe(32),
        'operatorTokenSecret': secrets.token_hex(32),
        'operatorAuthAccounts': 'operator:' + secrets.token_urlsafe(32),
        'postgresql': {'password': secrets.token_urlsafe(32)},
    }
    values['embedding'] = {'apiKey': secrets.token_urlsafe(32)}
    values['maas'] = {'builtin': {'secrets': {
        'postgresPassword': secrets.token_hex(24),
        'redisPassword': secrets.token_hex(24),
        'jwtSecret': secrets.token_hex(32),
        'internalApiToken': secrets.token_hex(32),
        'encryptionKey': secrets.token_hex(32),
        'gatewayCallbackToken': secrets.token_hex(32),
        'lyraEngineToken': secrets.token_hex(32),
        'lyraGatewayToken': secrets.token_hex(32),
        'lyraDelegationKey': secrets.token_hex(32),
        'integrationToken': secrets.token_hex(32),
        'oidcClientSecret': secrets.token_hex(32),
    }}}
fd = os.open(args.output, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
with os.fdopen(fd, 'w') as stream:
    json.dump(values, stream, ensure_ascii=False, indent=2)
    stream.write('\n')
print('已生成私密 values；安装和升级请复用此文件，勿提交 Git。')
