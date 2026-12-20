{{- define "fusion-node-local.validate" -}}
{{- /* 集合性约束无法由 values.schema.json 表达，渲染时逐项验证。 */ -}}
{{- $root := .Values.rootPath -}}
{{- if or (hasSuffix "/" $root) (contains "//" $root) -}}
  {{- fail "rootPath must be an absolute path without trailing or repeated slashes" -}}
{{- end -}}
{{- $seenNames := dict -}}
{{- $seenClaims := dict -}}
{{- $seenNodeDirectories := dict -}}
{{- range $volume := .Values.volumes -}}
  {{- if hasKey $seenNames $volume.name -}}
    {{- fail (printf "duplicate volume name %q" $volume.name) -}}
  {{- end -}}
  {{- if hasKey $seenClaims $volume.claimName -}}
    {{- fail (printf "duplicate volume claimName %q" $volume.claimName) -}}
  {{- end -}}
  {{- $nodeDirectory := printf "%s/%s" $volume.nodeHostname $volume.directory -}}
  {{- if hasKey $seenNodeDirectories $nodeDirectory -}}
    {{- fail (printf "duplicate volume directory %q on node %q" $volume.directory $volume.nodeHostname) -}}
  {{- end -}}
  {{- $_ := set $seenNames $volume.name true -}}
  {{- $_ := set $seenClaims $volume.claimName true -}}
  {{- $_ := set $seenNodeDirectories $nodeDirectory true -}}
{{- end -}}
{{- end -}}
