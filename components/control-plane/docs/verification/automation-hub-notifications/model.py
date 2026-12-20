"""Automations 直接雇佣并分配 Hub Agent 的目标的有限状态模型；不代表生产代码已满足这些性质。"""

from collections import deque
from dataclasses import dataclass, replace
import json
from pathlib import Path


def trace(parents, state, final=None):
    actions = [] if final is None else [final]
    while parents[state] is not None:
        state, action = parents[state]
        actions.append(action)
    return list(reversed(actions))


def explore(initial, next_states, properties):
    assert all(properties(initial).values()), properties(initial)
    pending = deque([initial])
    parents = {initial: None}
    edges = 0
    while pending:
        state = pending.popleft()
        for action, following in next_states(state):
            edges += 1
            for name, holds in properties(following).items():
                if not holds:
                    return {"ok": False, "property": name,
                            "trace": trace(parents, state, action),
                            "states": len(parents), "transitions": edges}
            if following not in parents:
                parents[following] = (state, action)
                pending.append(following)
    return {"ok": True, "states": len(parents), "transitions": edges}


@dataclass(frozen=True)
class Assignment:
    writes: int = 0
    binding_release: int = 0
    receipt_release: int = 0
    response: bool = False
    acknowledged: bool = False
    employees: int = 0


def assignment_steps(state, mutation=""):
    if not state.acknowledged and state.writes < 2:
        for release in (1, 2, 3):
            if release == 3 and mutation != "allow_non_hub_source":
                continue
            if state.receipt_release and release != state.receipt_release:
                continue
            if not state.receipt_release or mutation == "duplicate_assignment":
                receipt = 0 if mutation == "split_assignment_receipt" else release
                following = replace(state, writes=state.writes + 1,
                                    binding_release=release, receipt_release=receipt,
                                    response=True,
                                    employees=int(mutation == "create_employee"))
            else:
                following = replace(state, response=True)
            yield f"HireAndAssignHubRelease(key=K, release={release})", following
    if state.response:
        yield "CrashOrLoseResponse", replace(state, response=False)
        yield "AcknowledgeAssignment", replace(state, acknowledged=True)


def assignment_properties(state):
    return {
        "雇佣分配不得创建Employee": state.employees == 0,
        "节点来源只能是Hub已发布Agent": state.binding_release in (0, 1, 2),
        "同一命令最多提交一次节点绑定": state.writes <= 1,
        "节点绑定与幂等回执原子提交": state.binding_release == state.receipt_release,
    }


@dataclass(frozen=True)
class Execution:
    phase: str = "draft"
    hub_latest: int = 1
    draft_agent: int = 1
    published: int = 0
    snapshot: int = 0
    run_as: int = -1
    caller: int = -1
    trigger: str = ""
    agent_active: bool = True
    role_grant: bool = True
    member: bool = True
    workspace_key: bool = True
    trigger_grant: bool = True
    environment_caps: int = 3
    dispatch: tuple = ()


def required(version):
    return 3 if version == 1 else 7


def allowed(state):
    return (state.agent_active and state.role_grant and state.member
            and state.workspace_key and state.trigger_grant)


def environment_satisfies(state, version):
    return required(version) & state.environment_caps == required(version)


def execution_steps(state, mutation=""):
    if state.phase in ("done", "blocked"):
        return
    if state.hub_latest == 1:
        yield "PublishHubRelease(v2)", replace(state, hub_latest=2)
    if state.hub_latest == 2 and state.draft_agent == 1 and state.phase in ("draft", "published"):
        yield "HireAndAssignHubReleaseToDraft(v2)", replace(state, draft_agent=2)
    for field in ("agent_active", "role_grant", "member", "workspace_key", "trigger_grant"):
        if getattr(state, field):
            yield f"Revoke({field})", replace(state, **{field: False})
    for caps in (1, 3, 7):
        if caps != state.environment_caps:
            yield f"ChangeEnvironmentCapabilities({caps})", replace(state, environment_caps=caps)
    if state.phase in ("draft", "published") and allowed(state):
        if environment_satisfies(state, state.draft_agent):
            yield "PublishAutomation", replace(state, phase="published", published=state.draft_agent)
    if state.phase == "published" and allowed(state):
        if environment_satisfies(state, state.published):
            for trigger in ("manual", "schedule", "webhook", "api"):
                for caller in (0, 1):
                    run_as = caller if mutation == "caller_is_executor" else (2 if mutation == "publisher_is_executor" else 0)
                    yield f"Admit({trigger}, caller={caller})", replace(
                        state, phase="queued", snapshot=(state.draft_agent if mutation == "use_unpublished_draft" else state.published),
                        run_as=run_as, caller=caller, trigger=trigger)
    if state.phase == "queued":
        yield from dispatch_step(state, mutation)
    if state.phase == "running":
        yield "CompleteRun", replace(state, phase="done")


