{{- define "fusion.maasBuiltinEnabled" -}}
{{- $maas := default (dict) .Values.maas -}}
{{- $builtin := default (dict) $maas.builtin -}}
{{- if and $maas.enabled (dig "enabled" true $builtin) -}}true{{- end -}}
{{- end -}}

{{- define "fusion.maasRedisBuiltinEnabled" -}}
{{- $maas := default (dict) .Values.maas -}}
{{- $redis := dig "builtin" "redis" (dict) $maas -}}
{{- if and (include "fusion.maasBuiltinEnabled" .) (not (trim (default "" $redis.address))) -}}true{{- end -}}
{{- end -}}

{{- define "fusion.maasIssuer" -}}
{{- $defaultIssuer := printf "%s/oidc" (trimSuffix "/" .Values.publicURL) -}}
{{- $maasIssuer := trim (default "" .Values.maas.issuer) -}}
{{- $oidcIssuer := trim (default "" .Values.oidcProvider.issuer) -}}
{{- default $defaultIssuer (default $oidcIssuer $maasIssuer) -}}
{{- end -}}

{{- define "fusion.maasControlPlaneURL" -}}
{{- $explicit := trim (default "" .Values.maas.controlPlaneURL) -}}
{{- if $explicit -}}
{{- $explicit -}}
{{- else if include "fusion.maasBuiltinEnabled" . -}}
{{- if .Values.maas.allowHTTP -}}
{{- printf "http://fusion-maas-control-plane.%s.svc.cluster.local:18888" .Release.Namespace -}}
{{- else -}}
{{- trimSuffix "/" (default "" .Values.maas.consoleURL) -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "fusion.maasGatewayURL" -}}
{{- $explicit := trim (default "" .Values.maas.gatewayURL) -}}
{{- if $explicit -}}
{{- $explicit -}}
{{- else if and (include "fusion.maasBuiltinEnabled" .) .Values.maas.allowHTTP -}}
{{- printf "http://fusion-maas-gateway.%s.svc.cluster.local:8080/v1" .Release.Namespace -}}
{{- end -}}
{{- end -}}

{{- define "fusion.maasRuntimeSecretName" -}}
{{- $name := trim (default "" (dig "builtin" "existingSecret" "" .Values.maas)) -}}
{{- default "fusion-maas-runtime" $name -}}
{{- end -}}

{{- define "fusion.maasIntegrationSecretName" -}}
{{- $name := trim (default "" .Values.maas.existingSecret) -}}
{{- if $name -}}
{{- $name -}}
{{- else if include "fusion.maasBuiltinEnabled" . -}}
fusion-maas-integration
{{- end -}}
{{- end -}}

{{- define "fusion.maasOidcClientsSecretName" -}}
{{- $name := trim (default "" .Values.oidcProvider.existingSecret) -}}
{{- if $name -}}
{{- $name -}}
{{- else if include "fusion.maasBuiltinEnabled" . -}}
fusion-maas-oidc-clients
{{- end -}}
{{- end -}}

{{- define "fusion.maasRedisAddress" -}}
{{- $explicit := trim (default "" (dig "builtin" "redis" "address" "" .Values.maas)) -}}
{{- default (printf "fusion-maas-redis.%s.svc:6379" .Release.Namespace) $explicit -}}
{{- end -}}

{{- define "fusion.maasRedisSecretName" -}}
{{- $explicit := trim (default "" (dig "builtin" "redis" "existingSecret" "" .Values.maas)) -}}
{{- default (include "fusion.maasRuntimeSecretName" .) $explicit -}}
{{- end -}}

{{- define "fusion.maasDatabaseSecretName" -}}
{{- $dbSecret := trim (default "" (dig "builtin" "databaseExistingSecret" "" .Values.maas)) -}}
{{- $pgExternalSecret := trim (default "" (dig "external" "existingSecret" "" .Values.postgresql)) -}}
{{- if $dbSecret -}}
{{- $dbSecret -}}
{{- else if $pgExternalSecret -}}
{{- $pgExternalSecret -}}
{{- else -}}
{{- include "fusion.maasRuntimeSecretName" . -}}
{{- end -}}
{{- end -}}

