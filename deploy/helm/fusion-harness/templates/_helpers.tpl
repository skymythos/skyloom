{{- define "fusion.secretName" -}}
{{- default "fusion-control-plane-secrets" .Values.secrets.existingSecret -}}
{{- end -}}
{{- define "fusion.encryptionSecretName" -}}
{{- default "fusion-platform-encryption-key" .Values.secrets.encryptionExistingSecret -}}
{{- end -}}
{{- define "fusion.nonPublicIPv4CIDRs" -}}
{{- list "10.0.0.0/8" "100.64.0.0/10" "127.0.0.0/8" "169.254.0.0/16" "172.16.0.0/12" "192.168.0.0/16" | toJson -}}
{{- end -}}
{{- define "fusion.sandboxRestrictedEgress" -}}
{{- $nonPublic := include "fusion.nonPublicIPv4CIDRs" . | fromJsonArray -}}
{{- $blocked := concat $nonPublic (list "169.254.169.254/32" "169.254.170.2/32") | uniq -}}
- to:
  - namespaceSelector:
      matchLabels:
        kubernetes.io/metadata.name: kube-system
  ports:
  - protocol: UDP
    port: 53
  - protocol: TCP
    port: 53
- to:
  - podSelector:
      matchLabels:
        app.kubernetes.io/name: fusion-control-plane
  ports:
  - protocol: TCP
    port: 8080
  - protocol: TCP
    port: 8082
  - protocol: TCP
    port: 8085
  {{- if and .Values.gateway.egress .Values.gateway.egress.enabled }}
  - protocol: TCP
    port: 8086
  {{- end }}
{{- if .Values.observability.enabled }}
- to:
  - podSelector:
      matchLabels:
        app.kubernetes.io/name: fusion-otel-collector
  ports:
  - protocol: TCP
    port: 4318
{{- end }}
{{- if .Values.mcpGateway.enabled }}
- to:
  - podSelector:
      matchLabels:
        app.kubernetes.io/name: fusion-mcp-gateway
  ports:
  - protocol: TCP
    port: 8093
{{- end }}
{{- if and .Values.gateway.egress .Values.gateway.egress.enabled (ne (default "split" .Values.gateway.topology) "sidecar") }}
- to:
  - podSelector:
      matchLabels:
        app.kubernetes.io/name: fusion-gateway-egress
  ports:
  - protocol: TCP
    port: {{ int (default 8090 .Values.gateway.egress.port) }}
{{- end }}
- to:
  - ipBlock:
      cidr: "0.0.0.0/0"
      except:
      {{- range $exc := $blocked }}
      - {{ $exc | quote }}
      {{- end }}
{{- end -}}
{{- define "fusion.greptimeEndpoint" -}}
{{- default (printf "http://fusion-greptimedb.%s.svc:4000" .Release.Namespace) .Values.observability.greptimeDB.queryEndpoint -}}
{{- end -}}
{{- define "fusion.capabilityMaterializerImage" -}}
{{- default .Values.images.controlPlane .Values.images.capabilityMaterializer -}}
{{- end -}}
{{- define "fusion.runtimeImage" -}}{{- .Values.images.runtime -}}{{- end -}}
{{- define "fusion.developmentEnvironmentImage" -}}{{- default (include "fusion.runtimeImage" .) .Values.images.developmentEnvironment -}}{{- end -}}
{{- define "fusion.embeddingMaxInputTokens" -}}
{{- $embedding := default (dict) .Values.embedding -}}
{{- /* Helm 合并 values 时会移除显式 null 覆盖；缺失字段按默认上限处理。 */ -}}
{{- $value := 8192 -}}
{{- if hasKey $embedding "maxInputTokens" -}}{{- $value = index $embedding "maxInputTokens" -}}{{- end -}}
{{- $string := toString $value -}}
{{- if not (regexMatch "^[1-9][0-9]*$" $string) -}}{{- fail "embedding.maxInputTokens 必须是正整数" -}}{{- end -}}
{{- $string -}}
{{- end -}}
{{- define "fusion.taskSandboxProvider" -}}
{{- default "e2b" .Values.sandbox.taskProvider.type -}}
{{- end -}}
{{- define "fusion.developmentSandboxProvider" -}}
{{- default "agent-sandbox" .Values.sandbox.developmentProvider.type -}}
{{- end -}}
{{- define "fusion.controlPlaneArgs" -}}
{{- $sandboxGatewayURL := .Values.publicURL -}}
{{- $privateSandboxGateway := or .Values.publicAccess.allowInsecureLoadBalancerIP (not .Values.sandbox.publicGateway) -}}
{{- if $privateSandboxGateway -}}
{{- $sandboxGatewayURL = printf "http://fusion-sandbox-gateway.%s.svc:8083" .Release.Namespace -}}
{{- end -}}
{{- $taskProvider := include "fusion.taskSandboxProvider" . -}}
{{- $args := list "-address=0.0.0.0:8080" "-web-dir=/app/web/dist" "-runtime-dir=/var/lib/fusion" "-coding-driver=kubernetes"
  (printf "-task-sandbox-provider=%s" $taskProvider)
  (printf "-development-sandbox-provider=%s" (include "fusion.developmentSandboxProvider" .))
  (printf "-sandbox-runtime-class=%s" .Values.sandbox.runtimeClass)
  (printf "-sandbox-namespace=%s" .Release.Namespace)
  (printf "-sandbox-installation-id=%s" .Values.sandbox.installationID)
  (printf "-runner-image=%s" (include "fusion.runtimeImage" .))
  (printf "-capability-materializer-image=%s" (include "fusion.capabilityMaterializerImage" .))
  (printf "-development-environment-image=%s" (include "fusion.developmentEnvironmentImage" .))
  (printf "-development-environment-storage-class=%s" .Values.sandbox.storageClass)
  (printf "-sandbox-runner-relay=http://fusion-sandbox-gateway.%s.svc:8084" .Release.Namespace)
  (printf "-sandbox-gateway-url=%s" $sandboxGatewayURL) -}}
{{- if not $privateSandboxGateway -}}
{{- $args = append $args (printf "-sandbox-gateway-proxy-upstream=http://fusion-sandbox-gateway.%s.svc:8083" .Release.Namespace) -}}
{{- end -}}
{{- concat $args .Values.controlPlane.extraArgs | toJson -}}
{{- end -}}
{{- define "fusion.gatewayArgs" -}}
{{- $args := list "-address=0.0.0.0:8083" "-runner-address=0.0.0.0:8084"
  (printf "-control-plane-resolver=http://fusion-control-plane.%s.svc:8080" .Release.Namespace)
  (printf "-frame-ancestor=%s" .Values.publicURL) -}}
{{- if or .Values.gateway.insecureCookie .Values.publicAccess.allowInsecureLoadBalancerIP -}}{{- $args = append $args "-insecure-cookie" -}}{{- end -}}
{{- $args | toJson -}}
{{- end -}}