def dispatch_step(state, mutation):
    authorized = allowed(state)
    if mutation == "no_dispatch_revalidation":
        authorized = True
    if mutation == "personal_credential_fallback":
        authorized = state.agent_active and state.role_grant and state.member and state.trigger_grant
    if not authorized or not environment_satisfies(state, state.snapshot):
        yield "BlockDispatch", replace(state, phase="blocked")
        return
    version = state.hub_latest if mutation == "follow_latest" else state.snapshot
    caps = state.environment_caps if mutation == "inherit_all_capabilities" else required(state.snapshot)
    credential_scope = "workspace" if state.workspace_key else "personal"
    evidence = (version, state.run_as, caps, state.environment_caps,
                state.agent_active, state.role_grant, state.member,
                state.workspace_key, state.trigger_grant, credential_scope)
    yield "DispatchStep", replace(state, phase="running", dispatch=evidence)


def execution_properties(state):
    properties = {
        "运行快照与发布版本一致": not state.snapshot or state.snapshot == state.published,
        "触发者不能替换Automation执行身份": not state.snapshot or state.run_as == 0,
    }
    if state.dispatch:
        version, identity, caps, environment, active, grant, member, key, trigger, scope = state.dispatch
        properties.update({
            "派发不跟随Hub最新版本": version == state.published,
            "派发仅使用Automation授权执行身份": identity == 0,
            "不得回退到个人模型凭据": scope == "workspace",
            "每次派发重新核验当前授权": active and grant and member and key and trigger,
            "环境不能增加Agent能力": caps == required(state.snapshot),
            "必需能力必须获得环境授权": caps & environment == caps,
        })
    return properties


@dataclass(frozen=True)
class Workflow:
    # 0=pending, 1=running, 2=succeeded, 3=failed, 4=canceled
    nodes: tuple = (0, 0)
    generations: tuple = (1, 1)
    accepted: tuple = (0, 0)
    dependency_ok: bool = True
    cancellation: tuple = ()


def update_at(values, index, value):
    following = list(values)
    following[index] = value
    return tuple(following)


def workflow_steps(state, mutation=""):
    if not state.cancellation:
        canceled = tuple(4 if status in (0, 1) else status for status in state.nodes)
        yield "CancelRun", replace(state, nodes=canceled, cancellation=canceled)
    for index, status in enumerate(state.nodes):
        if status == 0 and not state.cancellation:
            dependency = index == 0 or state.nodes[0] == 2
            if dependency or mutation == "ignore_dependencies":
                yield f"Start(node={index})", replace(
                    state, nodes=update_at(state.nodes, index, 1),
                    dependency_ok=state.dependency_ok and dependency)
        if status == 1 and state.generations[index] == 1:
            yield f"CrashAndRecover(node={index})", replace(
                state, nodes=update_at(state.nodes, index, 0),
                generations=update_at(state.generations, index, 2))
        yield from completion_steps(state, index, mutation)


def completion_steps(state, index, mutation):
    status = state.nodes[index]
    for generation in (1, 2):
        running = status == 1 and not state.cancellation
        matching = generation == state.generations[index]
        if mutation == "accept_stale_completion":
            matching = generation <= state.generations[index]
        if mutation == "accept_completion_after_cancel" and status == 4:
            running = True
        if running and matching:
            for outcome in (2, 3):
                yield f"Result(node={index}, generation={generation}, status={outcome})", replace(
                    state, nodes=update_at(state.nodes, index, outcome),
                    accepted=update_at(state.accepted, index, generation))


def workflow_properties(state):
    return {
        "前置节点成功后才执行下游": state.dependency_ok,
        "恢复后旧代次回执不能完成节点": all(
            not accepted or accepted == current
            for accepted, current in zip(state.accepted, state.generations)),
        "取消后不再接纳新的完成回执": not state.cancellation or state.nodes == state.cancellation,
    }


def accepted_node_keys(keys):
    allowed_keys = {"id", "name", "agentRef", "task", "inputs", "outputs",
                    "dependsOn", "environmentId", "approval", "limits"}
    return "agentRef" in keys and set(keys) <= allowed_keys


