#!/usr/bin/env sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
compose_file="$script_dir/compose.yaml"

for token in PGKVStorage PGDocStatusStorage PGVectorStorage PGTableGraphStorage BAAI/bge-m3 'EMBEDDING_DIM: "1024"' FUSION_NAMESPACE_GATEWAY_ENABLED FUSION_S3_ENDPOINT FUSION_S3_BUCKET 'WHITELIST_PATHS: /health'; do
  grep -Fq "$token" "$compose_file"
done
! rg -qi 'NodePort|HTTPRoute|Ingress' "$script_dir"

if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
  temporary_env=$(mktemp "${TMPDIR:-/tmp}/lightrag-compose.XXXXXX")
  trap 'rm -f "$temporary_env"' EXIT HUP INT TERM
  sed \
    -e 's#REPLACE_WITH_64_HEX_DIGEST#aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa#' \
    -e 's#replace-with-#validated-#g' \
    "$script_dir/.env.example" > "$temporary_env"
  docker compose --env-file "$temporary_env" -f "$compose_file" config --quiet
fi

printf '%s\n' 'LightRAG local deployment contract is structurally valid.'