{{- define "fusion.maasDatabaseDsnKey" -}}
{{- $dbSecret := trim (default "" (dig "builtin" "databaseExistingSecret" "" .Values.maas)) -}}
{{- if $dbSecret -}}
{{- default "database-url" (dig "builtin" "databaseDsnKey" "database-url" .Values.maas) -}}
{{- else -}}
database-url
{{- end -}}
{{- end -}}

{{- define "fusion.maasDatabaseURL" -}}
{{- $postgresql := default (dict) .Values.postgresql -}}
{{- $external := default (dict) $postgresql.external -}}
{{- $externalHost := trim (default "" $external.host) -}}
{{- $host := "fusion-postgresql" -}}
{{- $port := "5432" -}}
{{- $sslmode := "disable" -}}
{{- if $externalHost -}}
{{- $host = $externalHost -}}
{{- $port = toString (default 5432 $external.port) -}}
{{- $sslmode = default "require" $external.sslmode -}}
{{- end -}}
{{- $b := default (dict) .Values.maas.builtin -}}
{{- $username := default "ai_gateway" $b.username -}}
{{- $database := default "ai_gateway" $b.database -}}
{{- $password := required "请提供 maas.builtin.secrets.postgresPassword" (dig "secrets" "postgresPassword" "" $b) -}}
{{- printf "postgres://%s:%s@%s:%s/%s?sslmode=%s" ($username | urlquery | replace "+" "%20") ($password | urlquery | replace "+" "%20") $host $port ($database | urlquery | replace "+" "%20") ($sslmode | urlquery | replace "+" "%20") -}}
{{- end -}}

