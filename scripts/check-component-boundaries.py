#!/usr/bin/env python3
"""单遍扫描与跨 worktree 缓存版组件架构边界检查（由 check-component-boundaries.sh 调用）。"""

import fnmatch
import hashlib
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys

try:
    sys.path.insert(0, str(Path(__file__).resolve().parent / "quality"))
    import fast_file_cache  # noqa: E402
except ImportError:
    fast_file_cache = None

PRUNED_DIRS = {"node_modules", ".git", "dist", "target", ".vite", "__pycache__"}

REQUIRED_MODS = (
    "contracts/go.mod", "libraries/go.mod", "components/control-plane/go.mod",
    "components/agent-runner/go.mod", "components/sandbox/agent-sandbox/go.mod",
    "components/sandbox-gateway/go.mod", "components/gateway/go.mod",
    "components/helpers/go.mod", "components/lark-mcp/go.mod", "components/mcp-gateway/go.mod",
)

RETIRED_PATHS = (
    "protocol/openrpc", "contracts/proto/fusion/ide", "contracts/ide", "contracts/gen/go/fusion/ide",
    "components/control-plane/internal/ide", "components/agent-runner/internal/terminal",
    "components/control-plane/internal/sandboxcontrol/contract", "components/control-plane/internal/sandboxcontrol/provider/v2",
    "components/control-plane/internal/sandbox/control/contract", "components/control-plane/internal/sandbox/control/provider/v2",
    "components/sandbox/legacy/providerapi/v2", "providers", "components/sandbox/go.mod",
    "components/sandbox/providers", "components/sandbox/agent-sandbox/internal/legacypod",
    "components/sandbox/agent-sandbox/legacy_recovery.go", "components/sandbox/cubesandbox",
    "components/sandbox/opensandbox", "deploy/prerequisites/opensandbox",
    "components/sandbox/providers/reference", "components/sandbox/providers/kubernetes",
    "components/sandbox/providers/internal/legacypod", "components/sandbox/providers/agent-sandbox/legacy_recovery.go",
    "components/sandbox/conformance", "ai-artifacts/codeserver-extensions",
    "components/agent-ide", "components/lark-cli", "components/ssh-gateway", "components/pi-acp",
    "components/agent-runner/bootstrap-extension", "components/agent-runner/internal/workbenchpatch",
    "components/agent-runner/install-offline-code-server-extensions.sh",
    "components/agent-runner/patch-official-webviews.js", "components/agent-runner/official-webview-control-bridge.js",
    "scripts/fetch-code-server-extensions.py", "deploy/images/Dockerfile.local-overlay",
    "deploy/images/Dockerfile.development-environment-overlay",
    "libraries/memory/mem0", "deploy/mem0", "deploy/control-plane/supervisor.py",
)

RETIRED_FLAT_CP_PKGS = (
    "agentcowork", "agentcoworkmemory", "agentcoworkgovernance", "agentcoworkroutine",
    "workspaceexperience", "roleagent", "agentchannel", "imbot", "platformbot",
    "sandboxaccess", "ideaccess", "sshaccess", "sshbootstrap", "projectide",
    "executionenvironment", "runner", "localworkflow", "runtime", "workflow",
    "capability", "skill", "serverless", "documentsync", "toolchain",
)

RETIRED_ASSISTANT_PKGS = (
    "agents/routine", "bot/identity", "bot/memory",
    "transport/httpapi/agentcowork", "transport/httpapi/agentcoworkmemory",
    "transport/httpapi/agentcoworkgovernance", "transport/httpapi/agentcoworkroutine",
)

RETIRED_RUNNER_DIRS = (
    "contracts/cowork", "components/agent-runner/internal/execution/cowork",
    "components/agent-runner/internal/transport/cowork", "components/agent-runner/internal/command/workflow",
    "components/agent-runner/internal/bootstrap/workflow", "components/agent-runner/internal/execution/automation",
    "components/agent-runner/internal/execution/supervisor", "components/agent-runner/internal/transport/grpc",
    "components/agent-runner/internal/transport/automation", "components/agent-runner/internal/transport/automationauth",
    "components/agent-runner/internal/webaccess", "components/agent-runner/internal/contract",
    "components/agent-runner/internal/developer",
)

BUILD_FILES = (
    "Dockerfile", "Makefile", "go.work", "components/agent-runner/Dockerfile.ide",
    "deploy/images/build-local.sh", "deploy/images/build-release.sh", "deploy/images/Dockerfile.toolchain",
)

