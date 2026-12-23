{{/* 返回提供平台 database-url 的连接 Secret 名称。 */}}
{{/* 已有的外部 Secret 优先；否则由 Chart 创建固定名称的命名空间内 Secret。 */}}
{{- define "fusion.postgresSecretName" -}}
{{- $postgresql := default (dict) .Values.postgresql -}}
{{- $external := default (dict) $postgresql.external -}}
{{- $existingSecret := trim (default "" $external.existingSecret) -}}
{{- if $existingSecret -}}
{{- $existingSecret -}}
{{- else -}}
fusion-postgres-secrets
{{- end -}}
{{- end -}}
