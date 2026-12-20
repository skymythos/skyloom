"""Marketplace 的 e2e 辅助函数：发布 Skill、CLI 和 MCP 资产，返回能力引用 <kind>/<资产 ID>@<版本>。

资产在工作区范围内按名称复用：Skill 和 CLI 的名称来自包中 SKILL.md 或 CLI.md 的 name，
MCP 的名称由地址和请求头计算。内容与最新版本相同时直接返回已有版本，所以重复运行不会无限增加版本。
"""

import base64
import hashlib
import io
import re
import uuid
import zipfile

ASSET = "/api/v1/marketplace/"
CAPABILITY = "/api/v1/capability/"
SCOPE = "workspace"
PAGE_SIZE = 100
MANIFESTS = {"skill": "SKILL.md", "cli": "CLI.md"}
# 与 contracts/automation/v1 的 RegistrySkillAssetID 使用相同命名空间。
LEGACY_NAMESPACE = uuid.UUID("5c2e8b41-0d7a-4f63-9e15-3ba26cd04719")
SEMVER = re.compile(r"^(\d+)\.(\d+)\.(\d+)$")


# ---- 纯函数 ----

def ref(kind, asset_id, version):
    return f"{kind}/{asset_id}@{version}"


def parse_ref(value):
    """把能力引用拆成 (kind, 资产 ID, 版本)。"""
    kind, rest = value.split("/", 1)
    asset_id, version = rest.split("@", 1)
    return kind, asset_id, version


def manifest_name(zip_bytes, manifest):
    """读取包中 manifest 文件 frontmatter 的 name。"""
    with zipfile.ZipFile(io.BytesIO(zip_bytes)) as archive:
        text = archive.read(manifest).decode()
    match = re.search(r"^name:\s*(\S+)\s*$", text.split("\n---", 1)[0], re.MULTILINE)
    if not match:
        raise ValueError(f"{manifest} 中没有 name")
    return match.group(1).strip("\"'")


def next_version(versions):
    """返回比所有 x.y.z 版本都大的下一个补丁版本；没有版本时返回 1.0.0。"""
    parsed = [tuple(int(part) for part in m.groups()) for m in map(SEMVER.match, versions) if m]
    if not parsed:
        return "1.0.0"
    major, minor, patch = max(parsed)
    return f"{major}.{minor}.{patch + 1}"


def latest_release(asset):
    """资产的最新版本 Release；没有时返回 None。"""
    releases = asset.get("releases") or []
    return next((r for r in releases if r["version"] == asset.get("latestVersion")), releases[-1] if releases else None)


def release_of(asset, version):
    return next((r for r in asset.get("releases") or [] if r["version"] == version), None)


def repack(zip_bytes, date_time=(2020, 2, 2, 2, 2, 2)):
    """用另一个时间和相反的顺序重新打包，文件内容不变。用于检查同样内容得到同样摘要。"""
    source = zipfile.ZipFile(io.BytesIO(zip_bytes))
    buffer = io.BytesIO()
    with source, zipfile.ZipFile(buffer, "w", zipfile.ZIP_DEFLATED) as target:
        for info in reversed(source.infolist()):
            copy = zipfile.ZipInfo(info.filename, date_time)
            copy.external_attr = info.external_attr
            copy.compress_type = zipfile.ZIP_DEFLATED
            target.writestr(copy, source.read(info.filename))
    return buffer.getvalue()


def without(zip_bytes, prefix="", replacements=None):
    """返回去掉 prefix 开头的文件、并替换文本的新包。用于构造无效包。"""
    source = zipfile.ZipFile(io.BytesIO(zip_bytes))
    buffer = io.BytesIO()
    with source, zipfile.ZipFile(buffer, "w", zipfile.ZIP_DEFLATED) as target:
        for info in source.infolist():
            if prefix and info.filename.startswith(prefix):
                continue
            data = source.read(info.filename)
            for old, new in (replacements or {}).items():
                data = data.replace(old.encode(), new.encode())
            target.writestr(info, data)
    return buffer.getvalue()


def mcp_name(url, headers):
    digest = hashlib.sha256(repr((url, sorted((headers or {}).items()))).encode()).hexdigest()
    return "e2e-mcp-" + digest[:10]


def mcp_content(name, url, headers):
    server = {"url": url}
    if headers:
        server["headers"] = dict(headers)
    return {"mcpServers": {name: server}}


def registry_skill_asset_id(capability_id):
    """根据注册表能力 ID 计算其 Marketplace 投影 UUID。"""
    return str(uuid.uuid5(LEGACY_NAMESPACE, f"capability-registry/skill-id/{capability_id}"))


def package_issues(error_body):
    """返回 marketplace.package.invalid 错误中的问题代码列表。"""
    return [issue.get("code") for issue in ((error_body or {}).get("data") or {}).get("issues") or []]


# ---- 接口封装 ----

def list_assets(api, workspace, kind, scope=SCOPE):
    items, page = [], 1
    while True:
        batch = api.request("GET", ASSET + "asset-list", query={"scope": scope, "workspaceId": workspace, "kind": kind,
                                                                "page": page, "size": PAGE_SIZE}) or []
        items.extend(batch)
        if len(batch) < PAGE_SIZE:
            return items
        page += 1