IMAGE_HELPERS = (
    "deploy/images/build-local.sh", "deploy/images/build-release.sh", "deploy/images/push-local-registry.sh",
    "deploy/images/check-runtime-base-image.sh", "deploy/images/smoke-control-plane-image.sh",
    "deploy/images/smoke-runtime-image.sh", "deploy/images/smoke-development-environment-image.sh",
    "deploy/images/smoke-desktop-view.sh",
)

FLAG_IMPORT_RE = re.compile(r'^[ \t]*(?:import[ \t]+)?(?:[A-Za-z0-9_.]+[ \t]+)?"flag"[ \t]*(?://.*)?$', re.M)
OS_EXIT_RE = re.compile(r'(?:^|[^A-Za-z0-9_])os[ \t]*\.[ \t]*Exit[ \t]*\(', re.M)
COBRA_IMPORT_RE = re.compile(r'^[ \t]*(?:import[ \t]+)?(?:[A-Za-z0-9_.]+[ \t]+)?"github\.com/spf13/cobra"[ \t]*(?://.*)?$', re.M)
VENDOR_BRANCH_RE = re.compile(r'(?:==|!=)[ \t]*"(?:codex|claude|pi|deepseek)"|case[ \t]*"(?:codex|claude|pi|deepseek)"')
COMPONENT_IMPORT_RE = re.compile(r'github\.com/SkyMythos-ai/fusion-harness/components/[a-zA-Z0-9_-]+[^"\s]*')


