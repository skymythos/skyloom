{{/*
Embedding runtime helpers. The endpoint stays inside the cluster; the shared API key is the caller authentication boundary.
*/}}
{{- define "fusion.embeddingName" -}}
fusion-embedding-runtime
{{- end -}}

{{- define "fusion.embeddingSelectorLabels" -}}
app.kubernetes.io/name: {{ include "fusion.embeddingName" . }}
app.kubernetes.io/part-of: fusion-harness
{{- end -}}

{{- define "fusion.embeddingSecretName" -}}
{{- $embedding := default (dict) .Values.embedding -}}
{{- default "fusion-embedding-runtime-secrets" $embedding.existingSecret -}}
{{- end -}}

{{- define "fusion.embeddingBaseURL" -}}
{{- printf "http://%s.%s.svc:8080/v1" (include "fusion.embeddingName" .) .Release.Namespace -}}
{{- end -}}

{{/* 控制面仅在尚无 Embedding Gateway 时初始化；复用运行时 Secret。 */}}
{{- define "fusion.embeddingBootstrapEnv" -}}
{{- if and .Values.embedding.enabled (or (not (hasKey .Values.embedding "bootstrapGateway")) .Values.embedding.bootstrapGateway) }}
- name: FUSION_BUILTIN_EMBEDDING_BASE_URL
  value: {{ include "fusion.embeddingBaseURL" . | quote }}
- name: FUSION_BUILTIN_EMBEDDING_API_KEY
  valueFrom:
    secretKeyRef:
      name: {{ include "fusion.embeddingSecretName" . | quote }}
      key: api-key
{{- end }}
{{- end -}}
