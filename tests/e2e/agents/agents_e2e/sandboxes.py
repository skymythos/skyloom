"""Fusion Agents e2e：观察每个 Run 的 Sandbox。

控制面为每个 Run 创建一个 Sandbox（agent-run 用途），Run 结束或等待审批时删除它。资源都带
fusion.io/run-id 标签，所以按标签查询一个 Run 的 Sandbox CR、Pod、Service、NetworkPolicy 和 Secret。
Sandbox 删除后 Pod 的日志也被删除，所以 LogCollector 在 Pod 存在时跟随它们的日志。
"""

import datetime
import json
import re
import statistics
import subprocess
import threading
import time

import client
import smoke

RUN_LABEL = "fusion.io/run-id"
PURPOSE_SELECTOR = "fusion.io/sandbox-purpose=agent-run"
INCARNATION_LABEL = "fusion.io/sandbox-incarnation"
KINDS = ("sandboxes.agents.x-k8s.io", "pods", "services", "networkpolicies", "secrets")
RECLAIM_TIMEOUT = 90
# 有包的步骤的准备记录：packages 不为 0。
PREPARE_WITH_PACKAGES = re.compile(r"automation step prepared .*packages=([1-9]\d*) .*prepareMs=(\d+)")
PREPARE_MS = re.compile(r"automation step prepared .*prepareMs=(\d+)")


def _kubectl(*args, timeout=60):
    return subprocess.run(["kubectl", "--context", smoke.KUBE_CONTEXT, "--namespace", smoke.NAMESPACE, *args],
                          check=True, capture_output=True, text=True, timeout=timeout)


def resources(run_id):
    """返回 Run 的 Sandbox 资源名称列表，例如 ["pod/fusion-task-...", ...]。"""
    result = _kubectl("get", ",".join(KINDS), "-l", f"{RUN_LABEL}={run_id}", "-o", "name")
    return [line for line in result.stdout.splitlines() if line.strip()]


def incarnations(run_id):
    """返回 Run 现有 Sandbox CR 的实例序号。"""
    items = json.loads(_kubectl("get", "sandboxes.agents.x-k8s.io", "-l", f"{RUN_LABEL}={run_id}", "-o", "json").stdout)["items"]
    return sorted(int(item["metadata"]["labels"][INCARNATION_LABEL]) for item in items)


def workspace_sandboxes(workspace):
    """返回工作区中还没有开始删除的 Run Sandbox CR 数量。"""
    selector = f"{PURPOSE_SELECTOR},fusion.io/workspace-id={workspace}"
    items = json.loads(_kubectl("get", "sandboxes.agents.x-k8s.io", "-l", selector, "-o", "json").stdout)["items"]
    return sum(1 for item in items if not item["metadata"].get("deletionTimestamp"))


def wait_reclaimed(run_id, timeout=RECLAIM_TIMEOUT):
    """等待 Run 的全部 Sandbox 资源被删除，返回用时（秒）。超时抛出 TimeoutError，带剩余资源。"""
    started = time.monotonic()
    try:
        client.poll_until(lambda: resources(run_id) == [], timeout=timeout, interval=2)
    except TimeoutError as error:
        raise TimeoutError(f"{timeout}s 后 Run {run_id} 仍有 {resources(run_id)}") from error
    return time.monotonic() - started


def pod_start_seconds(pod):
    """返回 Pod 从创建到 Ready 的秒数；Pod 还没有 Ready 时返回 None。"""
    ready = next((c for c in pod.get("status", {}).get("conditions") or [] if c.get("type") == "Ready" and c.get("status") == "True"), None)
    if not ready:
        return None
    created = datetime.datetime.fromisoformat(pod["metadata"]["creationTimestamp"].replace("Z", "+00:00"))
    return (datetime.datetime.fromisoformat(ready["lastTransitionTime"].replace("Z", "+00:00")) - created).total_seconds()


def median(values):
    return statistics.median(values) if values else None


class LogCollector:
    """跟随全部 Run Sandbox Pod 的日志。Pod 删除后，已收集的日志仍可读取。"""

    def __init__(self, interval=1.0):
        self.interval = interval
        self.lock = threading.Lock()
        self.chunks = {}
        self.followed = set()
        self.starts = {}
        self.stopped = threading.Event()
        self.thread = None

    def start(self):
        self.thread = threading.Thread(target=self._watch, daemon=True)
        self.thread.start()
        return self

    def stop(self):
        self.stopped.set()

    def text(self):
        with self.lock:
            return "\n".join(self.chunks.values())

    def _watch(self):
        while not self.stopped.is_set():
            try:
                pods = json.loads(_kubectl("get", "pods", "-l", PURPOSE_SELECTOR, "-o", "json").stdout)["items"]
            except (subprocess.SubprocessError, OSError, ValueError):
                pods = []
            for pod in pods:
                name, seconds = pod["metadata"]["name"], pod_start_seconds(pod)
                if seconds is not None:
                    with self.lock:
                        self.starts.setdefault(name, seconds)
                if name in self.followed:
                    continue
                self.followed.add(name)
                threading.Thread(target=self._follow, args=(name,), daemon=True).start()
            self.stopped.wait(self.interval)

    def _follow(self, pod):
        """跟随一个 Pod 的日志。容器还没有启动时重试，Pod 删除后结束。"""
        while not self.stopped.is_set():
            process = subprocess.Popen(["kubectl", "--context", smoke.KUBE_CONTEXT, "--namespace", smoke.NAMESPACE, "logs", "-f",
                                        "--all-containers", pod], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
            lines = []
            for line in process.stdout:
                lines.append(line.rstrip("\n"))
                with self.lock:
                    self.chunks[pod] = "\n".join(lines)
            if process.wait() == 0 and lines:
                return
            try:
                _kubectl("get", "pod", pod, "-o", "name")
            except subprocess.CalledProcessError:
                return
            time.sleep(1)


COLLECTOR = LogCollector()


def worker_logs():
    """返回已收集的全部 Sandbox Worker 日志。"""
    return COLLECTOR.text()


def start_latencies():
    """返回每个 Run Sandbox Pod 从创建到 Ready 的秒数。"""
    with COLLECTOR.lock:
        return list(COLLECTOR.starts.values())


def prepare_times(with_packages=False):
    """返回 Worker 日志中每个步骤的准备毫秒数。with_packages 为真时只返回有包的步骤。"""
    if with_packages:
        return [int(ms) for _, ms in PREPARE_WITH_PACKAGES.findall(worker_logs())]
    return [int(value) for value in PREPARE_MS.findall(worker_logs())]