def _build_rules():
    """返回 (rule_id, mode, prefixes, regex, message, exclude_kind, exclude_arg)。"""
    rules = [
        ("r01", "prod_go", ("components/agent-runner",), FLAG_IMPORT_RE, "Agent Runner production Go must use Cobra commands instead of the standard flag package", None, None),
        ("r02", "prod_go", ("components/mcp-gateway",), FLAG_IMPORT_RE, "MCP Gateway production Go must use Cobra commands", None, None),
        ("r03", "prod_go", ("components/mcp-gateway/internal",), OS_EXIT_RE, "MCP Gateway internal packages must return errors", None, None),
        ("r04", "prod_go", ("components/gateway",), FLAG_IMPORT_RE, "Fusion Gateway production Go must use Cobra commands", None, None),
        ("r05", "prod_go", ("components/gateway/internal",), OS_EXIT_RE, "Fusion Gateway internal packages must return errors; only cmd may call os.Exit", None, None),
        ("r06", "all_go", ("components/gateway",), re.compile(r'github\.com/jackc/pgx|database/sql|k8s\.io/client-go'), "Fusion Gateway must remain zero-PG and zero-K8s-RBAC stateless data plane", None, None),
        ("r07", "prod_go", ("components/agent-runner/internal",), OS_EXIT_RE, "Agent Runner internal packages must return errors; only cmd may call os.Exit", None, None),
        ("r08", "prod_go", ("components/agent-runner/internal",), COBRA_IMPORT_RE, "Agent Runner business packages must not import Cobra outside internal/command", "substr", "/internal/command/"),
        ("r09", "prod_go", ("components/sandbox/agent-sandbox",), FLAG_IMPORT_RE, "agent-sandbox production Go must use Cobra commands instead of the standard flag package", None, None),
        ("r10", "prod_go", ("components/control-plane/internal/execution",), re.compile(r'fusion-harness/components/control-plane/internal/(?:bot|agents)(?:/|")'), "Shared execution contracts and adapters must not depend on product applications", None, None),
        ("r11", "prod_go", ("components/control-plane/internal/interaction",), re.compile(r'fusion-harness/components/control-plane/internal/(?:bot|agents|channel|interaction/source)(?:/|")'), "Interaction core must use source ports, not Bot, Agents, Channel, or concrete source packages", "prefix", "components/control-plane/internal/interaction/source/"),
        ("r12", "all_go", ("components/control-plane",), re.compile(r'pgtest\.DSN\(t\)'), "PostgreSQL fixtures must use pgtest.Isolated to avoid cross-package schema and identity collisions", None, None),
        ("r13", "prod_go", ("components/control-plane/internal/agents",), re.compile(r'fusion-harness/components/control-plane/internal/(?:workspaceagent|bot/chat)(?:/|")'), "Agents must use shared runtime adapters, never Chat application packages", None, None),
        ("r14", "prod_go", ("components/control-plane/internal/agentruntime",), re.compile(r'fusion-harness/components/control-plane/internal/(?:workspaceagent|bot|asset|task)(?:/|")'), "Agent Runtime must not depend on Chat, planning, assets, or task applications", None, None),
        ("r15", "prod_go", ("components/control-plane/internal/bot/planning",), re.compile(r'fusion-harness/components/control-plane/internal/(?:workspaceagent|bot/chat)(?:/|")'), "Planning must use neutral Agent Runtime contracts, never Chat application types", None, None),
        ("r16", "prod_go", ("components/control-plane/internal/asset",), re.compile(r'fusion-harness/components/control-plane/internal/(?:workspaceagent|bot|agents|transport|bootstrap|marketplace)(?:/|")'), "Asset definitions must not depend on product applications, transport, or composition", None, None),
        ("r17", "prod_go", ("components/agent-runner/internal/execution/engine",), re.compile(r'fusion-harness/components/agent-runner/internal/execution/(?:dag|automation)(?:/|")'), "Shared execution engine must not depend on product execution adapters", None, None),
        ("r18", "prod_go", ("components/agent-runner/internal",), re.compile(r'cowork', re.I), "Runner active code must use current terminology; legacy names belong only to explicit upgrade readers", "basename", "legacy_*.go"),
        ("r19", "all_go", ("components", "libraries"), re.compile(r'fusion-harness/contracts/(?:gen/go/)?ide/|fusion-harness/contracts/gen/go/fusion/ide/'), "IDE host must use Runner contracts, never the retired IDE-specific contract", None, None),
        ("r20", "prod_go", ("components/control-plane/cmd/control-plane", "components/control-plane/internal/bootstrap/application"), re.compile(r'NewFileRepository'), "Control Plane composition root must not construct file repositories", None, None),
        ("r21", "prod_go", ("components/control-plane/internal/bot/task/orchestration",), re.compile(r'StatePath|statePath|persistRecords|task-routes\.json'), "Task orchestration must persist through its PostgreSQL repository, never a local state file", None, None),
        ("r22", "prod_go", ("components/control-plane/internal/sandbox/development",), re.compile(r'ResolveRuntime|sandboxRuntimeService\.Resolve'), "Development Environment must not resolve the Workflow Sandbox Runtime image", None, None),
        ("r23", "prod_go", ("components/sandbox/agent-sandbox",), re.compile(r'os\.(?:WriteFile|OpenFile|Create)|bolt|sqlite|\.json"'), "Sandbox Providers must not persist instance authority to local files or embedded databases", None, None),
        ("r24", "all_go", ("contracts",), re.compile(r'github\.com/SkyMythos-ai/fusion-harness/(?:components|internal|libraries|providerapi)/'), "contracts must not import Component, legacy contract, internal, or implementation library code", None, None),
        ("r25", "all_proto", ("contracts",), re.compile(r'^import[ \t]+"(?:components|internal|libraries|providerapi)/', re.M), "contract Proto files must not import Component, legacy contract, internal, or implementation library schemas", None, None),
        ("r26", "prod_go", ("internal/remotetask",), re.compile(r'github\.com/SkyMythos-ai/fusion-harness/internal/taskruntime'), "control-plane remotetask must not import the Runner taskruntime implementation", None, None),
        ("r27", "prod_go", ("internal/remotetask",), re.compile(r'github\.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/'), "control-plane remotetask core must depend on runnerport/contracts, not Runner implementation or generated transport types", "basename", "legacy_adapter.go"),
        ("r28", "prod_go", ("internal/runnerclient",), re.compile(r'github\.com/SkyMythos-ai/fusion-harness/(?:internal/(?:demo|dagrun|runnerapi|taskruntime)|components/agent-runner/internal/)'), "control-plane runnerclient must not import Runner implementation packages", None, None),
        ("r29", "exact_file", ("components/control-plane/internal/transport/rpc/handler.go",), re.compile(r'github\.com/SkyMythos-ai/fusion-harness/internal/(?:demo|dagrun|remotetask|taskruntime)'), "control-plane RPC handler must consume taskcontract, not Runner implementation types", None, None),
        ("r30", "exact_file", ("components/control-plane/internal/transport/rpc/websocket.go",), re.compile(r'github\.com/SkyMythos-ai/fusion-harness/internal/(?:demo|dagrun|remotetask|taskruntime)'), "control-plane WebSocket handler must consume taskcontract events", None, None),
        ("r31", "prod_go", ("internal/taskcontract",), re.compile(r'github\.com/SkyMythos-ai/fusion-harness/internal/(?:demo|dagrun|remotetask|taskruntime)'), "taskcontract must own its DTO and ports without Runner implementation imports", None, None),
        ("r32", "all_go", ("components/sandbox/agent-sandbox",), re.compile(r'github\.com/SkyMythos-ai/fusion-harness/components/sandbox/providers/kubernetes'), "Agent Sandbox must use Sandbox-internal Kubernetes lowering, not the public Kubernetes Provider", None, None),
        ("r33", "all_go", ("components/control-plane/internal",), re.compile(r'github\.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox'), "Control Plane internals must not import built-in Sandbox Provider implementations", "prefix", "components/control-plane/internal/bootstrap/application/"),
        ("r34", "all_go", ("components", "libraries"), re.compile(r'github\.com/SkyMythos-ai/fusion-harness/(?:cmd|internal|providerapi)/'), "component or library imports a legacy root Go package", None, None),
        ("r35", "all_go", ("components",), re.compile(r'fusion\.sandbox/v2|external-v2|providerapi/v2'), "production and tests must stay on mutable Sandbox V1 until V2 is explicitly released", None, None),
        ("r36", "all_go", ("libraries",), re.compile(r'github\.com/SkyMythos-ai/fusion-harness/components/'), "libraries must not depend on deployable Components", None, None),
        ("r37", "pkg_go", ("components/agent-runner/internal/agentsession",), VENDOR_BRANCH_RE, "Bot business runtime rules must live in its native driver", None, None),
        ("r38", "pkg_go", ("components/agent-runner/internal/agentsession",), re.compile(r'json:"(?:jetbrains|sessionFailure)"|"_fusion/elicitation/'), "Bot business must not decode ACP metadata or encode extension methods", None, None),
        ("r39", "prod_go", ("libraries/harness/agentruntime",), re.compile(r'fusion-harness/contracts/'), "agentruntime definitions must not depend on transport contracts", None, None),
        ("r40", "pkg_go", ("components/agent-runner/internal/harness",), re.compile(r'coder/acp-go-sdk|fusion-harness/contracts/|fusion-harness/components/agent-runner/internal/(?:agentsession|driver|execution|model|harness/acp)(?:["/]|$)', re.M), "Harness core must not depend on protocols, business owners or concrete adapters", None, None),
        ("r41", "prod_go", ("components/agent-runner/internal/harness",), re.compile(r'fusion-harness/components/agent-runner/internal/(?:agentsession|driver|execution|model)(?:["/]|$)', re.M), "Harness adapters must not depend on business execution owners or resolved models", None, None),
        ("r42", "prod_go", ("components/agent-runner/internal/agentsession/acp",), re.compile(r'fusion-harness/components/agent-runner/internal/agentsession"'), "Bot ACP adapter may implement agentsession/port, not depend on Manager", None, None),
        ("r43", "all_go", ("libraries/im/imgateway",), re.compile(r'larksuite/oapi-sdk|fusion-harness/libraries/im/plugins'), "imgateway must not import vendor SDKs or concrete plugins", None, None),
        ("r44", "prod_go", ("components/control-plane/internal",), re.compile(r'larksuite/oapi-sdk|fusion-harness/libraries/im/plugins'), "Control Plane IM domains must inject ports; concrete plugins belong in the composition root", "prefix", "components/control-plane/internal/bootstrap/"),
        ("r45", "all_go", ("components", "libraries"), re.compile(r'github\.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/lark(?:["/]|$)', re.M), "Go code must import the channel/conversation owner, not the retired channel/lark path", None, None),
        ("r46", "prod_go", ("components/control-plane/internal", "components/sandbox-gateway/internal", "components/sandbox/agent-sandbox/internal", "components/helpers/capability-materializer/internal", "components/lark-mcp/internal", "libraries", "contracts"), OS_EXIT_RE, "Go internal/library/contract packages must return errors; only cmd may call os.Exit", None, None),
        ("r47", "prod_go", ("components/control-plane/internal", "components/control-plane/cmd/control-plane", "components/control-plane/cmd/fusion-migrate-conversations", "components/sandbox-gateway", "components/lark-mcp", "libraries", "contracts"), FLAG_IMPORT_RE, "Go production packages and Cobra CLIs must not import standard flag package", None, None),
    ]
    for gw_pkg in ("ingress", "egress", "mcp", "imtransport"):
        others = "|".join(p for p in ("ingress", "egress", "mcp", "imtransport") if p != gw_pkg)
        rules.append((f"gw_{gw_pkg}", "prod_go", (f"components/gateway/internal/{gw_pkg}",), re.compile(rf'fusion-harness/components/gateway/internal/(?:{others})(?:/|")'), f"Fusion Gateway subpackage {gw_pkg} must not import sibling data-plane packages", None, None))
    for domain in ("execution", "userstate", "model/policy", "connector/definition", "sandbox/access"):
        rules.append((f"dom_{domain}", "prod_go", (f"components/control-plane/internal/{domain}",), re.compile(r'fusion-harness/components/control-plane/internal/(?:transport|bootstrap|workspaceexperience)(?:/|")'), f"{domain} must not depend on transport, composition, or the retired mixed store", None, None))
    for peer in ("bot", "agents", "execution"):
        rules.append((f"peer_{peer}", "prod_go", (f"components/control-plane/internal/{peer}",), re.compile(r'fusion-harness/components/control-plane/internal/interaction(?:/|")'), f"{peer} must not import Interaction", None, None))
    for domain in ("execution", "agentsession", "agentconversation", "agentmemory", "workdir", "ide", "artifactinstall"):
        rules.append((f"rdom_{domain}", "prod_go", (f"components/agent-runner/internal/{domain}",), re.compile(r'fusion-harness/components/agent-runner/internal/(?:command|bootstrap|transport)(?:/|")'), f"Runner domain must not depend on command, bootstrap or transport: components/agent-runner/internal/{domain}", None, None))
    for consumer in ("components/control-plane/internal/bot", "components/control-plane/internal/model/gateway", "components/control-plane/internal/sandbox/development", "components/agent-runner/internal/execution"):
        rules.append((f"vnd_{consumer}", "prod_go", (consumer,), VENDOR_BRANCH_RE, f"business runtime rules must live in agentruntime or harness: {consumer}", None, None))
    for consumer in ("agentsession", "agentsession/port", "driver"):
        rules.append((f"nat_{consumer}", "pkg_go", (f"components/agent-runner/internal/{consumer}",), re.compile(r'coder/acp-go-sdk|fusion-harness/components/agent-runner/internal/(?:harness/acp|agentsession/acp|driver/acp)(?:["/]|$)', re.M), f"Native consumer must inject its port, not import ACP implementation: {consumer}", None, None))
    return rules


