"""Fusion Agents e2e：环境能力清单与步骤能力引用（E5–E9、E18）。

环境列出允许的 Skill、CLI 和 MCP，步骤从所在环境的清单中选择能力。发布时每个引用必须在清单中，
CLI 的平台必须与 Worker 相同；发布锁定摘要，环境之后升级版本不影响已发布的编排。
每个场景接收 flows.Context，返回本场景产生的 runId 列表；断言失败时抛出 flows.Failed。
"""

import uuid

import capabilities
import flows
import scenarios
import smoke
from flows import check

NOT_IN_ENVIRONMENT = "capability.not_in_environment"
PLATFORM_MISMATCH = "capability.platform_mismatch"
LEGACY_REFERENCE = "capability.legacy_reference"
# Worker 不可能运行的平台：e2e 的 Worker 是 linux 容器。
FOREIGN_PLATFORM = "windows/amd64"
SKILL_V2_MARK = "SKILL_MARK=skill-v2"
MARK_VALUE = "refs-6a1"
RESTART_TIMEOUT = "300s"
SKILL_PROMPT = ("Use the e2e-mark skill to get the e2e skill marker. "
                "Reply with only the line that the skill's script prints, nothing else.")


def marketplace():
    """延迟导入 marketplace（Marketplace 的 e2e 辅助模块），本模块的纯函数不依赖它。"""
    import marketplace as module  # noqa: PLC0415 - 延迟导入，见文档字符串
    return module


# ---- 纯函数 ----

def capability_entries(refs):
    """环境保存请求中的能力清单。客户端只给引用，名称和摘要由服务端解析。"""
    return [{"ref": ref} for ref in refs]


def refs_of(environment):
    return [c["ref"] for c in environment.get("capabilities") or []]


def with_capabilities(step, refs):
    """返回选择了 refs 的步骤副本。"""
    return {**step, "capabilities": list(refs)}


def lock_of(revision, ref):
    """revision 中一个引用的锁；没有时返回 None。"""
    return next((c for c in revision.get("capabilities") or [] if c.get("ref") == ref), None)


def entry_problems(environment, refs):
    """检查环境读回的能力：引用和顺序与保存的相同，每项有名称和 64 位摘要，CLI 有平台。"""
    problems = []
    if refs_of(environment) != list(refs):
        problems.append(f"能力为 {refs_of(environment)}，期望 {list(refs)}")
    for capability in environment.get("capabilities") or []:
        if not capability.get("name") or len(capability.get("digest") or "") != 64:
            problems.append(f"{capability.get('ref')} 没有名称或摘要")
        if capability.get("kind") == "cli" and not capability.get("platform"):
            problems.append(f"{capability.get('ref')} 没有平台")
    return problems


def refusal_problems(body, code, node_id):
    """检查发布的拒绝：错误码和步骤。"""
    data = body.get("data") or {}
    problems = []
    if body.get("code") != code:
        problems.append(f"错误码为 {body.get('code')}，期望 {code}")
    if data.get("nodeId") != node_id:
        problems.append(f"拒绝指向步骤 {data.get('nodeId')}，期望 {node_id}")
    return problems


def skill_v2():
    """Skill 的第二个版本：版本号和标记都不同，所以运行结果能区分两个版本。"""
    return capabilities.pack(capabilities.SKILL_FIXTURE, {"version: 1.0.0": "version: 1.0.1",
                                                          capabilities.SKILL_MARK: SKILL_V2_MARK})


# ---- 接口封装 ----

def get_environment(ctx, environment_id):
    listed = scenarios.environments(ctx, "/environments", query={"workspaceId": ctx.workspace})
    return next(e for e in listed if e["id"] == environment_id)


def set_capabilities(ctx, environment_id, refs):
    """把环境的能力清单设为 refs，返回保存后的环境。"""
    current = get_environment(ctx, environment_id)
    body = {"environment": {"id": current["id"], "workspaceId": ctx.workspace, "name": current["name"],
                            "description": current.get("description", ""), "capabilities": capability_entries(refs)},
            "expectedRevision": current["revision"]}
    return scenarios.environments(ctx, "/environments/save", "POST", body)


def new_environment(ctx, label, refs, values=None):
    """新建本场景专用的环境，写入值和能力清单，返回保存后的环境。"""
    environment_id = scenarios.save_environment(ctx, f"e2e-{label}-{uuid.uuid4().hex[:6]}", values or {})
    return set_capabilities(ctx, environment_id, refs)


