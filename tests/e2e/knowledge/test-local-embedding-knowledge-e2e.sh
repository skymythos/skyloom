#!/usr/bin/env sh
# Explicit opt-in backend check. It never reads Kubernetes Secrets or calls a knowledge data plane.
set -eu

project_root=$(CDPATH= cd -- "$(dirname -- "$0")/../../.." && pwd)
base_url=${FUSION_AI_GATEWAY_EMBEDDING_URL:?set the internal AI Gateway Embedding /v1 URL}
api_key=${FUSION_AI_GATEWAY_EMBEDDING_API_KEY:?set the dedicated embedding credential}
model=${FUSION_EMBEDDING_MODEL:-BAAI/bge-m3}
dimension=${FUSION_EMBEDDING_DIMENSION:-1024}

python3 "$project_root/tests/e2e/knowledge/test-embedding-runtime.py" \
  --base-url "$base_url" --api-key "$api_key" --model "$model" --dimension "$dimension"
