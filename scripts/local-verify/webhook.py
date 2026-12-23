#!/usr/bin/env python3
"""对种子 Flow 的现有 Webhook 触发路径做三次调用，打印每次的 curl 等价命令与响应：
签名正确（期望 202）、签名错误（期望 401）、缺少签名头。

用法：webhook.py   需要先运行 seed.py。每次正确调用都会让本地多一个排队中的 Run（本地没有 Sandbox，不会推进）。
"""

import json
import time
import urllib.error
import urllib.request

import lib


def call(label, url, body, headers):
    request = urllib.request.Request(url, data=body, method="POST", headers={"Content-Type": "application/json", **headers})
    try:
        with urllib.request.urlopen(request, timeout=30) as response:
            status, text = response.status, response.read().decode()
    except urllib.error.HTTPError as error:
        status, text = error.code, error.read().decode()
    header_args = "".join(f" \\\n  -H '{k}: {v}'" for k, v in {"Content-Type": "application/json", **headers}.items())
    print(f"## {label}\n$ curl -i -X POST '{url}'{header_args} \\\n  -d '{body.decode()}'\nHTTP {status}\n{text}\n")


def main():
    seed = json.loads((lib.STATE / "seed.json").read_text())
    api = lib.Client()
    lib.ensure_local_webhook_address(api)
    trigger = api.send("GET", "/api/v1/cowork/flow-trigger-get", query={"workspaceId": seed["workspaceId"], "definitionId": seed["flowId"]})
    url, secret = trigger["webhookUrl"], trigger["secret"]
    stamp = int(time.time())
    body = json.dumps({"id": f"local-verify-{stamp}", "data": {"source": "local-verify", "topic": "baseline"}}).encode()
    call("签名正确", url, body, lib.hmac_headers(secret, body, stamp))
    call("签名错误", url, body, lib.hmac_headers("wrong-secret", body, stamp))
    call("缺少签名头", url, body, {})


if __name__ == "__main__":
    main()
