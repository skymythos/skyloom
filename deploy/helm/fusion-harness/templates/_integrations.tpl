{{/*
Return the S3 Secret name for a Fusion subsystem.  A local Ministack owns the
fixed Secret names; otherwise operators provide a namespace-scoped Secret.
*/}}
{{- define "fusion.capabilityS3SecretName" -}}
{{- $ministack := default (dict) .Values.ministack -}}
{{- $capabilityS3 := default (dict) .Values.capabilityS3 -}}
{{- if $ministack.enabled -}}
fusion-capability-s3
{{- else -}}
{{- required "capabilityS3.existingSecret is required unless ministack.enabled=true" $capabilityS3.existingSecret -}}
{{- end -}}
{{- end -}}

{{- define "fusion.runtimeSnapshotS3SecretName" -}}
{{- $ministack := default (dict) .Values.ministack -}}
{{- $runtimeSnapshotS3 := default (dict) .Values.runtimeSnapshotS3 -}}
{{- if and (not $ministack.enabled) $runtimeSnapshotS3.existingSecret -}}
{{- $runtimeSnapshotS3.existingSecret -}}
{{- else -}}
{{- include "fusion.capabilityS3SecretName" . -}}
{{- end -}}
{{- end -}}

{{- define "fusion.knowledgeS3SecretName" -}}
{{- $ministack := default (dict) .Values.ministack -}}
{{- $knowledge := default (dict) .Values.knowledge -}}
{{- $s3 := default (dict) $knowledge.s3 -}}
{{- if $ministack.enabled -}}
fusion-knowledge-s3
{{- else -}}
{{- required "knowledge.s3.existingSecret is required unless ministack.enabled=true" $s3.existingSecret -}}
{{- end -}}
{{- end -}}

{{/*
Return the Control Plane integration environment.  S3 is a startup contract;
LightRAG runtime bootstrap remains opt-in and requires its complete triplet.
*/}}
{{- define "fusion.integrationEnv" -}}
{{- $knowledge := default (dict) .Values.knowledge -}}
{{- $lightrag := default (dict) $knowledge.lightrag -}}
{{- $baseURL := trim (default "" $lightrag.baseURL) -}}
{{- $orgID := trim (default "" $lightrag.orgId) -}}
{{- $apiKey := trim (default "" $lightrag.apiKey) -}}
{{- if and (or $baseURL $orgID $apiKey) (not (and $baseURL $orgID $apiKey)) -}}
{{- fail "knowledge.lightrag.baseURL、knowledge.lightrag.orgId 和 knowledge.lightrag.apiKey 必须同时设置或同时留空" -}}
{{- end -}}
- name: FUSION_LIGHTRAG_ENABLED
  value: {{ ternary "true" "false" (or .Values.lightrag.enabled (not (empty $baseURL))) | quote }}
- name: FUSION_CAPABILITY_S3_ENDPOINT
  valueFrom: {secretKeyRef: {name: {{ include "fusion.capabilityS3SecretName" . | quote }}, key: endpoint}}
- name: FUSION_CAPABILITY_S3_ACCESS_KEY
  valueFrom: {secretKeyRef: {name: {{ include "fusion.capabilityS3SecretName" . | quote }}, key: access-key}}
- name: FUSION_CAPABILITY_S3_SECRET_KEY
  valueFrom: {secretKeyRef: {name: {{ include "fusion.capabilityS3SecretName" . | quote }}, key: secret-key}}
- name: FUSION_CAPABILITY_S3_BUCKET
  valueFrom: {secretKeyRef: {name: {{ include "fusion.capabilityS3SecretName" . | quote }}, key: bucket}}
- name: FUSION_CAPABILITY_S3_PREFIX
  valueFrom: {secretKeyRef: {name: {{ include "fusion.capabilityS3SecretName" . | quote }}, key: prefix}}
- name: FUSION_CAPABILITY_S3_REGION
  valueFrom: {secretKeyRef: {name: {{ include "fusion.capabilityS3SecretName" . | quote }}, key: region}}
- name: FUSION_CAPABILITY_S3_SECURE
  valueFrom: {secretKeyRef: {name: {{ include "fusion.capabilityS3SecretName" . | quote }}, key: secure}}
- name: FUSION_RUNTIME_SNAPSHOT_S3_ENDPOINT
  valueFrom: {secretKeyRef: {name: {{ include "fusion.runtimeSnapshotS3SecretName" . | quote }}, key: endpoint}}
- name: FUSION_RUNTIME_SNAPSHOT_S3_ACCESS_KEY
  valueFrom: {secretKeyRef: {name: {{ include "fusion.runtimeSnapshotS3SecretName" . | quote }}, key: access-key}}