RULES = _build_rules()
COMPOSITION_STATE_RE = re.compile(r'task-routes\.json|flow-registry\.json|llm-gateways\.json|NewFileBlobStore|stageregistry\.NewMemory|NewMemorySecretLeaseBroker|FUSION_S3_ENDPOINT')
COMP_LEGACY_RE = re.compile(r'github\.com/SkyMythos-ai/fusion-harness/(?:cmd|internal|providerapi)/')
RUNNER_CP_RE = re.compile(r'github\.com/SkyMythos-ai/fusion-harness/(?:cmd|providerapi|internal/(?:rpc|remotetask|runnerclient|taskcontract))/')
CP_RUNNER_RE = re.compile(r'github\.com/SkyMythos-ai/fusion-harness/components/agent-runner/')


def _rule_matches_path(rel, mode, prefixes, exclude_kind, exclude_arg):
    if mode == "exact_file":
        return rel in prefixes
    if mode == "prod_go":
        if not rel.endswith(".go") or rel.endswith("_test.go"):
            return False
    elif mode == "pkg_go":
        if not rel.endswith(".go") or rel.endswith("_test.go"):
            return False
        parent = os.path.dirname(rel)
        if parent not in prefixes:
            return False
    elif mode == "all_go":
        if not rel.endswith(".go"):
            return False
    elif mode == "all_proto":
        if not rel.endswith(".proto"):
            return False
    if mode != "pkg_go":
        if not any(rel == p or rel.startswith(p + "/") for p in prefixes):
            return False
    if exclude_kind == "prefix" and rel.startswith(exclude_arg):
        return False
    if exclude_kind == "substr" and exclude_arg in ("/" + rel):
        return False
    if exclude_kind == "basename" and fnmatch.fnmatch(os.path.basename(rel), exclude_arg):
        return False
    return True


