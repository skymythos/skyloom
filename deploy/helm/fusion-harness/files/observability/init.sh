#!/bin/sh
set -eu

attempt=0
until curl --connect-timeout 5 --max-time 30 --fail --silent --show-error "$GREPTIMEDB_ENDPOINT/health" >/dev/null; do
  attempt=$((attempt + 1))
  if [ "$attempt" -ge 120 ]; then
    echo "GreptimeDB did not become healthy after 120 health checks" >&2
    exit 1
  fi
  sleep 2
done

request() {
  response=$(curl --connect-timeout 5 --max-time 30 --fail --silent --show-error "$@")
  if printf '%s' "$response" | grep -q '"error"'; then
    echo "$response" >&2
    exit 1
  fi
  if printf '%s' "$response" | grep -q '"code"'; then
    if ! printf '%s' "$response" | grep -Eq '"code"[[:space:]]*:[[:space:]]*0([,}])'; then
      echo "$response" >&2
      exit 1
    fi
  fi
  printf '%s' "$response"
}

request -X POST "$GREPTIMEDB_ENDPOINT/v1/sql?db=$GREPTIMEDB_DATABASE" --data-urlencode "sql@/etc/greptime-init/content.sql" >/dev/null
request -X POST "$GREPTIMEDB_ENDPOINT/v1/sql?db=$GREPTIMEDB_DATABASE" --data-urlencode "sql@/etc/greptime-init/facts.sql" >/dev/null
request -X POST "$GREPTIMEDB_ENDPOINT/v1/pipelines/fusion_observation_content_v1" -H "X-Greptime-DB-Name: $GREPTIMEDB_DATABASE" -F "pipeline=@/etc/greptime-init/content-pipeline.yaml" >/dev/null
request -X POST "$GREPTIMEDB_ENDPOINT/v1/sql?db=$GREPTIMEDB_DATABASE" --data-urlencode "sql@/etc/greptime-init/quality.sql" >/dev/null
request -X POST "$GREPTIMEDB_ENDPOINT/v1/pipelines/fusion_knowledge_events_v1" -H "X-Greptime-DB-Name: $GREPTIMEDB_DATABASE" -F "pipeline=@/etc/greptime-init/quality-pipeline.yaml" >/dev/null

content=$(request -X POST "$GREPTIMEDB_ENDPOINT/v1/pipelines/_dryrun?pipeline_name=fusion_observation_content_v1" -H "X-Greptime-DB-Name: $GREPTIMEDB_DATABASE" -H 'Content-Type: application/json' --data-binary '{"Timestamp":1787731200000000000,"TraceId":"0123456789abcdef0123456789abcdef","SpanId":"0123456789abcdef","Body":"pipeline probe","LogAttributes":{"fusion.workspace.id":"probe","fusion.observability.run.id":"run-probe","fusion.task.id":"task-probe","fusion.workload.kind":"workflow","fusion.workload.id":"flow-probe","fusion.content.role":"prompt","fusion.content.source":"session_transcript","fusion.event.sequence":1,"fusion.content.size_bytes":14,"fusion.content.truncated":false}}')
quality=$(request -X POST "$GREPTIMEDB_ENDPOINT/v1/pipelines/_dryrun?pipeline_name=fusion_knowledge_events_v1" -H "X-Greptime-DB-Name: $GREPTIMEDB_DATABASE" -H 'Content-Type: application/json' --data-binary '{"Timestamp":1787731200000000000,"ObservedTimestamp":1787731200000000001,"Body":"retrieval.completed","LogAttributes":{"fusion.knowledge.schema_version":"1","fusion.knowledge.event_json":"{\"id\":\"probe\",\"version\":1,\"name\":\"retrieval.completed\",\"at\":\"2026-09-13T00:00:00Z\",\"workspaceId\":\"probe\",\"source\":\"runtime\",\"outcome\":\"succeeded\",\"knowledgeBaseIds\":[]}"}}')
case "$content$quality" in *'"error"'*) echo "GreptimeDB pipeline dry-run failed" >&2; exit 1;; esac
