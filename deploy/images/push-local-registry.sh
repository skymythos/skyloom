#!/usr/bin/env sh
# 把本地构建的两个部署镜像（控制面和运行时）推送到 OrbStack Docker 中的 registry:3（localhost:5001），
# 取回 digest，并写入一个 Helm values 文件。镜像由 deploy/images/build-local.sh 构建。
# 本脚本不访问 Kubernetes。
set -eu

if [ "$#" -ne 1 ]; then
  echo "usage: $0 <images-values-output.yaml>" >&2
  exit 2
fi
output=$1
registry=${FUSION_LOCAL_REGISTRY:-localhost:5001}
registry_container=${FUSION_LOCAL_REGISTRY_CONTAINER:-fusion-local-registry}
control_plane_image=${FUSION_CONTROL_PLANE_IMAGE:-fusion-control-plane:local}
runtime_image=${FUSION_RUNTIME_IMAGE:-fusion-runtime:local}

for image in "$control_plane_image" "$runtime_image"; do
  if ! docker image inspect "$image" >/dev/null 2>&1; then
    echo "缺少本地镜像 $image；先在干净 worktree 中运行 deploy/images/build-local.sh" >&2
    exit 1
  fi
done

# 定时任务的 producer 使用控制面镜像运行 python3。镜像没有 python3 时停止，不拉取其他镜像。
if ! docker run --rm --pull never --entrypoint python3 "$control_plane_image" -c pass >/dev/null 2>&1; then
  echo "$control_plane_image 中没有可用的 python3；不能作为 routine producer 镜像" >&2
  exit 1
fi

# 运行时镜像必须带有 fusion-harness，任务 Pod 和开发机用它启动。
if ! docker run --rm --pull never --entrypoint test "$runtime_image" -x /app/fusion-harness >/dev/null 2>&1; then
  echo "$runtime_image 中没有可执行的 /app/fusion-harness；不能作为运行时镜像" >&2
  exit 1
fi

# registry:2 的垃圾回收会删除多架构镜像（OCI index）的平台 manifest，连当前标签的镜像也一起删除。
# registry:3 修复了这个问题。registry 只是本地缓存，旧版本的容器直接删除重建。
registry_image=registry:3
if [ -n "$(docker ps --all --quiet --filter "name=^${registry_container}\$")" ] \
  && [ "$(docker inspect --format '{{.Config.Image}}' "$registry_container")" != "$registry_image" ]; then
  docker rm --force --volumes "$registry_container" >/dev/null
fi

if [ -z "$(docker ps --quiet --filter "name=^${registry_container}\$")" ]; then
  if [ -n "$(docker ps --all --quiet --filter "name=^${registry_container}\$")" ]; then
    docker start "$registry_container" >/dev/null
  else
    docker run --detach --restart unless-stopped --name "$registry_container" \
      --publish "127.0.0.1:${registry#*:}:5000" "$registry_image" >/dev/null
  fi
fi

# 每次推送都用同一个标签，旧版本变成没有标签的 manifest，registry 不会自动删除它们。
# 推送前回收这些旧版本，registry 中只保留当前标签和本次推送的版本。
# 回收后重启 registry，清除它对已删除 blob 的缓存，否则之后推送相同的层会失败。
# 新建的 registry 还没有任何镜像，没有可回收的内容。
if docker exec "$registry_container" test -d /var/lib/registry/docker/registry/v2/repositories; then
  docker exec "$registry_container" registry garbage-collect --delete-untagged /etc/distribution/config.yml >/dev/null
  docker restart "$registry_container" >/dev/null
  attempt=0
  until docker exec "$registry_container" wget -q -O /dev/null http://127.0.0.1:5000/v2/ 2>/dev/null; do
    attempt=$((attempt + 1))
    if [ "$attempt" -ge 30 ]; then
      echo "registry 重启后没有就绪：$registry_container" >&2
      exit 1
    fi
    sleep 1
  done
fi

# push_digest 推送镜像，并打印 <registry>/<名称>@sha256:<digest>。
push_digest() {
  name=${1%%:*}
  target="$registry/$name:${1#*:}"
  docker tag "$1" "$target"
  docker push --quiet "$target" >/dev/null
  digest=$(docker image inspect "$target" --format '{{range .RepoDigests}}{{println .}}{{end}}' \
    | grep "^$registry/$name@sha256:" | head -n 1)
  if [ -z "$digest" ]; then
    echo "推送后没有得到 $target 的 digest" >&2
    exit 1
  fi
  printf '%s\n' "$digest"
}

control_plane_ref=$(push_digest "$control_plane_image")
runtime_ref=$(push_digest "$runtime_image")
mkdir -p "$(dirname -- "$output")"
cat > "$output" <<EOF
# 由 deploy/images/push-local-registry.sh 生成；不提交 Git。
images:
  controlPlane: $control_plane_ref
  runtime: $runtime_ref
EOF
printf '%s\n' "controlPlane=$control_plane_ref" "runtime=$runtime_ref"
