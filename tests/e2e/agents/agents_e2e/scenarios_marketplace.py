"""Marketplace 能力资产的 e2e 场景（E1–E4）。这些场景只调用接口，不运行模型，返回空的 runId 列表。

E1 发布 Skill 得到版本和摘要；同样的内容重新打包再发布，摘要不变。
E2 发布 CLI 成功；缺少 bin/ 或 platform 的包被拒绝，并给出明确的问题代码。
E3 默认开关下发布集群内 HTTP 地址的 MCP。
E4 旧注册表 Skill 出现在 Marketplace 中，旧名称仍然解析到同一个包。
"""

import re

import capabilities
import flows
import marketplace
import smoke
from flows import check

DIGEST = re.compile(r"^[0-9a-f]{64}$")
LEGACY_SKILL = "e2e-legacy-mark"
INVALID_PACKAGE = "marketplace.package.invalid"


def released(api, value):
    """返回能力引用对应的资产和 Release。"""
    _, asset_id, version = marketplace.parse_ref(value)
    asset = marketplace.get_asset(api, asset_id)
    release = marketplace.release_of(asset, version)
    check(release is not None, f"资产 {asset_id} 没有版本 {version}")
    return asset, release


def skill_digest(ctx):
    """E1：同样的 Skill 内容在两个版本中得到同样的摘要。"""
    archive = capabilities.pack(capabilities.SKILL_FIXTURE)
    first = marketplace.publish_skill(ctx.admin, ctx.workspace, archive)
    asset, release = released(ctx.admin, first)
    check(asset["kind"] == "skill" and DIGEST.match(release["digest"] or ""), f"Skill 版本没有包摘要：{release}")
    second = marketplace.publish_package(ctx.admin, ctx.workspace, "skill", marketplace.repack(archive), new_version=True)
    _, again = released(ctx.admin, second)
    check(second != first, "重新发布没有得到新版本")
    check(again["digest"] == release["digest"], f"同样内容的摘要不同：{release['digest']} 与 {again['digest']}")
    ctx.notes["skill_ref"] = second
    return []


def expect_package_issue(ctx, archive, code):
    body = flows.expect_api_error(400, lambda: marketplace.publish_cli(ctx.admin, ctx.workspace, archive))
    check(body.get("code") == INVALID_PACKAGE and code in marketplace.package_issues(body),
          f"错误应包含问题 {code}：{body}")
    return body


def cli_publish(ctx):
    """E2：有效 CLI 包发布成功；缺少 bin/ 或 platform 时拒绝。"""
    archive = capabilities.cli_package("any")
    value = marketplace.publish_cli(ctx.admin, ctx.workspace, archive)
    asset, release = released(ctx.admin, value)
    check(asset["kind"] == "cli" and release["content"].get("platform") == "any" and DIGEST.match(release["digest"]),
          f"CLI 版本不对：{release}")
    expect_package_issue(ctx, marketplace.without(archive, prefix="bin/"), "missing_commands")
    body = expect_package_issue(ctx, marketplace.without(archive, replacements={"platform: any\n": ""}), "invalid_frontmatter")
    check("platform" in body.get("info", ""), f"错误没有说明 platform：{body}")
    ctx.notes["cli_ref"] = value
    return []


def mcp_http(ctx):
    """E3：默认开关下，集群内 HTTP 地址的 MCP 可以发布。"""
    url = capabilities.ensure_mcp_server(ctx.kubectl, smoke.NAMESPACE, smoke.STATE)
    value = marketplace.publish_mcp(ctx.admin, ctx.workspace, url, {"Authorization": "Bearer {{artifact.E2E_MCP_TOKEN}}"})
    _, release = released(ctx.admin, value)
    servers = release["content"]["mcpServers"]
    check([s["url"] for s in servers.values()] == [url], f"MCP 地址不对：{servers}")
    ctx.notes["mcp_ref"] = value
    return []


def legacy_skill(ctx):
    """E4：旧注册表 Skill 以确定的资产 ID 出现在 Marketplace，旧名称解析到同一个包。"""
    capability_id, version, digest = marketplace.publish_legacy_skill(ctx.admin, ctx.workspace, LEGACY_SKILL, capabilities.SKILL_MARK)
    asset_id = marketplace.registry_skill_asset_id(capability_id)
    assets = marketplace.list_assets(ctx.admin, ctx.workspace, "skill")
    asset = next((a for a in assets if a["id"] == asset_id), None)
    check(asset is not None and asset.get("registryCapabilityId"), f"Marketplace 中没有匹配的注册表 Skill {asset_id}")
    release = marketplace.release_of(asset, version)
    check(release is not None and release["digest"] == digest, f"旧 Skill 版本 {version} 的摘要不对：{release}")
    resolved = marketplace.resolve_legacy(ctx.admin, ctx.workspace, LEGACY_SKILL, version)
    check(resolved == digest, f"旧名称解析到 {resolved}，期望 {digest}")
    ctx.notes["legacy_skill_ref"] = marketplace.ref("skill", asset_id, version)
    return []


SCENARIOS = [
    ("marketplace-skill-digest", skill_digest),
    ("marketplace-cli-publish", cli_publish),
    ("marketplace-mcp-http", mcp_http),
    ("marketplace-legacy-skill", legacy_skill),
]