def _eval_file(rel, text, has_cp_cmd_main, has_cp_app_main):
    errors = []
    for _, mode, prefixes, regex, message, exc_kind, exc_arg in RULES:
        if _rule_matches_path(rel, mode, prefixes, exc_kind, exc_arg) and regex.search(text):
            errors.append(message)

    if rel.endswith(".go") and not rel.endswith("_test.go"):
        if has_cp_cmd_main and rel.startswith("components/control-plane/cmd/control-plane/") and COMPOSITION_STATE_RE.search(text):
            errors.append("Control Plane composition root must use PostgreSQL for structured state and S3 for Capability artifacts, without local-file fallback")
        if has_cp_app_main and rel.startswith("components/control-plane/internal/bootstrap/application/") and COMPOSITION_STATE_RE.search(text):
            errors.append("Control Plane composition root must use PostgreSQL for structured state and S3 for Capability artifacts, without local-file fallback")

    if rel == "components/control-plane/internal/bootstrap/application/main.go":
        if re.search(r'developmentenvironment\.Config.*ResolveRuntime|developmentEnvironment.*sandboxRuntimeService\.Resolve', text):
            errors.append("Control Plane must inject a dedicated Development Environment image")

    if rel.startswith("components/") and rel.endswith(".go"):
        parts = rel.split("/")
        if len(parts) >= 3:
            comp = parts[1]
            if comp not in ("agent-runner", "control-plane") and COMP_LEGACY_RE.search(text):
                errors.append(f"components/{comp} imports legacy root implementation or contract code")
            if comp == "agent-runner" and RUNNER_CP_RE.search(text):
                errors.append("agent-runner must not import Control Plane orchestration or browser transport code")
            if comp == "control-plane" and CP_RUNNER_RE.search(text):
                errors.append("control-plane must use Runner V1 contracts and its owned runner port, never Runner packages")
            for imp in set(COMPONENT_IMPORT_RE.findall(text)):
                target_comp = imp[len("github.com/SkyMythos-ai/fusion-harness/components/"):].split("/", 1)[0]
                if target_comp != comp:
                    if comp == "control-plane" and imp == "github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox":
                        continue
                    errors.append(f"components/{comp} imports another Component directly: {imp}")
    return errors


