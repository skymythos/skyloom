"""Fusion Agents e2e：Run Sandbox 中的 Worker 下载、缓存和安装 Skill 与 CLI 包（E10-E14、E19-E21）。

每个场景接收 flows.Context，返回本场景产生的 runId 列表。准备时间来自 Worker 日志：
- "automation step prepared run=<id> node=<id> ... cacheHits=N cacheMisses=N waitMs=N installMs=N prepareMs=N"
- "capability package downloaded run=<id> ref=<ref> digest=<digest> bytes=N ms=N"
每个 Run 在自己的 Sandbox 中执行，包缓存在 Sandbox 的临时卷上：同一 Run 的步骤共用缓存，不同 Run 不共用。
Sandbox 删除后日志也被删除，所以日志来自 sandboxes.LogCollector。

假设（集成时由 lead 校对）：
- marketplace.publish_skill / publish_cli 返回 "<kind>/<资产 ID>@<版本>"（Agent A）。
- 环境对象有 capabilities 字段，是能力引用的列表，随 /environments/save 保存（Agent B）。
- 包下载令牌沿用 capabilityprovisioner 的格式：base64url(JSON{taskId, digests, expiresAt}).base64url(HMAC-SHA256)，
  密钥是 Control Plane 的 FUSION_SANDBOX_TOKEN_KEY，taskId 是 runId（Agent B）。
"""

import base64
import hashlib
import hmac
import json
import re
import time
import uuid

import capabilities
import client
import flows
import sandboxes
import scenarios
import smoke
from flows import check

CONTROL_PLANE = "deployment/fusion-control-plane"
CACHE = "/var/lib/fusion/automation/cache/sha256"
DOWNLOAD_PATH = "/internal/capabilities"
# 包下载令牌的有效期由 Control Plane 的 FUSION_AUTOMATION_DOWNLOAD_TTL 决定，没有设置时是 15 分钟。
# E14 的审批等待比它长 30 秒。
TTL_ENV = "FUSION_AUTOMATION_DOWNLOAD_TTL"
DEFAULT_TOKEN_TTL = 15 * 60
DURATION = re.compile(r"(\d+)([hms])")
RUNTIMES = ("claude", "codex", "pi")
FIELD = re.compile(r'(\w+)=("[^"]*"|\S+)')


# ---- 纯函数：日志解析、步骤构造、令牌 ----

def ttl_seconds(raw):
    """把 Go 时长（例如 1m、90s、1h30m）换成秒。空值返回 Control Plane 的默认有效期。"""
    raw = raw.strip()
    if not raw:
        return DEFAULT_TOKEN_TTL
    parts = DURATION.findall(raw)
    check("".join(n + u for n, u in parts) == raw, f"无法解析 {TTL_ENV}={raw}")
    return sum(int(n) * {"h": 3600, "m": 60, "s": 1}[u] for n, u in parts)


def log_records(text, message):
    """返回日志中消息为 message 的记录，每条是字段字典。只解析 slog 文本格式。"""
    records = []
    for line in text.splitlines():
        head, found, tail = line.partition(" " + message + " ")
        if found and head.endswith("INFO"):
            records.append({key: value.strip('"') for key, value in FIELD.findall(tail)})
    return records


def prepared(text, run_id):
    """返回 Run 每个步骤的准备记录，按节点 ID 索引。数值字段转换为 int。"""
    result = {}
    for record in log_records(text, "automation step prepared"):
        if record.get("run") == run_id:
            result[record["node"]] = {k: int(v) if v.isdigit() else v for k, v in record.items()}
    return result


def downloads(text, run_id):
    """返回 Run 下载的包引用列表。"""
    return [r["ref"] for r in log_records(text, "capability package downloaded") if r.get("run") == run_id]


def with_capabilities(step, refs):
    """给步骤加上能力引用。"""
    return {**step, "capabilities": list(refs)}


def unique_version():
    """返回一个新的版本号，用于发布内容不同的包。"""
    number = uuid.uuid4().int
    return f"1.{number % 100000}.{(number >> 20) % 100000}"


def fresh_skill_zip(version):
    """一个还没有缓存的测试 Skill。名称和版本都写入 SKILL.md，所以它是新资产，ZIP 和摘要也不同。
    环境中同一资产只能有一个版本，所以不能把同名 Skill 的新版本加入已有它的环境。"""
    name = "e2e-mark-" + version.replace(".", "-")
    return capabilities.pack(capabilities.SKILL_FIXTURE, {"version: 1.0.0": f"version: {version}", "name: e2e-mark\n": f"name: {name}\n"})


