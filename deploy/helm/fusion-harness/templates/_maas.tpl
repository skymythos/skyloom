{{- define "fusion.maasIssuer" -}}
{{- $defaultIssuer := printf "%s/oidc" (trimSuffix "/" .Values.publicURL) -}}
{{- $maasIssuer := trim (default "" .Values.maas.issuer) -}}
{{- $oidcIssuer := trim (default "" .Values.oidcProvider.issuer) -}}
{{- default $defaultIssuer (default $oidcIssuer $maasIssuer) -}}
{{- end -}}

{{- define "fusion.maasControlPlaneURL" -}}
{{- trim (default "" .Values.maas.controlPlaneURL) -}}
{{- end -}}

{{- define "fusion.maasGatewayURL" -}}
{{- trim (default "" .Values.maas.gatewayURL) -}}
{{- end -}}

{{- define "fusion.maasIntegrationSecretName" -}}
{{- trim (default "" .Values.maas.existingSecret) -}}
{{- end -}}

{{- define "fusion.maasOidcClientsSecretName" -}}
{{- trim (default "" .Values.oidcProvider.existingSecret) -}}
{{- end -}}

{{- define "fusion.maasValidate" -}}
{{- if dig "builtin" "enabled" false (default (dict) .Values.maas) -}}
{{- fail "maas.builtin 已解耦移除；请使用 deploy/helm/deploy-local.sh --with-lyra（或 deploy/tools/deploy-lyra-bridge.sh）独立部署 lyra-gateway Chart，并通过外部 maas.* 与 oidcProvider.* 对接" -}}
{{- end -}}
{{- if .Values.maas.enabled -}}
{{- $defaultIssuer := printf "%s/oidc" (trimSuffix "/" .Values.publicURL) -}}
{{- $maasIssuer := trim (default "" .Values.maas.issuer) -}}
{{- $oidcIssuer := trim (default "" .Values.oidcProvider.issuer) -}}
{{- $effectiveMaasIssuer := default $defaultIssuer $maasIssuer -}}
{{- $effectiveOidcIssuer := default $defaultIssuer $oidcIssuer -}}
{{- if and .Values.oidcProvider.enabled (or (ne $effectiveMaasIssuer $effectiveOidcIssuer) (and $maasIssuer $oidcIssuer (ne $maasIssuer $oidcIssuer))) -}}
{{- fail "maas.issuer 与 oidcProvider.issuer 必须一致" -}}
{{- end -}}
{{- if and .Values.maas.allowHTTP (ne .Values.environment "local") -}}{{ fail "maas.allowHTTP 仅用于 local 环境" }}{{- end -}}
{{- if not (trim (default "" .Values.maas.existingSecret)) -}}{{ fail "maas.enabled 要求 existingSecret，必须使用独立 integration token" }}{{- end -}}
{{- $controlPlaneURL := include "fusion.maasControlPlaneURL" . -}}
{{- $gatewayURL := include "fusion.maasGatewayURL" . -}}
{{- $consoleURL := trim (default "" .Values.maas.consoleURL) -}}
{{- $issuer := include "fusion.maasIssuer" . -}}
{{- range $name, $value := dict "controlPlaneURL" $controlPlaneURL "gatewayURL" $gatewayURL "consoleURL" $consoleURL "issuer" $issuer -}}
{{- if not (regexMatch "^https?://[^/?#@[:space:]]+(/[^?#[:space:]]*)?$" $value) -}}{{ fail (printf "maas.%s 必须是无凭据和查询参数的 HTTP(S) URL" $name) }}{{- end -}}
{{- if and (not $.Values.maas.allowHTTP) (not (hasPrefix "https://" $value)) -}}{{ fail (printf "maas.%s 必须使用 HTTPS；仅本地验收可显式开启 allowHTTP" $name) }}{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "fusion.maasEnv" -}}
{{- if .Values.maas.enabled }}
- {name: FUSION_MAAS_ENABLED, value: "true"}
- {name: FUSION_MAAS_CONTROL_PLANE_URL, value: {{ include "fusion.maasControlPlaneURL" . | quote }}}
- {name: FUSION_MAAS_GATEWAY_URL, value: {{ include "fusion.maasGatewayURL" . | quote }}}
- {name: FUSION_MAAS_CONSOLE_URL, value: {{ trim (default "" .Values.maas.consoleURL) | quote }}}
- {name: FUSION_MAAS_ISSUER, value: {{ include "fusion.maasIssuer" . | quote }}}
- {name: FUSION_MAAS_ALLOW_HTTP, value: {{ .Values.maas.allowHTTP | toString | quote }}}
- {name: FUSION_MAAS_INTEGRATION_TOKEN_FILE, value: /var/run/secrets/fusion-maas/integration-token}
{{- end }}
{{- end -}}