def _collect_source_files(root):
    if fast_file_cache is not None and (root / ".git").exists():
        fp = fast_file_cache.git_file_fingerprints(root, ("*.go", "*.proto"))
        if fp is not None:
            return fp[0], fp[1]
    found = []
    for area in ("contracts", "libraries", "components", "cmd", "internal", "providerapi"):
        area_path = root / area
        if not area_path.exists():
            continue
        for dirpath, dirnames, filenames in os.walk(area_path):
            dirnames[:] = [d for d in dirnames if d not in PRUNED_DIRS]
            for fn in filenames:
                if fn.endswith((".go", ".proto")):
                    rel = os.path.relpath(os.path.join(dirpath, fn), root).replace(os.sep, "/")
                    found.append(rel)
    found.sort()
    return found, {}


def _dockerfile_stage(header, text):
    lines = []
    capture = False
    for line in text.splitlines():
        if line.startswith("FROM "):
            capture = (line == header)
        if capture:
            lines.append(line)
    return "\n".join(lines)


def _check_docker_and_build(root):
    errors = []
    for df in ("Dockerfile", "components/agent-runner/Dockerfile.ide", "deploy/images/Dockerfile.toolchain"):
        p = root / df
        if p.is_file() and "--install-extension" in p.read_text(encoding="utf-8", errors="ignore"):
            errors.append(f"code-server images must not install packaged extensions: {df}")

    for bf in BUILD_FILES:
        p = root / bf
        if p.is_file() and re.search(r'components/(?:agent-ide|pi-acp)(?:/|[^A-Za-z0-9_-]|$)', p.read_text(encoding="utf-8", errors="ignore"), re.M):
            errors.append(f"Runner-owned IDE and Pi ACP must build from components/agent-runner: {bf}")

    toolchain_rel = "deploy/images/Dockerfile.toolchain"
    dockerfile = root / "Dockerfile"
    toolchain = root / toolchain_rel
    df_text = dockerfile.read_text(encoding="utf-8", errors="ignore") if dockerfile.is_file() else None
    tc_text = toolchain.read_text(encoding="utf-8", errors="ignore") if toolchain.is_file() else None

    if df_text is not None:
        if tc_text is None:
            errors.append("Toolchain image must be defined in deploy/images/Dockerfile.toolchain")
        if not re.search(r'^FROM \$\{FUSION_TOOLCHAIN_IMAGE\} AS runtime$', df_text, re.M):
            errors.append("Dockerfile must layer runtime on the toolchain digest")
        if (
            not re.search(r'^FROM scratch AS local-artifacts$', df_text, re.M)
            or not re.search(r'^FROM \$\{FUSION_ARTIFACTS\} AS artifacts$', df_text, re.M)
            or not re.search(r'^FROM \$\{FUSION_RUNTIME_ARTIFACTS\} AS runtime-artifacts$', df_text, re.M)
        ):
            errors.append("Dockerfile must select control-plane and runtime artifacts through their own stages (built-artifacts/local-artifacts and built-artifacts-go)")
        if re.search(r'COPY .* /app/(?:fusion-control-plane|fusion-agent-bot|fusion-agent-bot-smoke|fusion-migrate-memory-files|fusion-migrate-memory-database|fusion-sandbox-gateway|web|machine-downloads)(?:/|$)', _dockerfile_stage("FROM ${FUSION_TOOLCHAIN_IMAGE} AS runtime", df_text), re.M):
            errors.append("Sandbox runtime must exclude platform binaries and Console assets")
        if re.search(r'/app/(?:fusion-harness|fusion-agent-bridge|fusion-ide-host|fusion-acp-stdio-shim)', _dockerfile_stage("FROM control-plane-base AS control-plane", df_text)):
            errors.append("Control Plane image must not ship task runtime binaries")
        if re.search(r'^COPY .* /app/repository-seed', df_text, re.M) or (tc_text and re.search(r'^COPY .* /app/repository-seed', tc_text, re.M)):
            errors.append("Runtime images must not embed the platform source tree")
        harness_builds = len(re.findall(r'go build .* -o /out/fusion-harness \./cmd/fusion-harness', df_text))
        if harness_builds != 1 or re.search(r'go build .*cmd/(?:development-environment|runner-controller)|/out/fusion-(?:development-environment|runner-controller)', df_text):
            errors.append("Agent Runner must be built exactly once as fusion-harness")

    if tc_text is not None:
        if "openssh-client" not in tc_text:
            errors.append("Workflow image must retain the SSH client for Git operations")
        if not (root / "libraries/harness/agentruntime/npm/package-lock.json").is_file() or not df_text or "npm ci --ignore-scripts" not in df_text or "node install.cjs verify" not in df_text:
            errors.append("Workflow image must install and verify Harnesses from the shared dependency lock")
        for line in tc_text.splitlines():
            s = line.lstrip()
            if (s.startswith("COPY ") and "--from=" not in s) or (s.startswith("ADD ") and "--checksum=" not in s):
                errors.append("Toolchain Dockerfile must not read the build context; its content tag hashes only this file")
                break
        if "/app/fusion-" in tc_text:
            errors.append("Toolchain image must not contain Fusion binaries")

    for rel, txt in (("Dockerfile", df_text), (toolchain_rel, tc_text)):
        if txt and re.search(r'openssh-server|/run/sshd|(?:^|[\s/])sshd(?:\s|$)|^EXPOSE .*2222(?:\s|$)', txt, re.M):
            errors.append(f"Runtime images must not restore an SSH server or port 2222: {rel}")
    return errors