def download_token(key, task_id, digests, expires_at):
    """按 capabilityprovisioner 的格式签发包下载令牌。"""
    payload = json.dumps({"taskId": task_id, "digests": sorted(digests), "expiresAt": int(expires_at)},
                         separators=(",", ":")).encode()
    signature = hmac.new(key, payload, hashlib.sha256).digest()
    encode = lambda raw: base64.urlsafe_b64encode(raw).rstrip(b"=").decode()  # noqa: E731
    return encode(payload) + "." + encode(signature)


def runtime_models():
    return {m["runtime"]: f"{smoke.GATEWAY_ID}::{m['name']}" for m in smoke.CATALOG["models"]}


# ---- 集群操作 ----

def worker_logs(ctx, since="30m"):
    """返回已收集的 Run Sandbox 日志。since 只为保持调用方式；收集器保存本次 e2e 的全部日志。"""
    return sandboxes.worker_logs()


def cluster_python(ctx, script, payload):
    """在 Control Plane Pod 中运行 Python 脚本，从集群内访问控制面。payload 经 stdin 传入，不进入 argv。"""
    program = "import json, sys\npayload = json.loads(sys.stdin.readline())\n" + script
    result = ctx.kubectl("exec", "-i", CONTROL_PLANE, "--", "python3", "-c", program, input=json.dumps(payload) + "\n")
    return json.loads(result.stdout)


def package_digest(ctx, ref):
    """能力引用对应的包摘要，即 Marketplace 发布版本的 digest。Worker 用它作为缓存目录名。"""
    import marketplace  # noqa: PLC0415 - Agent A 提供
    _, asset_id, version = marketplace.parse_ref(ref)
    release = marketplace.release_of(marketplace.get_asset(ctx.admin, asset_id), version)
    check(release is not None, f"{ref} 没有发布版本")
    return release["digest"].removeprefix("sha256:")


def sandbox_pod(ctx, run_id):
    """返回 Run 当前 Sandbox 的 Pod 名称。"""
    def found():
        names = ctx.kubectl("get", "pods", "-l", f"{sandboxes.RUN_LABEL}={run_id}", "-o", "jsonpath={.items[*].metadata.name}").stdout.split()
        return names[0] if names else None
    return client.poll_until(found, timeout=120, interval=1)


def tamper(ctx, run_id, digest, path):
    """在 Run 的 Sandbox 缓存的包文件末尾追加一行。文件是只读的，先加写权限。"""
    target = f"{CACHE}/{digest}/tree/{path}"
    ctx.kubectl("exec", sandbox_pod(ctx, run_id), "-c", "runner", "--", "sh", "-c", f"chmod u+w '{target}' && echo '# tampered' >> '{target}'")


# ---- 准备：发布包并加入环境 ----

def allow(ctx, environment_id, refs):
    """把 refs 加入环境的能力清单。清单已包含它们时不保存。"""
    import scenarios_refs  # noqa: PLC0415 - 能力清单的保存格式只在 scenarios_refs 中维护
    existing = scenarios_refs.refs_of(scenarios_refs.get_environment(ctx, environment_id))
    assets = {ref.split("@")[0] for ref in refs}
    # 环境中同一资产只能有一个版本，所以先去掉同一资产的旧版本。
    wanted = [ref for ref in existing if ref.split("@")[0] not in assets or ref in refs]
    wanted += [ref for ref in refs if ref not in wanted]
    if wanted != existing:
        scenarios_refs.set_capabilities(ctx, environment_id, wanted)


def packages(ctx):
    """发布测试 Skill 和 CLI（平台 any），加入 env-a，返回 (skill_ref, cli_ref)。同一 Context 只发布一次。"""
    if "packages" not in ctx.notes:
        import marketplace  # Agent A 提供
        skill = marketplace.publish_skill(ctx.admin, ctx.workspace, capabilities.pack(capabilities.SKILL_FIXTURE))
        cli = marketplace.publish_cli(ctx.admin, ctx.workspace, capabilities.cli_package("any"))
        allow(ctx, ctx.env_a, [skill, cli])
        ctx.notes["packages"] = (skill, cli)
    return ctx.notes["packages"]


def fresh_skill(ctx):
    """发布一个还没有缓存的 Skill 版本，加入 env-a，返回引用。"""
    import marketplace  # Agent A 提供
    ref = marketplace.publish_skill(ctx.admin, ctx.workspace, fresh_skill_zip(unique_version()))
    allow(ctx, ctx.env_a, [ref])
    return ref


SKILL_PROMPT = ("Use your e2e-mark skill to get the Fusion e2e skill marker. "
                "Reply with only the line that the skill's script prints, nothing else.")


def skill_step(step_id, ref, model=flows.MODEL_REF, after=()):
    step = flows.step(step_id, SKILL_PROMPT, after=after, env_vars={"MARK_X": "MARK_A"}, model=model)
    return with_capabilities(step, [ref])


def skill_flow(ctx, name, ref):
    return flows.definition(ctx, name, [skill_step("a", ref)])