{{- define "fusion.maasValidate" -}}
{{- if .Values.maas.enabled -}}
{{- $defaultIssuer := printf "%s/oidc" (trimSuffix "/" .Values.publicURL) -}}
{{- $maasIssuer := trim (default "" .Values.maas.issuer) -}}
{{- $oidcIssuer := trim (default "" .Values.oidcProvider.issuer) -}}
{{- $effectiveMaasIssuer := default $defaultIssuer $maasIssuer -}}
{{- $effectiveOidcIssuer := default $defaultIssuer $oidcIssuer -}}
{{- if and (or .Values.oidcProvider.enabled (include "fusion.maasBuiltinEnabled" .)) (or (and .Values.oidcProvider.enabled (ne $effectiveMaasIssuer $effectiveOidcIssuer)) (and $maasIssuer $oidcIssuer (ne $maasIssuer $oidcIssuer))) -}}
{{- fail "maas.issuer 与 oidcProvider.issuer 必须一致" -}}
{{- end -}}
{{- if and .Values.maas.allowHTTP (ne .Values.environment "local") -}}{{ fail "maas.allowHTTP 仅用于 local 环境" }}{{- end -}}
{{- $controlPlaneURL := include "fusion.maasControlPlaneURL" . -}}
{{- $gatewayURL := include "fusion.maasGatewayURL" . -}}
{{- $consoleURL := trim (default "" .Values.maas.consoleURL) -}}
{{- $issuer := include "fusion.maasIssuer" . -}}
{{- if not (include "fusion.maasBuiltinEnabled" .) -}}
{{- if not (trim (default "" .Values.maas.existingSecret)) -}}{{ fail "maas.enabled 要求 existingSecret，必须使用独立 integration token" }}{{- end -}}
{{- else -}}
{{- $b := default (dict) .Values.maas.builtin -}}
{{- $img := default (dict) $b.images -}}
{{- $sec := default (dict) $b.secrets -}}
{{- $migMode := default "auto-initialize" (dig "migration" "mode" "auto-initialize" $b) -}}
{{- $db := trim (default "" $b.database) -}}
{{- $user := trim (default "" $b.username) -}}
{{- if not (regexMatch "^[a-z_][a-z0-9_]{0,62}$" $db) -}}{{ fail "maas.builtin.database 必须是合法的 PostgreSQL 标识符" }}{{- end -}}
{{- if not (regexMatch "^[a-z_][a-z0-9_]{0,62}$" $user) -}}{{ fail "maas.builtin.username 必须是合法的 PostgreSQL 标识符" }}{{- end -}}
{{- range $name, $ref := dict "controlPlane" (default "" $img.controlPlane) "gateway" (default "" $img.gateway) -}}
{{- if not (regexMatch "^\\S+@sha256:[a-f0-9]{64}$" $ref) -}}{{ fail (printf "maas.builtin.images.%s 必须固定 @sha256 digest" $name) }}{{- end -}}
{{- end -}}
{{- if and (ne $migMode "disabled") (not (regexMatch "^\\S+@sha256:[a-f0-9]{64}$" (default "" $img.migrations))) -}}
{{- fail "maas.builtin.images.migrations 在启用迁移时必须固定 @sha256 digest" -}}
{{- end -}}
{{- if and (include "fusion.maasRedisBuiltinEnabled" .) (empty (trim (default "" $img.redis))) -}}
{{- fail "启用内置 Redis 时必须提供 maas.builtin.images.redis" -}}
{{- end -}}
{{- if not (has $migMode (list "auto-initialize" "upgrade" "disabled")) -}}{{ fail "maas.builtin.migration.mode 必须是 auto-initialize、upgrade 或 disabled" }}{{- end -}}
{{- if and (not (and (eq .Values.environment "local") .Values.oidcProvider.allowInsecureHTTP)) (not (hasPrefix "https://" $consoleURL)) -}}
{{- fail "内置 MaaS consoleURL 必须使用 HTTPS（仅 local 且开启 oidcProvider.allowInsecureHTTP 时允许 HTTP）" -}}
{{- end -}}
{{- $hasRuntimeSecret := not (empty (trim (default "" $b.existingSecret))) -}}
{{- if $hasRuntimeSecret -}}
{{- if or (empty (trim (default "" .Values.maas.existingSecret))) (empty (trim (default "" .Values.oidcProvider.existingSecret))) -}}
{{- fail "使用 maas.builtin.existingSecret 时必须同时显式提供 maas.existingSecret 与 oidcProvider.existingSecret" -}}
{{- end -}}
{{- else -}}
{{- range $field := list "jwtSecret" "internalApiToken" "gatewayCallbackToken" "lyraEngineToken" "lyraGatewayToken" "lyraDelegationKey" -}}
{{- if empty (trim (default "" (index $sec $field))) -}}{{ fail (printf "请提供 maas.builtin.secrets.%s 或 maas.builtin.existingSecret" $field) }}{{- end -}}
{{- end -}}
{{- if not (regexMatch "^[0-9a-fA-F]{64}$" (trim (default "" $sec.encryptionKey))) -}}{{ fail "maas.builtin.secrets.encryptionKey 必须是 64 位十六进制密钥" }}{{- end -}}
{{- $externalPgHost := trim (default "" (dig "external" "host" "" .Values.postgresql)) -}}
{{- $externalPgSecret := trim (default "" (dig "external" "existingSecret" "" .Values.postgresql)) -}}
{{- $customDbSecret := trim (default "" $b.databaseExistingSecret) -}}
{{- if and (empty $externalPgHost) (empty $externalPgSecret) (empty (default "" $sec.postgresPassword)) -}}
{{- fail "内置 PG 需要 maas.builtin.secrets.postgresPassword" -}}
{{- end -}}
{{- if and (empty $customDbSecret) (empty $externalPgSecret) (empty (default "" $sec.postgresPassword)) -}}
{{- fail "请提供 maas.builtin.secrets.postgresPassword 或 maas.builtin.databaseExistingSecret" -}}
{{- end -}}
{{- if and (include "fusion.maasRedisBuiltinEnabled" .) (empty (trim (default "" (dig "redis" "existingSecret" "" $b)))) (empty (trim (default "" $sec.redisPassword))) -}}
{{- fail "启用内置 Redis 时请提供 maas.builtin.secrets.redisPassword" -}}
{{- end -}}
{{- if and (empty (trim (default "" .Values.maas.existingSecret))) (lt (len (trim (default "" $sec.integrationToken))) 32) -}}
{{- fail "请提供至少 32 字节的 maas.builtin.secrets.integrationToken 或 maas.existingSecret" -}}
{{- end -}}
{{- if lt (len (trim (default "" $sec.oidcClientSecret))) 32 -}}
{{- fail "请提供至少 32 字节的 maas.builtin.secrets.oidcClientSecret" -}}
{{- end -}}
{{- end -}}
{{- end -}}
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
