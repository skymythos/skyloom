#!/usr/bin/env sh
# 仅构建固定上游的 MinStack 恢复补丁镜像；不推送、不部署、不改 Git 工作区。
set -eu
project_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
image=${1:-fusion-ministack:local}
task_context=$(mktemp -d)
trap 'rm -rf "$task_context"' EXIT HUP INT TERM
mkdir "$task_context/ministack"
cp "$project_root/deploy/images/ministack.Dockerfile" "$task_context/Dockerfile"
cp "$project_root/deploy/images/ministack/apply-empty-bucket-fix.py" "$task_context/ministack/"
source_digest=$(python3 - "$task_context" <<'PY'
import hashlib, pathlib, sys
root = pathlib.Path(sys.argv[1])
digest = hashlib.sha256()
for name in ("Dockerfile", "ministack/apply-empty-bucket-fix.py"):
    digest.update(name.encode() + b"\0" + (root / name).read_bytes())
print(digest.hexdigest())
PY
)
docker build --build-arg "FUSION_SOURCE_DIGEST=$source_digest" -t "$image" "$task_context"
actual=$(docker image inspect "$image" --format '{{index .Config.Labels "io.fusion.source-digest"}}')
[ "$actual" = "$source_digest" ] || { echo 'MinStack source digest mismatch' >&2; exit 1; }
printf '%s\n' "ministack=$image" "sourceDigest=$source_digest"