def expect_marked(run, node_id, marker, extra):
    result = flows.result_of(run, node_id)
    check(marker in result and extra in result, f"{node_id} 的 result 为 {result!r}，期望含 {marker} 和 {extra}")


# ---- 场景 ----

def skill_native(ctx):
    """E10：三个运行时各有一个步骤。提示词不给路径，Agent 从原生 Skill 目录找到 Skill 并运行脚本。"""
    skill, _ = packages(ctx)
    models = runtime_models()
    value = flows.definition(ctx, "skill-native", [skill_step(r, skill, model=models[r]) for r in RUNTIMES])
    run = scenarios.expect_success(ctx, flows.start(ctx, value, flows.publish(ctx, value)), list(RUNTIMES))
    for runtime in RUNTIMES:
        expect_marked(run, runtime, capabilities.SKILL_MARK, "env=" + scenarios.MARK_A)
    return [run["id"]]


def cli_artifact(ctx):
    """E11：上游步骤写文件，三个运行时各用下载的 CLI 处理这个文件，输出标记和行数。"""
    _, cli = packages(ctx)
    models = runtime_models()
    produce = flows.step("a", "Use the Bash tool to run exactly: mkdir -p outputs && printf 'x\\ny\\nz\\n' > outputs/data.txt\n"
                              "Then reply with only: done")
    count = (f"Use the Bash tool to run exactly: e2e-count {flows.staged_path('a', 'data.txt')}\n"
             "Then reply with only the line that the command printed.")
    steps = [produce] + [with_capabilities(flows.step(r, count, after=["a"], model=models[r]), [cli]) for r in RUNTIMES]
    value = flows.definition(ctx, "cli-artifact", steps)
    run = scenarios.expect_success(ctx, flows.start(ctx, value, flows.publish(ctx, value)), ["a", *RUNTIMES])
    for runtime in RUNTIMES:
        expect_marked(run, runtime, capabilities.CLI_MARK, "lines=3")
    return [run["id"]]


def tampered_cache(ctx):
    """E12：同一 Run 的两个步骤共用 Sandbox 的缓存。步骤 a 用 Skill 后等待，这时改动缓存中的 Skill 文件；
    步骤 b 使用它时失败，Worker 日志写出包被改动。下一次 Run 在新的 Sandbox 中重新下载并成功。"""
    skill, _ = packages(ctx)
    slow = with_capabilities(flows.step("a", SKILL_PROMPT.replace("Reply with only", "Then use the Bash tool to run exactly: sleep 60\nReply with only"),
                                        env_vars={"MARK_X": "MARK_A"}), [skill])
    value = flows.definition(ctx, "tampered", [slow, skill_step("b", skill, after=["a"])])
    revision = flows.publish(ctx, value)
    first = flows.start(ctx, value, revision)
    client.poll_until(lambda: "a" in prepared(worker_logs(ctx), first) or None, timeout=300, interval=2)
    tamper(ctx, first, package_digest(ctx, skill), "scripts/mark.sh")
    failed = flows.wait_run(ctx, first)
    check(failed["status"] == "failed", f"改动缓存后 Run 为 {failed['status']}")
    check(flows.node(failed, "a").get("status") == "succeeded", f"步骤 a 为 {flows.node(failed, 'a').get('status')}")
    check(f"capability package {skill} changed in the cache" in worker_logs(ctx), "Worker 日志没有包被改动的原因")
    single = skill_flow(ctx, "tampered-again", skill)
    again = scenarios.expect_success(ctx, flows.start(ctx, single, flows.publish(ctx, single)), ["a"])
    check(skill in downloads(worker_logs(ctx), again["id"]), "新的 Run 没有在自己的 Sandbox 中下载包")
    return [first, again["id"]]


TRY_DOWNLOAD = """
import urllib.error, urllib.request
codes = {}
for digest in payload["digests"]:
    request = urllib.request.Request(payload["base"] + "/" + digest, headers={"Authorization": "Bearer " + payload["token"]})
    try:
        with urllib.request.urlopen(request, timeout=30) as response:
            codes[digest] = response.status
    except urllib.error.HTTPError as error:
        codes[digest] = error.code
print(json.dumps(codes))
"""