- name: FUSION_RUNTIME_SNAPSHOT_S3_SECRET_KEY
  valueFrom: {secretKeyRef: {name: {{ include "fusion.runtimeSnapshotS3SecretName" . | quote }}, key: secret-key}}
- name: FUSION_RUNTIME_SNAPSHOT_S3_BUCKET
  valueFrom: {secretKeyRef: {name: {{ include "fusion.runtimeSnapshotS3SecretName" . | quote }}, key: bucket}}
- name: FUSION_RUNTIME_SNAPSHOT_S3_PREFIX
  value: "runtime-snapshots"
- name: FUSION_RUNTIME_SNAPSHOT_S3_REGION
  valueFrom: {secretKeyRef: {name: {{ include "fusion.runtimeSnapshotS3SecretName" . | quote }}, key: region}}
- name: FUSION_RUNTIME_SNAPSHOT_S3_SECURE
  valueFrom: {secretKeyRef: {name: {{ include "fusion.runtimeSnapshotS3SecretName" . | quote }}, key: secure}}
- name: FUSION_KNOWLEDGE_S3_ENDPOINT
  valueFrom: {secretKeyRef: {name: {{ include "fusion.knowledgeS3SecretName" . | quote }}, key: endpoint}}
- name: FUSION_KNOWLEDGE_S3_ACCESS_KEY
  valueFrom: {secretKeyRef: {name: {{ include "fusion.knowledgeS3SecretName" . | quote }}, key: access-key}}
- name: FUSION_KNOWLEDGE_S3_SECRET_KEY
  valueFrom: {secretKeyRef: {name: {{ include "fusion.knowledgeS3SecretName" . | quote }}, key: secret-key}}
- name: FUSION_KNOWLEDGE_S3_BUCKET
  valueFrom: {secretKeyRef: {name: {{ include "fusion.knowledgeS3SecretName" . | quote }}, key: bucket}}
- name: FUSION_KNOWLEDGE_S3_REGION
  valueFrom: {secretKeyRef: {name: {{ include "fusion.knowledgeS3SecretName" . | quote }}, key: region}}
- name: FUSION_KNOWLEDGE_S3_SECURE
  valueFrom: {secretKeyRef: {name: {{ include "fusion.knowledgeS3SecretName" . | quote }}, key: secure}}
- name: FUSION_LIGHTRAG_NAMESPACE_ASSERTION_KEY
  valueFrom: {secretKeyRef: {name: {{ include "fusion.secretName" . | quote }}, key: namespace-assertion-key}}
{{- if .Values.lightrag.enabled }}
{{ include "fusion.lightragEnv" . }}
{{- else if $baseURL }}
- name: FUSION_LIGHTRAG_BASE_URL
  value: {{ $baseURL | quote }}
- name: FUSION_LIGHTRAG_ORG_ID
  value: {{ $orgID | quote }}
- name: FUSION_LIGHTRAG_API_KEY
  valueFrom: {secretKeyRef: {name: fusion-lightrag-bootstrap, key: api-key}}
{{- if $lightrag.modelBridgeToken }}
- name: FUSION_LIGHTRAG_MODEL_BRIDGE_TOKEN
  valueFrom: {secretKeyRef: {name: fusion-lightrag-bootstrap, key: model-bridge-token}}
{{- end }}
{{- end }}
{{- end -}}

