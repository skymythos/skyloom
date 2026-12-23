#!/usr/bin/env sh
set -eu

image_ref=${1:?usage: validate-lightrag-image.sh IMAGE_REF [UPSTREAM_REF] [UPSTREAM_COMMIT]}
upstream_ref=${2:-v1.5.6}
upstream_commit=${3:-b33c6b0812cddf39206e48a9810112e51f025274}
expected_remote_prefix=ghcr.io/skymythos/skyloom-lightrag:v1.5.6-namespace.3@sha256:
expected_local_prefix=localhost:5000/fusion-lightrag:v1.5.6-namespace.3@sha256:

if [ "$upstream_ref" != v1.5.6 ] || [ "$upstream_commit" != b33c6b0812cddf39206e48a9810112e51f025274 ]; then
  echo "only the reviewed LightRAG v1.5.6 / b33c6b0812cddf39206e48a9810112e51f025274 baseline is accepted" >&2
  exit 1
fi
if ! printf '%s' "$image_ref" | grep -Eq '^(ghcr\.io/(skymythos|skymythos-ai)|localhost:5000)/(skyloom|fusion)-lightrag:v1\.5\.6-namespace\.3@sha256:[0-9a-f]{64}$'; then
  echo "image must match $expected_remote_prefix<64 lowercase hex digest> or $expected_local_prefix<64 lowercase hex digest>" >&2
  exit 1
fi