def _helm_chart_digest(chart_dir):
    h = hashlib.sha1()
    for dirpath, dirnames, filenames in os.walk(chart_dir):
        dirnames.sort()
        for fn in sorted(filenames):
            full = os.path.join(dirpath, fn)
            rel = os.path.relpath(full, chart_dir).replace(os.sep, "/")
            h.update(rel.encode() + b"\0")
            try:
                with open(full, "rb") as fh:
                    h.update(fh.read())
            except OSError:
                pass
            h.update(b"\0")
    return h.hexdigest()


def check_repository(root):
    errors = []
    has_ee_edition = (root / "components/control-plane/internal/bootstrap/edition/edition_ee.go").is_file()
    for mod in REQUIRED_MODS:
        if mod == "components/gateway/go.mod" and not has_ee_edition and not (root / "components/gateway").exists():
            continue
        if not (root / mod).is_file():
            errors.append(f"component module is missing: {mod}")
    if (root / "components/runner").is_dir():
        errors.append("legacy generic Runner component directory must be renamed to agent-runner")
    if (root / "components/ide-gateway").is_dir():
        errors.append("legacy IDE-specific gateway component directory must be renamed to sandbox-gateway")
    if (root / "components/control-plane/internal/knowledge/legacy").is_dir():
        errors.append("legacy Project Knowledge data plane remains beside the LightRAG-backed knowledge module")
    if (root / "deploy/kubernetes").is_dir():
        errors.append("legacy deploy/kubernetes tree must not return; Helm, images, prerequisites, tools, and tests have separate deploy/ boundaries")
    for retired in RETIRED_PATHS:
        if (root / retired).exists():
            errors.append(f"retired contract or compatibility path must not return: {retired}")
    for pkg in ("larkbot", "larkchannel"):
        if (root / "components/control-plane/internal" / pkg).is_dir():
            errors.append(f"retired vendor-named IM domain package remains: {pkg}")
    if (root / "components/control-plane/internal/channel/lark").is_dir():
        errors.append("retired vendor-named channel source package remains: internal/channel/lark")

    files, tracked_clean = _collect_source_files(root)
    go_files = [f for f in files if f.endswith(".go")]

    for legacy_root in ("cmd", "internal", "providerapi"):
        if any(f.startswith(legacy_root + "/") for f in go_files):
            errors.append(f"legacy root Go package remains after component extraction: {legacy_root}")
    for pkg in RETIRED_FLAT_CP_PKGS:
        prefix = f"components/control-plane/internal/{pkg}/"
        if any(f.startswith(prefix) for f in go_files):
            errors.append(f"retired flat package must not return: components/control-plane/internal/{pkg}")
    for pkg in RETIRED_ASSISTANT_PKGS:
        prefix = f"components/control-plane/internal/{pkg}/"
        if any(f.startswith(prefix) for f in go_files):
            errors.append(f"retired assistant package must not return: components/control-plane/internal/{pkg}")
    for retired in RETIRED_RUNNER_DIRS:
        if any(f.startswith(retired + "/") for f in go_files):
            errors.append(f"retired Runner package must not return: {retired}")
    for legacy_cp in ("internal/identity", "internal/flowplanner", "internal/llmgateway"):
        if any(f.startswith(legacy_cp + "/") for f in go_files):
            errors.append(f"legacy Control Plane package remains after extraction: {legacy_cp}")

    has_cp_cmd_main = (root / "components/control-plane/cmd/control-plane/main.go").is_file()
    has_cp_app_main = (root / "components/control-plane/internal/bootstrap/application/main.go").is_file()
    use_cache = fast_file_cache is not None and (root / ".git").exists()
    cache = fast_file_cache.RuleFileCache(root, "component-boundaries", [__file__, fast_file_cache.__file__]) if use_cache else None
    active_keys = set()
    root_str = str(root)
    state_tag = f"{int(has_cp_cmd_main)}{int(has_cp_app_main)}"

    for rel in files:
        sha = tracked_clean.get(rel)
        cache_sha = f"{sha}:{state_tag}" if sha else None
        if cache is not None and cache_sha:
            active_keys.add(f"{rel}\0{cache_sha}")
            hit, cached_errors = cache.get(rel, cache_sha)
            if hit:
                errors.extend(cached_errors)
                continue
        try:
            with open(os.path.join(root_str, rel), "rb") as fh:
                raw = fh.read()
        except OSError:
            continue
        if cache is not None and not cache_sha:
            cache_sha = f"{fast_file_cache.content_sha1(raw)}:{state_tag}"
            active_keys.add(f"{rel}\0{cache_sha}")
            hit, cached_errors = cache.get(rel, cache_sha)
            if hit:
                errors.extend(cached_errors)
                continue
        file_errors = _eval_file(rel, raw.decode("utf-8", errors="ignore"), has_cp_cmd_main, has_cp_app_main)
        if cache is not None:
            cache.set(rel, cache_sha, file_errors)
        errors.extend(file_errors)

    errors.extend(_check_docker_and_build(root))

    chart_dir = root / "deploy/helm/fusion-harness"
    if chart_dir.is_dir():
        helm_bin = shutil.which("helm")
        if not helm_bin:
            errors.append("Helm is required to validate deploy/helm/fusion-harness")
        else:
            helm_sha = _helm_chart_digest(chart_dir) if cache is not None else None
            helm_hit = False
            if cache is not None and helm_sha:
                active_keys.add(f"__helm__\0{helm_sha}")
                helm_hit, cached_helm = cache.get("__helm__", helm_sha)
                if helm_hit:
                    errors.extend(cached_helm)
            if not helm_hit:
                res = subprocess.run(
                    [helm_bin, "template", "fusion", "deploy/helm/fusion-harness", "--namespace", "fusion", "--values", "deploy/helm/fusion-harness/ci/test-values.yaml"],
                    cwd=root,
                    stdout=subprocess.DEVNULL,
                    stderr=subprocess.PIPE,
                )
                helm_err = [] if res.returncode == 0 else ["Fusion Helm chart must render with its offline CI values"]
                if cache is not None and helm_sha and not helm_err:
                    cache.set("__helm__", helm_sha, [])
                errors.extend(helm_err)

    for helper in IMAGE_HELPERS:
        p = root / helper
        if not p.is_file():
            continue
        h_sha = fast_file_cache.content_sha1(p.read_bytes()) if cache is not None else None
        if cache is not None and h_sha:
            active_keys.add(f"__sh__:{helper}\0{h_sha}")
            hit, cached_sh = cache.get(f"__sh__:{helper}", h_sha)
            if hit:
                errors.extend(cached_sh)
                continue
        res = subprocess.run(["sh", "-n", str(p)], stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
        sh_err = [] if res.returncode == 0 else [f"deployment image helper has invalid shell syntax: {helper}"]
        if cache is not None and h_sha and not sh_err:
            cache.set(f"__sh__:{helper}", h_sha, [])
        errors.extend(sh_err)

    if cache is not None:
        cache.save(active_keys=active_keys)
    return errors


def main():
    repo_root = Path(os.environ.get("REPO_ROOT") or Path(__file__).resolve().parents[1]).resolve()
    errors = check_repository(repo_root)
    if errors:
        seen = set()
        for err in errors:
            if err not in seen:
                seen.add(err)
                print(err, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