def skill_ref(ctx):
    """发布测试 Skill 并返回引用。同样的内容重复发布得到同一版本，所以场景之间共用一次结果。"""
    if "refs.skill" not in ctx.notes:
        ctx.notes["refs.skill"] = marketplace().publish_skill(ctx.admin, ctx.workspace, capabilities.pack(capabilities.SKILL_FIXTURE))
    return ctx.notes["refs.skill"]


def cli_ref(ctx, platform="any"):
    key = "refs.cli." + platform
    if key not in ctx.notes:
        ctx.notes[key] = marketplace().publish_cli(ctx.admin, ctx.workspace, capabilities.cli_package(platform))
    return ctx.notes[key]


def mcp_ref(ctx):
    if "refs.mcp" not in ctx.notes:
        url = capabilities.ensure_mcp_server(ctx.kubectl, smoke.NAMESPACE, smoke.STATE)
        ctx.notes["refs.mcp"] = marketplace().publish_mcp(ctx.admin, ctx.workspace, url,
                                                          headers={"Authorization": "Bearer {{artifact.TOKEN}}"})
    return ctx.notes["refs.mcp"]


def capability_flow(ctx, name, environment_id, refs, prompt=None, env_vars=None):
    """单步编排：步骤 a 在 environment_id 中选择 refs。"""
    step = flows.step("a", prompt or flows.echo_prompt(), env_vars=env_vars)
    value = flows.definition(ctx, name, [with_capabilities(step, refs)])
    value["environmentId"] = environment_id
    return value


def publish_refused(ctx, value):
    """保存并发布，断言发布返回 HTTP 400，返回错误体。"""
    return flows.expect_api_error(400, lambda: flows.publish(ctx, value))


def get_revision(ctx, value, revision):
    return flows.get(ctx.admin, ctx, "revision-get", definitionId=value["id"], revision=revision)


def restart_control_plane(ctx):
    """重启控制面，让启动迁移运行。port-forward 跟随旧 Pod 断开，所以重新建立。"""
    ctx.kubectl("rollout", "restart", "deployment/fusion-control-plane")
    ctx.kubectl("rollout", "status", "deployment/fusion-control-plane", "--timeout", RESTART_TIMEOUT)
    smoke.ensure_port_forward(ctx.admin.base_url)


# ---- 场景 ----

def environment_list(ctx):
    """E5：通过接口给环境加入 Skill、CLI 和 MCP，读回的清单相同，revision 每次保存加一。"""
    refs = [skill_ref(ctx), cli_ref(ctx), mcp_ref(ctx)]
    environment_id = scenarios.save_environment(ctx, "e2e-refs-list-" + uuid.uuid4().hex[:6], {})
    before = get_environment(ctx, environment_id)["revision"]
    saved = set_capabilities(ctx, environment_id, refs)
    reread = get_environment(ctx, environment_id)
    problems = entry_problems(reread, refs)
    check(not problems, "；".join(problems))
    check(saved["revision"] == reread["revision"] == before + 1, f"revision 为 {before}→{reread['revision']}")
    trimmed = set_capabilities(ctx, environment_id, refs[:1])
    check(refs_of(trimmed) == refs[:1] and trimmed["revision"] == before + 2, f"删除能力后为 {refs_of(trimmed)}")
    return []


def step_selects_mcp(ctx):
    """E6：步骤选择环境清单中的 MCP，发布成功，revision 锁定这个 MCP。"""
    ref = mcp_ref(ctx)
    environment = new_environment(ctx, "refs-mcp", [ref])
    value = capability_flow(ctx, "refs-mcp", environment["id"], [ref])
    revision = get_revision(ctx, value, flows.publish(ctx, value))
    lock = lock_of(revision, ref)
    check(lock is not None and lock.get("kind") == "mcp", f"revision 没有锁定 {ref}：{revision.get('capabilities')}")
    check(lock.get("sha256") == environment["capabilities"][0]["digest"], "锁定的摘要与环境清单不同")
    return []


def not_in_environment(ctx):
    """E7：步骤选择环境清单之外的能力，发布返回 capability.not_in_environment 并指出步骤。"""
    environment = new_environment(ctx, "refs-outside", [skill_ref(ctx)])
    value = capability_flow(ctx, "refs-outside", environment["id"], [skill_ref(ctx), mcp_ref(ctx)])
    problems = refusal_problems(publish_refused(ctx, value), NOT_IN_ENVIRONMENT, "a")
    check(not problems, "；".join(problems))
    return []


