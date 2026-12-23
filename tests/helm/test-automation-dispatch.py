#!/usr/bin/env python3
"""校验 CronJob 生产者在缺少 cronjob-scheduled-timestamp 注解时退回 Job 的 creationTimestamp。

`kubectl create job --from=cronjob` 手工建出来的 Job 没有这个注解，早先的实现直接下标
取值会抛 KeyError，整个例行任务派发失败。这里不起集群，把 token 文件、Kubernetes
opener 与出站投递都换成假的，只观察最终事件里的 occurredAt 与事件 ID。
"""
import importlib.util
import io
import json
import os
import ssl
import types
import urllib.request
from pathlib import Path

repo_root = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('cowork_dispatch', repo_root / 'deploy/tools/automation/dispatch.py')
dispatch = importlib.util.module_from_spec(spec)
spec.loader.exec_module(dispatch)

ANNOTATED = '2026-09-13T02:10:00Z'
CREATED = '2026-09-13T02:17:43Z'


class Response(io.BytesIO):
    status = 202

    def __enter__(self):
        return self

    def __exit__(self, *_):
        self.close()


def run(job_metadata):
    """跑一遍 main()，返回投递出去的事件。"""
    sent = []

    class KubernetesOpener:
        def open(self, request, timeout=None):
            return Response(json.dumps({'metadata': job_metadata}).encode())

    class IngressOpener:
        def open(self, request, timeout=None):
            sent.append(json.loads(request.data))
            return Response()

    openers = [KubernetesOpener(), IngressOpener()]
    dispatch.urllib.request.build_opener = lambda *_: openers.pop(0)
    dispatch.ssl.create_default_context = lambda cafile=None: None
    dispatch.Path = lambda _: types.SimpleNamespace(read_text=lambda: 'service-account-token')
    dispatch.main()
    assert len(sent) == 1, '事件应当只投递一次'
    return sent[0]


os.environ.update({
    'POD_NAMESPACE': 'fusion', 'JOB_NAME': 'routine-1-manual', 'SCHEDULE_ID': 'routine-1',
    'SCHEDULE_GENERATION': '7', 'EVENT_URL': 'http://fusion-control-plane.fusion.svc/internal/automation/events',
    'EVENT_SECRET': 'secret',
})
try:
    annotated = run({'creationTimestamp': CREATED, 'annotations': {'batch.kubernetes.io/cronjob-scheduled-timestamp': ANNOTATED}})
    assert annotated['occurredAt'] == ANNOTATED, annotated
    assert annotated['id'] == '7:' + ANNOTATED, annotated
    assert annotated['data']['scheduledAt'] == ANNOTATED, annotated

    # 手工 Job：没有 annotations 键，以及有 annotations 但没有那一项。
    for metadata in ({'creationTimestamp': CREATED}, {'creationTimestamp': CREATED, 'annotations': {'other': 'x'}}):
        manual = run(metadata)
        assert manual['occurredAt'] == CREATED, manual
        assert manual['id'] == '7:' + CREATED, manual
        assert manual['data']['scheduledAt'] == CREATED, manual
finally:
    dispatch.urllib.request.build_opener = urllib.request.build_opener
    dispatch.ssl.create_default_context = ssl.create_default_context

embedded = (repo_root / 'components/control-plane/internal/agents/flowschedule/dispatch.py').resolve()
assert embedded.read_text() == (repo_root / 'deploy/tools/automation/dispatch.py').read_text(), 'dispatch.py 两份副本必须逐字节一致'
print('CronJob 事件派发缺注解回退 creationTimestamp：通过')