def get_asset(api, asset_id):
    return api.request("GET", ASSET + "asset-get", query={"assetId": asset_id})


def ensure_asset(api, workspace, kind, name, content):
    """返回工作区中这个名称的资产；没有时创建。"""
    found = next((a for a in list_assets(api, workspace, kind) if a["name"] == name and not a.get("registryCapabilityId")), None)
    if found:
        return found
    return api.request("POST", ASSET + "asset-create", {"kind": kind, "name": name, "displayName": name,
                                                              "content": content, "scope": SCOPE, "workspaceId": workspace})


def upload(api, asset, zip_bytes):
    body = {"assetId": asset["id"], "scope": asset["scope"], "expectedRevision": asset["revision"],
            "packageBase64": base64.b64encode(zip_bytes).decode()}
    return api.request("POST", ASSET + "asset-upload-package", body)


def publish_version(api, asset, version, notes="e2e"):
    return api.request("POST", ASSET + "asset-publish", {"assetId": asset["id"], "scope": asset["scope"], "version": version,
                                                         "notes": notes, "expectedRevision": asset["revision"]})


def publish_package(api, workspace, kind, zip_bytes, new_version=False):
    """上传并发布 Skill 或 CLI 包，返回能力引用。包与最新版本相同且 new_version 为假时复用最新版本。"""
    asset = ensure_asset(api, workspace, kind, manifest_name(zip_bytes, MANIFESTS[kind]), {})
    asset = upload(api, asset, zip_bytes)
    latest = latest_release(asset)
    if latest and latest["digest"] == asset["draft"]["content"]["digest"] and not new_version:
        return ref(kind, asset["id"], latest["version"])
    version = next_version([r["version"] for r in asset.get("releases") or []])
    publish_version(api, asset, version)
    return ref(kind, asset["id"], version)


def publish_skill(api, workspace, zip_bytes):
    return publish_package(api, workspace, "skill", zip_bytes)


def publish_cli(api, workspace, zip_bytes):
    return publish_package(api, workspace, "cli", zip_bytes)


def publish_mcp(api, workspace, url, headers=None):
    """发布远程 MCP 资产，返回能力引用。headers 的值是模板，例如 "Bearer {{artifact.TOKEN}}"。"""
    name = mcp_name(url, headers)
    content = mcp_content(name, url, headers)
    asset = ensure_asset(api, workspace, "mcp", name, content)
    latest = latest_release(asset)
    if latest and latest["content"] == content:
        return ref("mcp", asset["id"], latest["version"])
    if asset.get("draft", {}).get("content") != content:
        asset = api.request("POST", ASSET + "asset-save-draft", {"assetId": asset["id"], "scope": asset["scope"],
                                                                 "content": content, "expectedRevision": asset["revision"]})
    version = next_version([r["version"] for r in asset.get("releases") or []])
    publish_version(api, asset, version)
    return ref("mcp", asset["id"], version)


# ---- 旧 Capability Registry ----

def legacy_skill_zip(name, marker):
    """旧注册表 Skill 包：manifest.yaml 和 SKILL.md。"""
    buffer = io.BytesIO()
    with zipfile.ZipFile(buffer, "w", zipfile.ZIP_DEFLATED) as archive:
        archive.writestr("SKILL.md", f"---\nname: {name}\ndescription: Legacy e2e skill.\n---\n\nPrint {marker}.\n")
    return buffer.getvalue()


def legacy_manifest(name, version):
    return f"apiVersion: fusion.io/v1alpha1\nkind: Skill\nmetadata:\n  name: {name}\n  owner: e2e\n  version: {version}\n"


def publish_legacy_skill(api, workspace, name, marker):
    """在旧注册表中发布一个工作区 Skill 的新版本，返回 (注册表能力 ID, 版本, 包摘要)。"""
    existing = api.request("GET", CAPABILITY + "list", query={"workspaceId": workspace, "kind": "skill", "size": PAGE_SIZE}) or []
    current = next((c for c in existing if c["name"] == name and c["scope"] == "workspace_private"), {})
    version = next_version([r["version"] for r in current.get("releases") or []])
    draft = api.request("POST", CAPABILITY + "save-draft", {
        "scope": "workspace_private", "workspaceId": workspace, "kind": "skill", "name": name, "displayName": name,
        "manifest": legacy_manifest(name, version), "blobBase64": base64.b64encode(legacy_skill_zip(name, marker)).decode(),
        "expectedRevision": (current.get("draft") or {}).get("revision", 0)})
    published = api.request("POST", CAPABILITY + "publish", {
        "scope": "workspace_private", "workspaceId": workspace, "kind": "skill", "name": name, "version": version,
        "expectedRevision": draft["draft"]["revision"], "expectedTagRevision": draft.get("tagRevision", 0), "updateLatest": True})
    return published["id"], version, release_of(published, version)["sha256"]


def resolve_legacy(api, workspace, name, version):
    """用旧名称解析注册表 Skill，返回锁定的包摘要。"""
    result = api.request("POST", CAPABILITY + "resolve", {"workspaceId": workspace, "references": [
        {"kind": "skill", "name": name, "version": version, "required": True}]})
    return result["locks"][0]["sha256"]
