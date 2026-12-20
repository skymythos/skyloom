#!/usr/bin/env sh
# Verifies the browser-facing Knowledge HTTP Query/Command contract.
set -eu

project_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
http_handler="$project_root/components/control-plane/internal/transport/httpapi/knowledge/handler.go"
console_api="$project_root/components/console/web/src/lib/http-api.ts"
console_page="$project_root/components/console/web/src/pages/knowledge-page.tsx"
openapi="$project_root/api/openapi/openapi.yaml"

require_literal() {
  file=$1
  literal=$2
  if ! rg -F --quiet -- "$literal" "$file"; then
    echo "missing Knowledge document contract: $literal ($file)" >&2
    exit 1
  fi
}

for operation in \
  knowledge-document/list \
  knowledge-document/get \
  knowledge-document/history \
  knowledge-document/get-revision \
  knowledge-document/save-draft \
  knowledge-document/publish \
  knowledge-document/restore \
  knowledge-folder/list \
  knowledge-folder/create \
  knowledge-folder/move \
  knowledge-folder/archive \
  knowledge-document/move \
  knowledge-document/archive \
  knowledge-document/upload \
  knowledge-document/content
do
  require_literal "$http_handler" "$operation"
  require_literal "$openapi" "/api/v1/$operation"
done

require_literal "$console_api" '"knowledgeDocument.list"'
require_literal "$console_page" "/api/v1/knowledge-document/content"
require_literal "$console_page" "历史版本"
require_literal "$console_page" "恢复为 Draft"

echo "Knowledge document HTTP contract: OK"
