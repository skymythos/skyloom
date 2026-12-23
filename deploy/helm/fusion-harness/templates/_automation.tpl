{{/*
fusion.automationEnv 是控制面执行编排 Run 的配置。Automation 始终启用，控制面为每个 Run 创建一个
Sandbox（agent-run 用途，运行时类与任务 Sandbox 相同），Run 结束或等待审批时删除它。
新控制面已移除开关始终启用；固定输出 FUSION_AUTOMATION_ENABLED="true" 仅兼容尚未升级镜像的存量控制面二进制。
*/}}
{{- define "fusion.automationEnv" -}}
{{- $automation := default dict .Values.automation -}}
{{- $sandbox := default dict $automation.sandbox -}}
- name: FUSION_AUTOMATION_ENABLED
  value: "true"
- name: FUSION_AUTOMATION_SANDBOXES_PER_WORKSPACE
  value: {{ $sandbox.maxPerWorkspace | default 4 | toString | quote }}
- name: FUSION_AUTOMATION_SANDBOX_START_TIMEOUT
  value: {{ $sandbox.startTimeout | default "5m" | quote }}
- name: FUSION_AUTOMATION_SANDBOX_LOST_GRACE
  value: {{ $sandbox.lostGrace | default "2m" | quote }}
- name: FUSION_AUTOMATION_SANDBOX_MAX_LIFETIME
  value: {{ $sandbox.maxLifetime | default "6h" | quote }}
{{- end -}}

{{/* fusion.mcpEnv 把 MCP 地址规则交给控制面。控制面把同一个值交给每个 Run Sandbox。 */}}
{{- define "fusion.mcpEnv" -}}
- name: FUSION_MCP_ALLOW_PLAINTEXT
  value: {{ (ne (toString (dig "allowPlaintext" true (default dict .Values.mcp))) "false") | toString | quote }}
{{- end -}}