def legacy_migration(ctx):
    """E8：继承环境能力的旧草稿发布被拒绝；控制面重启后迁移为明确的引用，重新发布后运行结果相同。"""
    ref = skill_ref(ctx)
    environment = new_environment(ctx, "refs-legacy", [ref], {"MARK_REFS": MARK_VALUE})
    step = flows.step("a", SKILL_PROMPT, env_vars={"MARK_X": "MARK_REFS"})
    value = flows.definition(ctx, "refs-legacy", [{**step, "inheritEnvironmentCapabilities": True}])
    value["environmentId"] = environment["id"]
    problems = refusal_problems(publish_refused(ctx, value), LEGACY_REFERENCE, "a")
    check(not problems, "；".join(problems))
    restart_control_plane(ctx)
    migrated = flows.get(ctx.admin, ctx, "definition-get", definitionId=value["id"])
    node = migrated["workGraph"]["workNodes"][0]
    check(node.get("capabilities") == [ref] and not node.get("inheritEnvironmentCapabilities"),
          f"迁移后的步骤为 {node}")
    check(migrated["revision"] == 2, f"迁移后的 revision 为 {migrated['revision']}，期望 2")
    published = flows.post(ctx.admin, ctx, "definition-publish", definitionId=value["id"], expectedRevision=2)
    run = scenarios.expect_success(ctx, flows.start(ctx, value, published["definition"]["revision"]), ["a"])
    result = flows.result_of(run, "a")
    check(capabilities.SKILL_MARK in result and MARK_VALUE in result, f"result 不含 Skill 标记和环境值：{result!r}")
    return [run["id"]]


def frozen_digest(ctx):
    """E9：已发布的编排在环境把 Skill 升级到新版本后仍运行发布时锁定的版本；新草稿不能再选旧版本。"""
    old = skill_ref(ctx)
    environment = new_environment(ctx, "refs-frozen", [old], {"MARK_REFS": MARK_VALUE})
    value = capability_flow(ctx, "refs-frozen", environment["id"], [old], SKILL_PROMPT, {"MARK_X": "MARK_REFS"})
    revision_number = flows.publish(ctx, value)
    locked = lock_of(get_revision(ctx, value, revision_number), old)
    new = marketplace().publish_skill(ctx.admin, ctx.workspace, skill_v2())
    check(new.split("@")[0] == old.split("@")[0] and new != old, f"新版本引用为 {new}，旧版本为 {old}")
    set_capabilities(ctx, environment["id"], [new])
    run = scenarios.expect_success(ctx, flows.start(ctx, value, revision_number), ["a"])
    result = flows.result_of(run, "a")
    check(capabilities.SKILL_MARK in result and SKILL_V2_MARK not in result, f"运行没有使用锁定的版本：{result!r}")
    check(lock_of(get_revision(ctx, value, revision_number), old) == locked, "发布的锁被改变")
    draft = flows.save(ctx, {**value, "name": value["name"] + " v2"}, expected=revision_number)
    refused = flows.expect_api_error(400, lambda: flows.post(ctx.admin, ctx, "definition-publish", definitionId=value["id"],
                                                             expectedRevision=draft["revision"]))
    check(refused.get("code") == NOT_IN_ENVIRONMENT, f"旧版本的草稿错误码为 {refused.get('code')}")
    return [run["id"]]


def platform_mismatch(ctx):
    """E18：CLI 的平台与 Worker 不同，发布返回 capability.platform_mismatch；平台 any 的 CLI 可以发布。"""
    foreign = cli_ref(ctx, FOREIGN_PLATFORM)
    environment = new_environment(ctx, "refs-platform", [foreign])
    value = capability_flow(ctx, "refs-platform", environment["id"], [foreign])
    body = publish_refused(ctx, value)
    problems = refusal_problems(body, PLATFORM_MISMATCH, "a")
    check(not problems, "；".join(problems))
    check(FOREIGN_PLATFORM in (body.get("data") or {}).get("detail", ""), f"拒绝没有说明平台：{body}")
    portable = cli_ref(ctx)
    set_capabilities(ctx, environment["id"], [portable])
    allowed = capability_flow(ctx, "refs-platform-any", environment["id"], [portable])
    check(flows.publish(ctx, allowed) >= 1, "平台 any 的 CLI 发布失败")
    return []


SCENARIOS = [
    ("refs-environment-list", environment_list), ("refs-step-mcp", step_selects_mcp),
    ("refs-not-in-environment", not_in_environment), ("refs-legacy-migration", legacy_migration),
    ("refs-frozen-digest", frozen_digest), ("refs-platform-mismatch", platform_mismatch),
]
