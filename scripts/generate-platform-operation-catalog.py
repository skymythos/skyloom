#!/usr/bin/env python3
"""从既有 bundle 生成本人代理操作目录，不修改 OpenAPI 或前端生成物。"""
from __future__ import annotations
import argparse
import json
import subprocess
from pathlib import Path
import yaml

ROOT = Path(__file__).resolve().parents[1]
SOURCE = ROOT / 'api/openapi/bundle/openapi.yaml'
OUTPUT = ROOT / 'components/control-plane/internal/transport/httpapi/operation/catalog.gen.json'


# 只读含义是不修改业务资源；审计和短期解析快照不改变此合同。
# 固定 ID 经过下列 handler 核对，不能按 Preview/Resolve 等名字自动推断。
READ_ONLY_POST_OPERATIONS = {
    # knowledge/handler.go: memoryRecall 只检索已有记忆并保存召回审计，不修改记忆。
    'personalMemoryRecall',
    # knowledge/handler.go: Search/SearchInBase 与 GetGraph。
    'knowledgeBaseSearch', 'knowledgeBaseGraph',
    # capability/mcp_preview.go: client.Preview 只读声明，不保存或执行工具。
    'marketplaceMcpPreview',
    # capability/mcp_tools_policy.go: mcpToolPolicy(save=false) -> ToolCatalog。
    'marketplaceMcpToolCatalog',
    # taskruntime/observability.go: ReadTaskObservability 与受审计的内容读取。
    'observabilityTaskOverview', 'observabilityTaskTrace',
    'observabilityTaskMetrics', 'observabilityTaskContent',
    # capability/handler.go: capabilityResolve -> Capabilities.Resolve。
    'capabilityResolve',
    # environmentconfig/handler.go: service.Preview，不是 ResolveForUse。
    'environmentConfigPreview',
}


def generate(source_ref: str | None = None) -> str:
    source = (subprocess.check_output(["git", "show", f"{source_ref}:api/openapi/bundle/openapi.yaml"], cwd=ROOT).decode()
              if source_ref else SOURCE.read_text())
    document = yaml.safe_load(source)
    operations = []
    for path, item in sorted(document['paths'].items()):
        if not path.startswith('/api/v1/'):
            continue
        for method in ('get', 'post', 'put', 'patch', 'delete'):
            value = item.get(method)
            if not value or not value.get('operationId'):
                continue
            reason = ''
            # 个人 Runner 与本机 local-connector 只能由当前用户交互或设备凭据调用，不向平台代理开放。
            if path.startswith('/api/v1/skybot/personal-runner/'):
                reason = 'personal_runner_user_or_device_only'
            if path.startswith('/api/v1/skybot/local-connector/'):
                reason = 'local_connector_user_or_device_only'
            if path.startswith('/api/v1/skybot/personal-model-keys/'):
                reason = 'personal_model_keys_browser_only'
            # 浏览器登录、回调和实时连接的信任来自原协议，不能由 JSON 工具代造。
            if (path.startswith('/api/v1/auth/') and path != '/api/v1/auth/me') or 'callback' in path.lower() or ('oauth' in path.lower() and path.lower().endswith(('begin', 'authorize'))):
                reason = 'browser_or_callback_protocol'
            body = value.get('requestBody', {})
            if '$ref' in body:
                body = document['components']['requestBodies'][body['$ref'].split('/')[-1]]
            body_content = body.get('content', {})
            if body_content and 'application/json' not in body_content:
                reason = reason or 'non_json_request_protocol'
            success = [response for status, response in value.get('responses', {}).items() if str(status).startswith('2')]
            for response in success:
                if '$ref' in response:
                    response = document['components']['responses'][response['$ref'].split('/')[-1]]
                content = response.get('content', {})
                if content and 'application/json' not in content:
                    reason = reason or 'non_json_response_protocol'
            params = item.get('parameters', []) + value.get('parameters', [])
            resolved = []
            for param in params:
                if '$ref' in param:
                    param = document['components']['parameters'][param['$ref'].split('/')[-1]]
                if param.get('in') in ('path', 'header', 'cookie') and param.get('required'):
                    if param.get('in') != 'header' or param.get('name', '').lower() != 'idempotency-key':
                        reason = reason or 'non_json_parameter_protocol'
                if param.get('in') == 'query':
                    resolved.append({key: param[key] for key in ('name', 'required', 'description', 'schema', 'style', 'explode') if key in param})
            operations.append({'operationId': value['operationId'], 'method': method.upper(), 'path': path,
                               'summary': value.get('summary', ''), 'description': value.get('description', ''),
                               'readOnly': method == 'get' or value['operationId'] in READ_ONLY_POST_OPERATIONS,
                               'parameters': resolved, 'requestRequired': body.get('required', False),
                               'requestSchema': body_content.get('application/json', {}).get('schema'),
                               'executable': not reason, 'protocolLimitation': reason})
    payload = {'operations': operations, 'components': {'schemas': document.get('components', {}).get('schemas', {})}}
    # examples/default 中可能包含演示凭据；目录只描述合同，不向模型提供这些值。
    def strip(value):
        if isinstance(value, dict):
            return {key: strip(item) for key, item in value.items() if key not in ('example', 'examples', 'default')}
        if isinstance(value, list):
            return [strip(item) for item in value]
        return value
    return json.dumps(strip(payload), ensure_ascii=False, sort_keys=True, separators=(',', ':')) + '\n'


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--check', action='store_true')
    parser.add_argument('--source-ref', help='从指定 Git revision 读取已提交 OpenAPI，隔离工作区其他未提交合同')
    args = parser.parse_args()
    content = generate(args.source_ref)
    if args.check:
        if not OUTPUT.exists() or OUTPUT.read_text() != content:
            raise SystemExit('platform operation catalog is stale; run python3 scripts/generate-platform-operation-catalog.py')
    else:
        OUTPUT.write_text(content)
        print(f'generated {len(json.loads(content)["operations"])} platform operations')


if __name__ == '__main__':
    main()
