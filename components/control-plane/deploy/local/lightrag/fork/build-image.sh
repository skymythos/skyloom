#!/usr/bin/env sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
upstream_ref=${LIGHTRAG_UPSTREAM_REF:-v1.5.6}
upstream_commit=b33c6b0812cddf39206e48a9810112e51f025274
build_mode=${LIGHTRAG_BUILD_MODE:-source}
base_image=${LIGHTRAG_BASE_IMAGE:-localhost:5000/fusion-lightrag:v1.5.6-namespace.2@sha256:b39c0eea75be252a4501a236c27981bdfd09bedbe29d12d02a26bce63902741b}
image=${LIGHTRAG_FORK_IMAGE:-ghcr.io/skymythos-ai/fusion-lightrag:v1.5.6-namespace.3}
source_commit=${FUSION_SOURCE_COMMIT:-$(git -C "$script_dir" rev-parse HEAD)}
npm_registry=${LIGHTRAG_NPM_REGISTRY:-https://registry.npmjs.org/}
debian_mirror=${LIGHTRAG_DEBIAN_MIRROR:-https://deb.debian.org/debian}
offline_resources_dir=${LIGHTRAG_OFFLINE_RESOURCES_DIR:-}
build_root=$(mktemp -d "${TMPDIR:-/tmp}/fusion-lightrag.XXXXXX")
trap 'rm -rf "$build_root"' EXIT HUP INT TERM

if [ "$build_mode" = "overlay" ]; then
  container_id=$(docker create "$base_image")
  trap 'docker rm -f "$container_id" >/dev/null 2>&1 || true; rm -rf "$build_root"' EXIT HUP INT TERM
  mkdir -p "$build_root/source/lightrag/api"
  docker cp "$container_id:/app/lightrag/pipeline.py" "$build_root/source/lightrag/pipeline.py"
  cp "$script_dir/overlay/lightrag/api/fusion_internal.py" "$build_root/source/lightrag/api/fusion_internal.py"
  cp "$script_dir/overlay/lightrag/api/fusion_embedding.py" "$build_root/source/lightrag/api/fusion_embedding.py"
  patch -s -d "$build_root/source" -p1 < "$script_dir/fusion-document-identity.patch"
  cat > "$build_root/source/Dockerfile" <<EOF
ARG BASE_IMAGE=$base_image
FROM \${BASE_IMAGE}
COPY --chown=1000:1000 lightrag/pipeline.py /app/lightrag/pipeline.py
COPY --chown=1000:1000 lightrag/pipeline.py /app/.venv/lib/python3.12/site-packages/lightrag/pipeline.py
COPY --chown=1000:1000 lightrag/api/fusion_internal.py /app/lightrag/api/fusion_internal.py
COPY --chown=1000:1000 lightrag/api/fusion_internal.py /app/.venv/lib/python3.12/site-packages/lightrag/api/fusion_internal.py
COPY --chown=1000:1000 lightrag/api/fusion_embedding.py /app/lightrag/api/fusion_embedding.py
COPY --chown=1000:1000 lightrag/api/fusion_embedding.py /app/.venv/lib/python3.12/site-packages/lightrag/api/fusion_embedding.py
RUN find /app/lightrag /app/.venv/lib/python3.12/site-packages/lightrag -path '*/__pycache__/pipeline*.pyc' -delete
LABEL io.fusion.lightrag.overlay="namespace.3"
LABEL io.fusion.source-commit="$source_commit"
EOF
  docker build --progress=plain --pull \
    --build-arg "BASE_IMAGE=$base_image" \
    --label "org.opencontainers.image.revision=$upstream_commit" \
    --label "org.opencontainers.image.version=$upstream_ref" \
    --label "org.opencontainers.image.source=https://github.com/HKUDS/LightRAG" \
    --label "io.fusion.source-commit=$source_commit" \
    --tag "$image" "$build_root/source"
  docker image inspect "$image" --format '{{index .Id}} {{index .Config.Labels "io.fusion.lightrag.overlay"}}'
  exit 0
fi

if [ "$build_mode" != "source" ]; then
  echo "LIGHTRAG_BUILD_MODE must be source or overlay" >&2
  exit 2
fi

if [ -n "${LIGHTRAG_UPSTREAM_SOURCE_DIR:-}" ]; then
  test -d "$LIGHTRAG_UPSTREAM_SOURCE_DIR/.git"
  mkdir "$build_root/source"
  cp -R "$LIGHTRAG_UPSTREAM_SOURCE_DIR/." "$build_root/source/"
else
  git clone --quiet --depth 1 --branch "$upstream_ref" https://github.com/HKUDS/LightRAG.git "$build_root/source"
fi
test "$(git -C "$build_root/source" rev-parse HEAD)" = "$upstream_commit"
cp "$script_dir/overlay/lightrag/api/fusion_internal.py" "$build_root/source/lightrag/api/fusion_internal.py"
  cp "$script_dir/overlay/lightrag/api/fusion_embedding.py" "$build_root/source/lightrag/api/fusion_embedding.py"
patch -s -d "$build_root/source" -p1 < "$script_dir/lightrag-server.patch"
patch -s -d "$build_root/source" -p1 < "$script_dir/Dockerfile.base-images.patch"
patch -s -d "$build_root/source" -p1 < "$script_dir/fusion-document-identity.patch"
# A restrictive host umask can leave the root-owned entrypoint unreadable by UID 1000.
# Set an explicit mode; chmod +x alone does not restore read permission.
printf '\nRUN chmod 0755 /usr/local/bin/docker-entrypoint.sh\n' >> "$build_root/source/Dockerfile"
mkdir -p "$build_root/source/offline-resources/spacy_models"
if [ -n "$offline_resources_dir" ]; then
  test -d "$offline_resources_dir/spacy_models"
  cp -R "$offline_resources_dir/spacy_models/." "$build_root/source/offline-resources/spacy_models/"
fi
docker build --progress=plain --pull \
  --build-arg "BUN_CONFIG_REGISTRY=$npm_registry" \
  --build-arg "DEBIAN_MIRROR=$debian_mirror" \
  --label "org.opencontainers.image.revision=$upstream_commit" \
  --label "org.opencontainers.image.version=$upstream_ref" \
  --label "org.opencontainers.image.source=https://github.com/HKUDS/LightRAG" \
  --label "io.fusion.source-commit=$source_commit" \
  --label "io.fusion.lightrag.overlay=namespace.3" \
  --tag "$image" "$build_root/source"
docker image inspect "$image" --format '{{index .Id}} {{index .Config.Labels "org.opencontainers.image.revision"}}'