def token_scope(ctx):
    """E13：只覆盖 Run A 摘要的令牌可以下载 Run A 的包，下载 Run A 以外的包返回 403。"""
    skill, cli = packages(ctx)
    value = skill_flow(ctx, "token-scope", skill)
    run = scenarios.expect_success(ctx, flows.start(ctx, value, flows.publish(ctx, value)), ["a"])
    skill_digest, cli_digest = package_digest(ctx, skill), package_digest(ctx, cli)
    key = ctx.kubectl("exec", CONTROL_PLANE, "--", "printenv", "FUSION_SANDBOX_TOKEN_KEY").stdout.strip()
    token = download_token(key.encode(), run["id"], [skill_digest], time.time() + 300)
    base = f"http://fusion-control-plane.{smoke.NAMESPACE}.svc.cluster.local:8080{DOWNLOAD_PATH}"
    codes = cluster_python(ctx, TRY_DOWNLOAD, {"base": base, "token": token, "digests": [skill_digest, cli_digest]})
    check(codes == {skill_digest: 200, cli_digest: 403}, f"下载结果为 {codes}，期望 Run A 的包 200，其他包 403")
    return [run["id"]]


def token_ttl(ctx):
    """读取 Control Plane Deployment 上配置的包下载令牌有效期，单位为秒。"""
    path = f'{{.spec.template.spec.containers[*].env[?(@.name=="{TTL_ENV}")].value}}'
    return ttl_seconds(ctx.kubectl("get", "deployment/fusion-control-plane", "-o", f"jsonpath={path}").stdout)


def approval_reissue(ctx):
    """E14：审批等待超过令牌有效期。批准后的新 Sandbox 从空缓存开始，用恢复时的新令牌重新下载，Run 成功。"""
    _, cli = packages(ctx)
    count = "Use the Bash tool to run exactly: e2e-count /etc/hostname\nThen reply with only the line that the command printed."
    gated = with_capabilities(flows.step("b", count, after=["a"], approval=True, approvers=[ctx.admin_id]), [cli])
    value = flows.definition(ctx, "approval-ttl", [flows.step("a", flows.echo_prompt(), env_vars={"MARK_X": "MARK_A"}), gated])
    run, wait = scenarios.waiting_run(ctx, value, flows.publish(ctx, value))
    time.sleep(token_ttl(ctx) + 30)
    flows.resolve(ctx, wait["id"], "approve")
    done = scenarios.expect_success(ctx, run["id"], ["a", "b"])
    expect_marked(done, "b", capabilities.CLI_MARK, "lines=1")
    check(cli in downloads(worker_logs(ctx), run["id"]), "批准后没有重新下载 CLI")
    return [run["id"]]


def second_run_cold(ctx):
    """E19：同一编排的两个 Run 在各自的 Sandbox 中执行，不共用包缓存：两个 Run 都下载 Skill。输出两次的准备时间。"""
    ref = fresh_skill(ctx)
    value = skill_flow(ctx, "second-run", ref)
    revision = flows.publish(ctx, value)
    first = scenarios.expect_success(ctx, flows.start(ctx, value, revision), ["a"])
    second = scenarios.expect_success(ctx, flows.start(ctx, value, revision), ["a"])
    logs = worker_logs(ctx)
    for run in (first, second):
        check(ref in downloads(logs, run["id"]), f"Run {run['id']} 没有下载 Skill")
        record = prepared(logs, run["id"]).get("a", {})
        check(record.get("cacheMisses") == 1 and record.get("cacheHits") == 0, f"Run {run['id']} 的准备记录为 {record}")
    before, after = prepared(logs, first["id"]).get("a", {}), prepared(logs, second["id"]).get("a", {})
    print(f"    准备时间（冷缓存）：第一次 {before.get('prepareMs')} ms（等待下载 {before.get('waitMs')} ms），"
          f"第二次 {after.get('prepareMs')} ms（等待下载 {after.get('waitMs')} ms）", flush=True)
    return [first["id"], second["id"]]


def prefetch_next_step(ctx):
    """E21：两步编排。步骤 b 的新 Skill 在步骤 a 运行时下载，b 开始时已在缓存中。"""
    ref = fresh_skill(ctx)
    slow = flows.step("a", "Use the Bash tool to run exactly: sleep 20 && echo done\nThen reply with only: done")
    value = flows.definition(ctx, "prefetch", [slow, skill_step("b", ref, after=["a"])])
    run = scenarios.expect_success(ctx, flows.start(ctx, value, flows.publish(ctx, value)), ["a", "b"])
    logs = worker_logs(ctx)
    check(downloads(logs, run["id"]) == [ref], f"Run 的下载为 {downloads(logs, run['id'])}")
    record = prepared(logs, run["id"]).get("b", {})
    check(record.get("cacheHits") == 1 and record.get("cacheMisses") == 0, f"b 的准备记录为 {record}")
    expect_marked(run, "b", capabilities.SKILL_MARK, "env=" + scenarios.MARK_A)
    return [run["id"]]


SCENARIOS = [
    ("skill-native", skill_native), ("cli-artifact", cli_artifact), ("tampered-cache", tampered_cache),
    ("token-scope", token_scope), ("approval-reissue", approval_reissue), ("second-run-cold", second_run_cold),
    ("prefetch-next-step", prefetch_next_step),
]
