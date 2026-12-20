{{- define "fusion.lightragSecretName" -}}
{{- default "lightrag-data-plane-secrets" .Values.lightrag.existingSecret -}}
{{- end -}}
{{- define "fusion.lightragPostgresHost" -}}
{{- if or .Values.postgresql.external.host .Values.postgresql.external.existingSecret -}}
{{- required "外部 PG 模式必须填写 lightrag.postgresql.host 或 postgresql.external.host" (default .Values.postgresql.external.host .Values.lightrag.postgresql.host) -}}
{{- else -}}
fusion-postgresql
{{- end -}}
{{- end -}}
{{- define "fusion.lightragEnv" -}}
{{- if .Values.lightrag.enabled }}
- name: FUSION_LIGHTRAG_BASE_URL
  value: {{ printf "http://lightrag-data-plane.%s.svc:9621" .Release.Namespace | quote }}
- name: FUSION_LIGHTRAG_ORG_ID
  value: {{ required "启用 LightRAG 必须填写真实 lightrag.orgId" .Values.lightrag.orgId | quote }}
- name: FUSION_LIGHTRAG_API_KEY
  valueFrom: {secretKeyRef: {name: {{ include "fusion.lightragSecretName" . | quote }}, key: api-key}}
- name: FUSION_LIGHTRAG_MODEL_BRIDGE_TOKEN
  valueFrom: {secretKeyRef: {name: {{ include "fusion.lightragSecretName" . | quote }}, key: model-bridge-token}}
{{- end }}
{{- end -}}

{{- define "fusion.lightragPostgresPort" -}}
{{- if or .Values.postgresql.external.host .Values.postgresql.external.existingSecret -}}
{{- default .Values.postgresql.external.port .Values.lightrag.postgresql.port -}}
{{- else -}}5432{{- end -}}
{{- end -}}
{{- define "fusion.lightragPostgresDatabase" -}}
{{- if .Values.postgresql.external.existingSecret -}}
{{- required "主 PG 使用 existingSecret 时，必须明确填写 lightrag.postgresql.database" .Values.lightrag.postgresql.database -}}
{{- else if .Values.postgresql.external.host -}}
{{- default .Values.postgresql.external.database .Values.lightrag.postgresql.database -}}
{{- else -}}fusion{{- end -}}
{{- end -}}