def check_schema():
    forbidden = ("prompt", "model", "modelMode", "fallbackModel", "skills", "mcps",
                 "capabilities", "agentRuntime", "inheritEnvironmentCapabilities", "executor", "employeeId", "employee")
    cases = 0
    for mask in range(1 << len(forbidden)):
        keys = {"id", "agentRef", "inputs", "outputs"}
        keys.update(key for index, key in enumerate(forbidden) if mask & (1 << index))
        assert accepted_node_keys(keys) == (mask == 0)
        cases += 1
    assert not accepted_node_keys({"id", "inputs"})
    return {"ok": True, "cases": cases + 1}


def progress_examples():
    cases = 0
    for version in (1, 2):
        for trigger in ("manual", "schedule", "webhook", "api"):
            for caller in (0, 1):
                state = Execution(draft_agent=version, hub_latest=version, environment_caps=7)
                for action in ("PublishAutomation", f"Admit({trigger}, caller={caller})", "DispatchStep", "CompleteRun"):
                    candidates = dict(execution_steps(state))
                    assert action in candidates
                    state = candidates[action]
                assert state.phase == "done" and all(execution_properties(state).values())
                cases += 1
    return {"ok": True, "cases": cases,
            "claim": "健康依赖下存在完成路径；不声称任意调度或持续故障下最终完成"}


def main():
    suites = {
        "assignment": (Assignment(), assignment_steps, assignment_properties),
        "execution": (Execution(), execution_steps, execution_properties),
        "workflow": (Workflow(), workflow_steps, workflow_properties),
    }
    results = {name: explore(*suite) for name, suite in suites.items()}
    assert all(result["ok"] for result in results.values()), results
    mutations = {
        "duplicate_assignment": ("assignment", "同一命令最多提交一次节点绑定"),
        "split_assignment_receipt": ("assignment", "节点绑定与幂等回执原子提交"),
        "create_employee": ("assignment", "雇佣分配不得创建Employee"),
        "allow_non_hub_source": ("assignment", "节点来源只能是Hub已发布Agent"),
        "publisher_is_executor": ("execution", "触发者不能替换Automation执行身份"),
        "use_unpublished_draft": ("execution", "运行快照与发布版本一致"),
        "caller_is_executor": ("execution", "触发者不能替换Automation执行身份"),
        "follow_latest": ("execution", "派发不跟随Hub最新版本"),
        "no_dispatch_revalidation": ("execution", "每次派发重新核验当前授权"),
        "inherit_all_capabilities": ("execution", "环境不能增加Agent能力"),
        "personal_credential_fallback": ("execution", "不得回退到个人模型凭据"),
        "ignore_dependencies": ("workflow", "前置节点成功后才执行下游"),
        "accept_stale_completion": ("workflow", "恢复后旧代次回执不能完成节点"),
        "accept_completion_after_cancel": ("workflow", "取消后不再接纳新的完成回执"),
    }
    counterexamples = {}
    for mutation, (suite_name, expected) in mutations.items():
        initial, transition, properties = suites[suite_name]
        result = explore(initial, lambda state: transition(state, mutation), properties)
        assert not result["ok"] and result["property"] == expected, (mutation, result)
        counterexamples[mutation] = result
    report = {
        "supersedes": "上一版Employee方案已被用户要求替换，本模型仅允许Hub Agent节点绑定",
        "scope": "有限域抽象模型；两个发布版本、两个调用身份、四种触发、两节点、每节点两代执行、三种能力集合",
        "assumptions": [
            "模型中的事务是原子的；生产实现须另验数据库事务与约束",
            "runAs 是Automation明确授权的执行主体；与Hub作者、触发者分离",
            "模型和工具凭据均按Automation工作区授权；不借用个人密钥",
            "发布锁定角色与执行配置；升级通过显式重新发布生效",
            "派发边界复核权限；不把撤权解释为可撤销已发生的外部副作用",
            "雇佣等于节点绑定Hub固定发布；不创建Employee；删除节点只删除其绑定",
        ],
        "verified": results,
        "strict_schema": check_schema(),
        "healthy_progress_examples": progress_examples(),
        "mutation_counterexamples": counterexamples,
        "not_proven": ["生产代码符合模型", "真实数据库和网络原子性", "任意规模状态空间",
                       "持续故障下活性", "外部工具副作用恰好一次", "LLM输出可重复性", "生产系统没有Employee调用依赖"],
    }
    destination = Path(__file__).with_name("results.json")
    destination.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
    print(json.dumps({"verified": results, "schema": report["strict_schema"],
                      "progress": report["healthy_progress_examples"],
                      "mutations_detected": len(counterexamples), "report": str(destination)},
                     ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
