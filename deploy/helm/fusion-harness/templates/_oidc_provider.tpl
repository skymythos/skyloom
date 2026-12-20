{{- define "fusion.oidcProviderEffectiveEnabled" -}}
{{- if or .Values.oidcProvider.enabled (include "fusion.maasBuiltinEnabled" .) -}}true{{- end -}}
{{- end -}}

{{- define "fusion.oidcProviderEnv" -}}
{{- if include "fusion.oidcProviderEffectiveEnabled" . }}
{{- $secretName := include "fusion.maasOidcClientsSecretName" . -}}
{{- if not $secretName -}}{{ fail "oidcProvider.enabled 要求 existingSecret，注册客户端凭据不能写入 values" }}{{- end -}}
{{- $issuer := include "fusion.maasIssuer" . -}}
{{- if and .Values.oidcProvider.allowInsecureHTTP (ne .Values.environment "local") -}}{{ fail "oidcProvider.allowInsecureHTTP 仅用于 local 环境" }}{{- end -}}
{{- if not (regexMatch "^https?://[^/?#@[:space:]]+/oidc$" $issuer) -}}{{ fail "oidcProvider.issuer 必须是公开 origin/oidc，无凭据、查询参数和片段" }}{{- end -}}
{{- if and (not .Values.oidcProvider.allowInsecureHTTP) (not (hasPrefix "https://" $issuer)) -}}{{ fail "oidcProvider.issuer 必须使用 HTTPS" }}{{- end -}}
- {name: FUSION_OIDC_ENABLED, value: "true"}
- {name: FUSION_OIDC_ISSUER, value: {{ $issuer | quote }}}
- {name: FUSION_OIDC_ALLOW_INSECURE_HTTP, value: {{ .Values.oidcProvider.allowInsecureHTTP | toString | quote }}}
- name: FUSION_OIDC_CLIENTS_JSON
  valueFrom:
    secretKeyRef:
      name: {{ $secretName | quote }}
      key: {{ .Values.oidcProvider.clientsKey | quote }}
{{- end }}
{{- end -}}