{{/* Wait for local S3 readiness without coupling a cloud installation to a Job. */}}
{{- define "fusion.integrationInitContainers" -}}
{{- $ministack := default (dict) .Values.ministack -}}
{{- if $ministack.enabled }}
{{- $image := required "ministack.image is required when ministack.enabled=true" $ministack.image -}}
{{- $artifactBucket := include "fusion.automationArtifactBucket" . -}}
- name: wait-for-ministack-buckets
  resources: {{ $.Values.initResources | toJson }}
  image: {{ $image | quote }}
  imagePullPolicy: {{ default "IfNotPresent" .Values.images.pullPolicy | quote }}
  env:
    - name: S3_ENDPOINT
      valueFrom: {secretKeyRef: {name: fusion-knowledge-s3, key: endpoint}}
    - name: AWS_ACCESS_KEY_ID
      valueFrom: {secretKeyRef: {name: fusion-knowledge-s3, key: access-key}}
    - name: AWS_SECRET_ACCESS_KEY
      valueFrom: {secretKeyRef: {name: fusion-knowledge-s3, key: secret-key}}
    - name: AWS_DEFAULT_REGION
      valueFrom: {secretKeyRef: {name: fusion-knowledge-s3, key: region}}
    - name: CAPABILITY_BUCKET
      valueFrom: {secretKeyRef: {name: fusion-capability-s3, key: bucket}}
    - name: KNOWLEDGE_BUCKET
      valueFrom: {secretKeyRef: {name: fusion-knowledge-s3, key: bucket}}
    {{- if $artifactBucket }}
    - name: ARTIFACT_BUCKET
      value: {{ $artifactBucket | quote }}
    {{- end }}
  command: [python, -c]
  args:
    - |
      import os, time, urllib.request
      import boto3
      from botocore.config import Config
      endpoint = os.environ["S3_ENDPOINT"]
      for _ in range(180):
          try:
              urllib.request.urlopen(endpoint + "/_ministack/health", timeout=2).read()
              client = boto3.client("s3", endpoint_url=endpoint, config=Config(connect_timeout=3, read_timeout=5, retries={"total_max_attempts": 2, "mode": "standard"}))
              buckets = {item["Name"] for item in client.list_buckets()["Buckets"]}
              if {os.environ["CAPABILITY_BUCKET"], os.environ["KNOWLEDGE_BUCKET"]{{ if $artifactBucket }}, os.environ["ARTIFACT_BUCKET"]{{ end }}} <= buckets:
                  break
          except Exception:
              pass
          time.sleep(2)
      else:
          raise RuntimeError("Ministack buckets were not initialized")
  securityContext: {allowPrivilegeEscalation: false, capabilities: {drop: ["ALL"]}, readOnlyRootFilesystem: true, runAsNonRoot: true, runAsUser: 1000, runAsGroup: 1000}
{{- end }}
{{- end -}}

{{/*
Automation 产物存储始终随平台对象存储启用；不再读取历史遗留的 automation.enabled 或
automation.artifacts.enabled 开关。产物的对象键都以 automation/<工作区>/ 开头，
所以产物可以与知识库或能力资产共用一个桶。Ministack 模式默认使用 fusion-knowledge-s3 中的
Ministack 凭据和单独的产物桶。
*/}}
{{- define "fusion.automationArtifactsEnabled" -}}
true
{{- end -}}

{{/*
fusion.automationArtifactReuse 返回 automation.artifacts.reuse：空值、knowledge 或 capability。
非空时复用该子系统的 S3 Secret，所以不能同时设置 automation.artifacts.existingSecret。
*/}}
{{- define "fusion.automationArtifactReuse" -}}
{{- $artifacts := default dict .Values.automation.artifacts -}}
{{- $reuse := default "" $artifacts.reuse -}}
{{- if not (has $reuse (list "" "knowledge" "capability")) -}}
{{- fail "automation.artifacts.reuse 只能是空值、knowledge 或 capability" -}}
{{- end -}}
{{- if and $reuse $artifacts.existingSecret -}}
{{- fail "automation.artifacts.reuse 与 automation.artifacts.existingSecret 不能同时设置" -}}
{{- end -}}
{{- $reuse -}}
{{- end -}}

{{/* fusion.automationArtifactBucket 返回 Ministack 需要创建的产物桶；未启用或复用已有桶时为空。 */}}
{{- define "fusion.automationArtifactBucket" -}}
{{- $ministack := default dict .Values.ministack -}}
{{- if and $ministack.enabled (include "fusion.automationArtifactsEnabled" .) -}}
{{- if or .Values.automation.artifacts.bucket (not (include "fusion.automationArtifactReuse" .)) -}}
{{- default $ministack.artifactBucket .Values.automation.artifacts.bucket -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "fusion.automationArtifactSecretName" -}}
{{- $artifacts := .Values.automation.artifacts -}}
{{- $reuse := include "fusion.automationArtifactReuse" . -}}
{{- if eq $reuse "knowledge" -}}
{{- include "fusion.knowledgeS3SecretName" . -}}
{{- else if eq $reuse "capability" -}}
{{- include "fusion.capabilityS3SecretName" . -}}
{{- else if or $artifacts.existingSecret (not .Values.ministack.enabled) -}}
{{- required "automation.artifacts.existingSecret is required unless ministack.enabled=true or automation.artifacts.reuse is set" $artifacts.existingSecret -}}
{{- else -}}
fusion-knowledge-s3
{{- end -}}
{{- end -}}

{{/*
fusion.automationArtifactEnvValue 渲染一个变量。有 value 时直接使用；没有 value 而有 secret 时，
从这个 Secret 的 key 读取；两者都没有时，用 missing 的文本失败。
*/}}
{{- define "fusion.automationArtifactEnvValue" -}}
- name: {{ .name }}
{{- if .value }}
  value: {{ .value | quote }}
{{- else if .secret }}
  valueFrom: {secretKeyRef: {name: {{ .secret | quote }}, key: {{ .key }}{{ if .optional }}, optional: true{{ end }}}}
{{- else }}
{{- fail .missing }}
{{- end }}
{{- end -}}

