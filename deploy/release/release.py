#!/usr/bin/env python3
"""按已验证的 tag 与镜像 digest 打包；显式 publish 才创建 GitHub Release，不部署。"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[2]
NUMBER = r"(?:0|[1-9][0-9]*)"
TAG = re.compile(rf"v{NUMBER}\.{NUMBER}\.{NUMBER}(?:-[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?(?:\+[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?")
IMAGES = {"toolchain": "skyloom-toolchain", "controlPlane": "skyloom-control-plane", "runtime": "skyloom-runtime"}


def run(*args):
    return subprocess.run(args, cwd=ROOT, check=True, text=True, capture_output=True)


def validate(tag):
    if not TAG.fullmatch(tag):
        raise ValueError("tag 必须是 v 开头的 SemVer，例如 v1.2.3 或 v1.2.3-rc.1")
    commit = run("git", "rev-parse", "HEAD").stdout.strip()
    tagged = run("git", "rev-parse", "--verify", f"refs/tags/{tag}^{{commit}}").stdout.strip()
    if commit != tagged:
        raise ValueError("tag 与 checkout commit 不一致")
    return commit


def repository(value):
    if not re.fullmatch(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+", value):
        raise ValueError("repository 必须是 owner/repo")
    return value


def image_refs(args):
    refs = {"toolchain": args.toolchain, "controlPlane": args.control_plane, "runtime": args.runtime}
    for key, name in IMAGES.items():
        if not re.fullmatch(rf"ghcr\.io/(?:skymythos|skymythos-ai)/{name}@sha256:[0-9a-f]{{64}}", refs[key]):
            raise ValueError(f"{key} 必须是对应 GHCR 镜像的 sha256 digest 引用")
    return refs


def asset_names(tag):
    return [f"fusion-harness-{tag[1:]}.tgz", f"fusion-source-{tag}.tar.gz",
            "images.env", "images.yaml", "provenance.json"]


def checksum(path):
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(block)
    return digest.hexdigest()


def package_chart(tag, commit, output):
    # Helm 也只读取提交快照，避免把 gitignored 私密文件或本机配置放入 Chart。
    with tempfile.TemporaryDirectory() as temp:
        temp = Path(temp)
        archive_path = temp / "chart.tar"
        source = temp / "source"
        source.mkdir()
        run("git", "archive", "--format=tar", f"--output={archive_path}", commit,
            "deploy/helm/fusion-harness")
        with tarfile.open(archive_path) as archive:
            for member in archive:
                if member.isdir():
                    continue
                relative = Path(member.name)
                if not member.isfile() or ".." in relative.parts or not relative.is_relative_to("deploy/helm/fusion-harness"):
                    raise ValueError("Chart 快照只接受预期目录中的普通文件")
                target = source / relative
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_bytes(archive.extractfile(member).read())
        run("helm", "package", str(source / "deploy/helm/fusion-harness"),
            "--version", tag[1:], "--app-version", tag, "--destination", str(output))


def package(args):
    commit = validate(args.tag)
    refs = image_refs(args)
    repo = repository(args.repository)
    output = args.output.resolve()
    if output.is_relative_to(ROOT):
        raise ValueError("产物目录必须在源码仓库之外")
    if run("git", "status", "--porcelain", "--untracked-files=all").stdout:
        raise ValueError("打包只接受干净的提交快照")
    output.mkdir(parents=True, exist_ok=False)
    package_chart(args.tag, commit, output)
    run("git", "archive", "--format=tar.gz", f"--prefix=fusion-{args.tag}/",
        f"--output={output / asset_names(args.tag)[1]}", commit)
    (output / "images.env").write_text("".join(f"{key}={ref}\n" for key, ref in refs.items()))
    (output / "images.yaml").write_text(
        f"# source commit {commit}\nimages:\n  controlPlane: {refs['controlPlane']}\n  runtime: {refs['runtime']}\n")
    provenance = {"schemaVersion": 1, "tag": args.tag, "commit": commit,
                  "repository": repo, "platform": "linux/amd64", "images": refs,
                  "workflowRun": os.environ.get("GITHUB_RUN_ID", ""),
                  "workflowAttempt": os.environ.get("GITHUB_RUN_ATTEMPT", "")}
    (output / "provenance.json").write_text(json.dumps(provenance, indent=2) + "\n")
    (output / "SHA256SUMS").write_text("".join(
        f"{checksum(output / name)}  {name}\n" for name in asset_names(args.tag)))
    print(f"已打包 {args.tag}，commit {commit}，目录 {output}")


def verify_assets(args, commit):
    output = args.output.resolve()
    names = asset_names(args.tag)
    if {p.name for p in output.iterdir()} != set(names + ["SHA256SUMS"]):
        raise ValueError("发布产物缺失或包含非预期文件")
    for name in names + ["SHA256SUMS"]:
        if (output / name).is_symlink() or not (output / name).is_file():
            raise ValueError("发布产物必须是普通文件")
    expected = "".join(f"{checksum(output / name)}  {name}\n" for name in names)
    if (output / "SHA256SUMS").read_text() != expected:
        raise ValueError("发布产物 SHA256SUMS 不匹配")
    provenance = json.loads((output / "provenance.json").read_text())
    if (provenance["tag"], provenance["commit"], provenance["repository"]) != (args.tag, commit, args.repository):
        raise ValueError("发布 provenance 与 tag、commit 或 repository 不一致")
    return [str(output / name) for name in names + ["SHA256SUMS"]]


def verify_remote_tag(repo, tag, commit):
    remote = run("gh", "api", f"repos/{repo}/commits/{tag}", "--jq", ".sha").stdout.strip()
    if remote != commit:
        raise ValueError("远端 tag 已移动或与构建 commit 不一致")


def publish(args):
    commit = validate(args.tag)
    repo = repository(args.repository)
    assets = verify_assets(args, commit)
    verify_remote_tag(repo, args.tag, commit)
    # 分页列出也包括未公开的 draft；只查 /releases/tags 不能作为 draft 不存在的依据。
    existing = run("gh", "api", "--paginate", f"repos/{repo}/releases?per_page=100", "--jq",
                   f'.[] | select(.tag_name == "{args.tag}") | .id')
    if existing.stdout.strip():
        raise ValueError("Release 已存在（包括 draft），禁止覆盖；请人工检查或使用新 tag")
    notes = (f"Source commit: `{commit}`\n\n"
             "包含 Helm Chart、GHCR digest 清单、源码归档和 SHA256SUMS。"
             "镜像已通过 digest 冒烟检查；不包含集群凭据，不自动部署。")
    prerelease = ["--prerelease"] if "-" in args.tag.split("+", 1)[0] else []
    run("gh", "release", "create", args.tag, "--repo", repo, "--verify-tag", "--draft",
        "--title", f"Skyloom {args.tag}", "--notes", notes, *prerelease)
    run("gh", "release", "upload", args.tag, *assets, "--repo", repo)
    verify_remote_tag(repo, args.tag, commit)
    # 上传任一步失败都保留 draft；不删除或覆盖已有 Release。
    run("gh", "release", "edit", args.tag, "--repo", repo, "--draft=false")
    print(f"已发布 {repo} {args.tag}，commit {commit}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=["validate", "package", "publish"])
    parser.add_argument("--tag", required=True)
    parser.add_argument("--repository", default=os.environ.get("GITHUB_REPOSITORY", ""))
    parser.add_argument("--output", type=Path)
    parser.add_argument("--toolchain")
    parser.add_argument("--control-plane")
    parser.add_argument("--runtime")
    args = parser.parse_args()
    if args.command == "validate":
        print(validate(args.tag))
        return
    if args.output is None:
        parser.error("package/publish 需要 --output")
    if args.command == "package":
        if not all([args.toolchain, args.control_plane, args.runtime]):
            parser.error("package 需要三个镜像 digest")
        package(args)
    else:
        publish(args)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, OSError, subprocess.CalledProcessError) as error:
        # 不回显外部命令的 stdout/stderr，避免凭据或外部服务响应进入日志。
        print(f"发布失败：{error}", file=sys.stderr)
        sys.exit(1)
