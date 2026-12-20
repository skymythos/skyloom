#!/usr/bin/env bash
set -euo pipefail

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
kube_context=${FUSION_KUBE_CONTEXT:-orbstack}
namespace=${FUSION_KUBE_NAMESPACE:-fusion}
local_port=${FUSION_GREPTIMEDB_LOCAL_PORT:-14000}
endpoint="http://127.0.0.1:${local_port}"
forward_log=$(mktemp)

kubectl --context "$kube_context" -n "$namespace" port-forward service/fusion-greptimedb "${local_port}:4000" >"$forward_log" 2>&1 &
forward_pid=$!
cleanup() {
  kill "$forward_pid" >/dev/null 2>&1 || true
  wait "$forward_pid" >/dev/null 2>&1 || true
  rm -f "$forward_log"
}
trap cleanup EXIT

ready=0
for _ in {1..40}; do
  if curl --fail --silent --show-error "$endpoint/health" >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 1
done
if [ "$ready" != 1 ]; then
  cat "$forward_log" >&2
  echo "GreptimeDB port-forward did not become ready" >&2
  exit 1
fi

# The content table is deliberately non-append so an administrator can purge
# sensitive transcript bodies immediately. Trace tables remain append-only and
# are governed by their short TTL.
curl --fail --silent --show-error -X POST "$endpoint/v1/sql?db=public" \
  --data-urlencode "sql@$script_dir/greptimedb-content.sql" >/dev/null
curl --fail --silent --show-error -X POST "$endpoint/v1/pipelines/fusion_observation_content_v1" \
  -F "pipeline=@$script_dir/greptimedb-content-pipeline.yaml" >/dev/null
curl --fail --silent --show-error -X POST "$endpoint/v1/sql?db=public" \
  --data-urlencode "sql@$script_dir/greptimedb-quality.sql" >/dev/null
curl --fail --silent --show-error -X POST "$endpoint/v1/pipelines/fusion_knowledge_events_v1" \
  -F "pipeline=@$script_dir/greptimedb-quality-pipeline.yaml" >/dev/null

dryrun_response=$(curl --fail --silent --show-error -X POST "$endpoint/v1/pipelines/_dryrun?pipeline_name=fusion_observation_content_v1" \
  -H "Content-Type: application/json" \
  --data-binary '{"Timestamp":1787731200000000000,"TraceId":"0123456789abcdef0123456789abcdef","SpanId":"0123456789abcdef","Body":"pipeline probe","LogAttributes":{"fusion.workspace.id":"probe","fusion.observability.run.id":"run-probe","fusion.task.id":"task-probe","fusion.workload.kind":"workflow","fusion.workload.id":"flow-probe","fusion.content.role":"prompt","fusion.content.source":"session_transcript","fusion.event.sequence":1,"fusion.content.size_bytes":14,"fusion.content.truncated":false}}')
if [[ "$dryrun_response" == *'"error"'* ]]; then
  echo "$dryrun_response" >&2
  echo "GreptimeDB content pipeline dry-run failed" >&2
  exit 1
fi

quality_dryrun=$(curl --fail --silent --show-error -X POST "$endpoint/v1/pipelines/_dryrun?pipeline_name=fusion_knowledge_events_v1" \
  -H "Content-Type: application/json" \
  --data-binary '{"Timestamp":1787731200000000000,"ObservedTimestamp":1787731200000000001,"Body":"retrieval.completed","LogAttributes":{"fusion.knowledge.schema_version":"1","fusion.knowledge.event_json":"{\"id\":\"probe\",\"version\":1,\"name\":\"retrieval.completed\",\"at\":\"2026-09-13T00:00:00Z\",\"workspaceId\":\"probe\",\"source\":\"runtime\",\"outcome\":\"succeeded\",\"knowledgeBaseIds\":[]}"}}')
if [[ "$quality_dryrun" == *'"error"'* ]]; then
  echo "$quality_dryrun" >&2
  echo "GreptimeDB knowledge quality pipeline dry-run failed" >&2
  exit 1
fi

echo "GreptimeDB content and knowledge quality tables and pipelines are ready"