{{/*
fusion.automationArtifactEnv 渲染控制面的 FUSION_AUTOMATION_ARTIFACT_* 变量。ENDPOINT 是集群内地址，
控制面把它和访问密钥交给每个 Run Sandbox；PUBLIC_ENDPOINT 是浏览器访问的地址，控制面只用它签名下载链接。
访问密钥只以文件提供。使用 reuse 或非 Ministack 的 existingSecret 时，bucket、endpoint、region 留空则读取
Secret 的同名键。能力 Secret 的 endpoint 不含协议，所以 reuse=capability 时必须设置 endpoint（Ministack 模式除外）。
*/}}
{{- define "fusion.automationArtifactEnv" -}}
{{- $root := . -}}
{{- $artifacts := $root.Values.automation.artifacts -}}
{{- $ministack := default dict $root.Values.ministack -}}
{{- $credentials := default dict $ministack.credentials -}}
{{- $secretName := include "fusion.automationArtifactSecretName" $root -}}
{{- $reuse := include "fusion.automationArtifactReuse" $root -}}
{{- $fromSecret := "" -}}
{{- if or $reuse (and $artifacts.existingSecret (not $ministack.enabled)) -}}{{- $fromSecret = $secretName -}}{{- end -}}
{{- $bucket := $artifacts.bucket -}}
{{- $endpoint := $artifacts.endpoint -}}
{{- $region := $artifacts.region -}}
{{- if $ministack.enabled -}}
{{- if not $reuse -}}{{- $bucket = default $ministack.artifactBucket $bucket -}}{{- end -}}
{{- $endpoint = default (printf "http://fusion-ministack.%s.svc.cluster.local:4566" $root.Release.Namespace) $endpoint -}}
{{- $region = default $credentials.region $region -}}
{{- end -}}
{{- $endpointSecret := $fromSecret -}}
{{- if eq $reuse "capability" -}}{{- $endpointSecret = "" -}}{{- end -}}
{{- $publicEndpoint := default $endpoint $artifacts.publicEndpoint -}}
{{- if not (or $region $fromSecret) -}}{{- $region = "us-east-1" -}}{{- end -}}
{{- $missingEndpoint := "automation.artifacts.endpoint is required unless ministack.enabled=true or the reused Secret has an HTTP(S) endpoint key (reuse=capability always needs it)" -}}
{{ include "fusion.automationArtifactEnvValue" (dict "name" "FUSION_AUTOMATION_ARTIFACT_ENDPOINT" "value" $endpoint "secret" $endpointSecret "key" "endpoint" "missing" $missingEndpoint) }}
{{ include "fusion.automationArtifactEnvValue" (dict "name" "FUSION_AUTOMATION_ARTIFACT_PUBLIC_ENDPOINT" "value" $publicEndpoint "secret" $endpointSecret "key" "endpoint" "missing" $missingEndpoint) }}
{{ include "fusion.automationArtifactEnvValue" (dict "name" "FUSION_AUTOMATION_ARTIFACT_BUCKET" "value" $bucket "secret" $fromSecret "key" "bucket" "missing" "automation.artifacts.bucket is required unless ministack.enabled=true or a reused Secret provides it") }}
{{ include "fusion.automationArtifactEnvValue" (dict "name" "FUSION_AUTOMATION_ARTIFACT_REGION" "value" $region "secret" $fromSecret "key" "region" "optional" true "missing" "") }}
- name: FUSION_AUTOMATION_ARTIFACT_PATH_STYLE
  value: {{ $ministack.enabled | default false | toString | quote }}
- name: FUSION_AUTOMATION_ARTIFACT_ACCESS_KEY_ID_FILE
  value: /var/run/secrets/fusion-artifacts/access-key
- name: FUSION_AUTOMATION_ARTIFACT_SECRET_ACCESS_KEY_FILE
  value: /var/run/secrets/fusion-artifacts/secret-key
{{- end -}}

{{- define "fusion.automationArtifactVolume" -}}
- name: automation-artifacts
  secret:
    secretName: {{ include "fusion.automationArtifactSecretName" . | quote }}
    defaultMode: 288
    items:
      - {key: access-key, path: access-key}
      - {key: secret-key, path: secret-key}
{{- end -}}

{{- define "fusion.automationArtifactMount" -}}
- {name: automation-artifacts, mountPath: /var/run/secrets/fusion-artifacts, readOnly: true}
{{- end -}}
