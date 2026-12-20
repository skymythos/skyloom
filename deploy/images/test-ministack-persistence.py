#!/usr/bin/env python3
"""真实 MinStack 容器的 SIGKILL 恢复回归；只使用独立临时目录与 loopback 端口。"""

import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
import uuid
import xml.etree.ElementTree as ET


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True).strip()


def request(base, method, path, body=None):
    req = urllib.request.Request(base + path, data=body, method=method)
    if body is not None:
        req.add_header("Content-Type", "text/plain")
    with urllib.request.urlopen(req, timeout=5) as response:
        return response.read(), dict(response.headers)


def wait_healthy(base):
    deadline = time.monotonic() + 60
    while time.monotonic() < deadline:
        try:
            request(base, "GET", "/_ministack/health")
            return
        except (OSError, urllib.error.URLError):
            time.sleep(0.2)
    raise RuntimeError("MinStack did not become healthy within 60s")


def buckets(base):
    body, _ = request(base, "GET", "/")
    return {node.text for node in ET.fromstring(body).findall(".//{*}Bucket/{*}Name")}


def container_base(name):
    info = json.loads(docker("inspect", name))[0]
    port = info["NetworkSettings"]["Ports"]["4566/tcp"][0]["HostPort"]
    return "http://127.0.0.1:" + port


def run_recovery(image, log_dir):
    name = "fusion-ministack-recovery-" + uuid.uuid4().hex[:10]
    with tempfile.TemporaryDirectory(prefix="fusion-ministack-data-") as temp:
        os.chmod(temp, 0o777)
        try:
            docker("run", "-d", "--name", name, "--user", "1000:1000",
                   "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
                   "-p", "127.0.0.1::4566", "--mount",
                   "type=bind,src=" + temp + ",dst=/tmp/ministack-data",
                   "-e", "S3_PERSIST=1", "-e", "PERSIST_STATE=1",
                   "-e", "STATE_DIR=/tmp/ministack-data/state", image)
            base = container_base(name)
            wait_healthy(base)
            verify_cycles(name, base, log_dir, Path(temp))
        finally:
            logs = subprocess.run(["docker", "logs", name], capture_output=True, text=True)
            (log_dir / "container.log").write_text(logs.stdout + logs.stderr)
            subprocess.run(["docker", "rm", "-f", name], capture_output=True, check=False)


def verify_cycles(name, base, log_dir, data_dir):
    payload = b"fusion-ministack-recovery-v1\n"
    for bucket in ("empty-kept", "with-data", "deleted-empty"):
        request(base, "PUT", "/" + bucket)
    request(base, "PUT", "/with-data/nested/proof.txt", payload)
    request(base, "DELETE", "/deleted-empty")
    # 先让真实 API 建立数据目录，再放入 legacy 空残留；重启不能把它复活。
    (data_dir / "s3" / "legacy-orphan").mkdir()
    before = buckets(base)
    assert before == {"empty-kept", "with-data"}, before
    _, headers = request(base, "GET", "/with-data/nested/proof.txt")
    reports = []
    for cycle in range(2):
        # kill 不发送 SIGTERM，不给 shutdown 元数据保存机会；保留同一数据目录。
        docker("kill", "--signal", "KILL", name)
        stopped = json.loads(docker("inspect", name))[0]
        assert stopped["State"]["ExitCode"] == 137, stopped["State"]
        docker("start", name)
        base = container_base(name)
        wait_healthy(base)
        after = buckets(base)
        assert after == before, f"cycle {cycle + 1}: buckets {after}, expected {before}"
        restored, restored_headers = request(base, "GET", "/with-data/nested/proof.txt")
        assert restored == payload, "object bytes changed after SIGKILL"
        for field in ("ETag", "Content-Type"):
            assert restored_headers.get(field) == headers.get(field), field
        reports.append({"cycle": cycle + 1, "exitCode": 137, "buckets": sorted(after),
                        "objectSHA256": hashlib.sha256(restored).hexdigest()})
    (log_dir / "verification.json").write_text(json.dumps(reports, indent=2) + "\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--image", required=True)
    parser.add_argument("--log-dir", type=Path, required=True)
    args = parser.parse_args()
    args.log_dir.mkdir(parents=True, exist_ok=True)
    run_recovery(args.image, args.log_dir)
    print("MinStack: two SIGKILL cycles preserved empty bucket, object bytes and deletion")


if __name__ == "__main__":
    main()