{{/*
已绑定 PVC 的 volumeName、volumeMode、storageClassName 和申请容量不可变。
升级时读取发布命名空间里的现状；lookup 为空时调用方继续渲染 Chart values。
入参：context、PVC 名、Chart 中的申请容量（仅在已绑定且现状没有容量时使用）。
*/}}
{{- define "fusion.existingBoundPVC" -}}
{{- $root := index . 0 -}}
{{- $name := index . 1 -}}
{{- $fallbackSize := index . 2 -}}
{{- $pvc := lookup "v1" "PersistentVolumeClaim" $root.Release.Namespace $name | default dict -}}
{{- $spec := dict -}}
{{- $bound := and (dig "metadata" "name" "" $pvc) (eq (dig "status" "phase" "" $pvc) "Bound") -}}
{{- if $bound -}}
{{- $spec = default dict (index $pvc "spec") -}}
{{- if not (kindIs "map" $spec) -}}{{- $spec = dict -}}{{- end -}}
{{- end -}}
{{- $size := $fallbackSize -}}
{{- if $bound -}}
{{- $liveSize := dig "resources" "requests" "storage" "" $spec -}}
{{- if $liveSize -}}{{- $size = $liveSize -}}{{- end -}}
{{- end -}}
bound: {{ $bound }}
volumeName: {{ dig "volumeName" "" $spec | quote }}
volumeMode: {{ dig "volumeMode" "" $spec | quote }}
hasStorageClass: {{ and $bound (hasKey $spec "storageClassName") }}
storageClass: {{ dig "storageClassName" "" $spec | quote }}
size: {{ $size | quote }}
{{- end -}}

{{- define "fusion.boundPVCFields" -}}
{{- $lines := list -}}
{{- with .volumeName -}}
{{- $lines = append $lines (printf "volumeName: %s" (quote .)) -}}
{{- end -}}
{{- with .volumeMode -}}
{{- $lines = append $lines (printf "volumeMode: %s" (quote .)) -}}
{{- end -}}
{{- if .hasStorageClass -}}
{{- $lines = append $lines (printf "storageClassName: %s" (quote .storageClass)) -}}
{{- end -}}
{{- $lines = append $lines "resources:" -}}
{{- $lines = append $lines "  requests:" -}}
{{- $lines = append $lines (printf "    storage: %s" (quote .size)) -}}
{{- join "\n" $lines -}}
{{- end -}}
