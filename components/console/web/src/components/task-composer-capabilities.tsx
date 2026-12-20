import { ComposerCapabilityChip } from "./composer-capability-chip";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, useRef, useEffect } from "react";
import { Paperclip, Sparkles, Users, Plug } from "lucide-react";
import { listCapabilities, listMarketplaceAssets } from "../lib/http-api";
import type { ComposerSelection } from "../lib/composer-types";
import { AgentConfiguration, type AgentConfigurationReference } from "./agent-configuration";
import { ComposerCapabilities } from "./composer-capabilities";
import { ComposerReferenceChip } from "./composer-reference-chip";
import type { ChatAgentMention } from "./chat-prompt-input";
import { FilePicker } from "./ui/file-upload";
import { useI18n } from "./use-i18n";

export function TaskComposerCapabilities({ workspaceId, value, onChange }: { workspaceId: string; value: ComposerSelection; onChange: (value: Partial<ComposerSelection>) => void }) {
  const { t } = useI18n();
  const trigger = useRef<HTMLButtonElement>(null);
  const client = useQueryClient();
  const [configuration, setConfiguration] = useState<{ agentRef?: AgentConfigurationReference }>();
  const [error, setError] = useState(false);
  const latest = useRef(value); latest.current = value;
  const mounted = useRef(true); useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const skills = useQuery({ queryKey: ["capabilities", workspaceId, "skill"], queryFn: () => listCapabilities({ workspaceId, kind: "skill" }), retry: false });
  const agents = useQuery({ queryKey: ["chat-mention-agents", workspaceId], queryFn: async () => (await Promise.all((["workspace", "public"] as const).map(scope => listMarketplaceAssets({ workspaceId, scope, kind: "agent" })))).flat(), retry: false });
  const mentions: ChatAgentMention[] = (agents.data ?? []).flatMap(agent => {
    const pinned = value.agents?.find(item => item.id === agent.id);
    const release = agent.releases.find(item => item.version === (pinned?.version ?? agent.latestVersion));
    const content = release?.content as { agentKind?: string; description?: string } | undefined;
    return agent.status === "active" && release && content?.agentKind === "fusion_managed_role" ? [{ agentAssetId: agent.id, releaseVersion: release.version, displayName: agent.displayName || agent.name, description: content.description ?? "", scope: agent.scope, visibility: agent.scope }] : [];
  });
  const addFiles = async (files: File[]) => {
    setError(false);
    try { const incoming = await Promise.all(files.map(async file => {
      if (file.size > 64 << 10) throw new Error();
      const bytes = new Uint8Array(await file.arrayBuffer());
      const text = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
      if (text.includes("\0")) throw new Error();
      return { name: file.name, text };
    }));
      if (!mounted.current) return;
      const documents = [...(latest.current.documents ?? []), ...incoming];
      if (documents.length > 8 || documents.reduce((total, document) => total + new TextEncoder().encode(document.text).length, 0) > 128 << 10) throw new Error();
      onChange({ documents });
    } catch { if (mounted.current) setError(true); }
  };
  return <div>
    <ComposerCapabilities workspaceId={workspaceId} skills={skills.data ?? []} agents={mentions}
      selectedSkills={(value.skills ?? []).map(item => ({ capabilityId: item.id, releaseVersion: item.version }))} selectedAgent={mentions.find(item => item.agentAssetId === value.agents?.[0]?.id)}
      mcp={value.mcpSelection} onMCPChange={mcpSelection => onChange({ mcpSelection })}
      onSkill={reference => onChange({ skills: value.skills?.some(item => item.id === reference.capabilityId) ? value.skills.filter(item => item.id !== reference.capabilityId) : [...(value.skills ?? []), { id: reference.capabilityId, version: reference.releaseVersion }] })}
      triggerRef={trigger} onCreateAgent={() => setConfiguration({})}
      onConfigureAgent={value.agents?.[0] ? () => setConfiguration({ agentRef: { assetId: value.agents![0].id, version: value.agents![0].version } }) : undefined}
      onClearAgent={() => onChange({ agents: [] })}
      onAgent={agent => onChange({ agents: [{ id: agent.agentAssetId, version: agent.releaseVersion }] })}
      attach={<FilePicker multiple accept=".txt,.md,.json,.yaml,.yml,.csv,.log,.ts,.tsx,.js,.py,.go" onFiles={files => void addFiles(files)} />} />
    {configuration && <AgentConfiguration fallbackFocusRef={trigger} workspaceId={workspaceId} agentRef={configuration.agentRef} applyLabel={t("agent.configuration.applyTask")} onClose={() => setConfiguration(undefined)} onApply={async (asset, version) => {
      onChange({ agents: [{ id: asset.id, version }] });
      void client.invalidateQueries({ queryKey: ["chat-mention-agents", workspaceId] });
    }} />}
    {error && <p role="alert" className="text-xs text-destructive">{t("chat.composer.documentInvalid")}</p>}
  </div>;
}

export function TaskComposerReferences({ workspaceId, value, onChange }: { workspaceId?: string; value: ComposerSelection; onChange: (value: Partial<ComposerSelection>) => void }) {
  const { t } = useI18n();
  const skills = useQuery({queryKey:["capabilities",workspaceId,"skill"],queryFn:()=>listCapabilities({workspaceId:workspaceId!,kind:"skill"}),enabled:Boolean(workspaceId && value.skills?.length),retry:false});
  return <div className="mb-2 flex flex-wrap gap-1.5">
    {(value.skills ?? []).map(item => <ComposerReferenceChip key={item.id} label={skills.data?.find(row=>row.id===item.id)?.displayName || t("chat.composer.skills")} icon={Sparkles} removeLabel={t("chat.workspaceChatPage.removeReferenceSkill")} onRemove={() => onChange({ skills: value.skills?.filter(row => row.id !== item.id) })} />)}
    {(value.agents ?? []).map(item => <ComposerCapabilityChip key={item.id} id={item.id} kind="agent" onRemove={() => onChange({ agents: value.agents?.filter(row => row.id !== item.id) })} />)}
    {(value.mcpSelection?.artifacts ?? []).map(item => <ComposerCapabilityChip key={item.id} id={item.id} kind="mcp" onRemove={() => onChange({ mcpSelection: { ...value.mcpSelection!, artifacts: value.mcpSelection!.artifacts.filter(row => row.id !== item.id) } })} />)}
    {(value.documents ?? []).map((item, index) => <ComposerReferenceChip key={`${item.name}/${index}`} label={item.name} icon={Paperclip} removeLabel={t("chat.composer.removeDocument")} onRemove={() => onChange({ documents: value.documents?.filter((_row, at) => at !== index) })} />)}
  </div>;
}
