import { useQuery } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useRef, useState, type ComponentProps, type ReactNode, type RefObject } from "react";
import { Plug, Plus, Search, Sparkles, Users } from "lucide-react";
import { listMarketplaceAssets } from "../lib/http-api";
import { getPersonalLogicalEnvironment, previewArtifactEnvironment } from "../lib/environment-config-api";
import { mcpAssetEnvironmentVariables, readMCPAssetContent } from "../lib/mcp-assets-api";
import type { Capability } from "../lib/types";
import type { ComposerSelection } from "../lib/composer-types";
import type { ChatAgentMention, ChatCapabilityCandidate, ChatSkillReference } from "./chat-prompt-input";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
import { Checkbox } from "./ui/checkbox";
import { Badge } from "./ui/badge";
import { SelectionPopover, SelectionPopoverContent, PopoverTrigger } from "./ui/popover";
import { useI18n } from "./use-i18n";

type MCPSelection = NonNullable<ComposerSelection["mcpSelection"]>;
interface Props {
  workspaceId: string;
  ownerId?: string;
  enabled: boolean;
  includeMCP?: boolean;
  allowedMCPIds?: ReadonlySet<string>;
  mcpCatalogLoading?: boolean;
  readOnly?: boolean;
  agents: ChatAgentMention[];
  selectedAgent?: ChatAgentMention;
  mcp?: MCPSelection;
  onMCPChange: (selection: MCPSelection) => void;
  onAgent: (agent: ChatAgentMention) => void;
}
const labels = { workspace: "catalog.marketplacePage.workspace", public: "catalog.marketplacePage.public" } as const;

/** 两个入口共享目录和选择回执；MCP 预检成功后，输入框才能消费 slash token。 */
export function useComposerCapabilities(props: Props) {
  const includeMCP = props.includeMCP !== false;
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [error, setError] = useState<string>();
  const [pending, setPending] = useState<string>();
  const current = useRef(props); current.current = props;
  const mounted = useRef(true);
  const selecting = useRef(false);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const catalog = useQuery({
    queryKey: ["composer-mcp", props.workspaceId, "all", props.ownerId],
    queryFn: async () => {
      const requests = (["workspace", "public"] as const).map(scope => listMarketplaceAssets({ scope, workspaceId: props.workspaceId, kind: "mcp" }));
      const lists = await Promise.all(requests);
      return [...new Map(lists.flatMap(items => items ?? []).map(item => [item.id, item])).values()];
    },
    enabled: includeMCP && props.enabled && open && (!props.allowedMCPIds || props.allowedMCPIds.size > 0), retry: false, staleTime: 30_000,
  });
  const choose = useCallback(async (id: string, version: string, needsPersonalEnvironment: boolean, isCurrent: () => boolean = () => true) => {
    const source = current.current;
    const selection = source.mcp;
    if (source.readOnly || selecting.current) return false;
    if (selection?.artifacts.some(item => item.id === id && item.version === version) && selection.environmentId === "default") return isCurrent();
    selecting.current = true; setPending(id); setError(undefined);
    const currentSelection = () => mounted.current && !current.current.readOnly && current.current.ownerId === source.ownerId
      && current.current.workspaceId === source.workspaceId && current.current.mcp === selection && isCurrent();
    try {
      const environmentId = needsPersonalEnvironment ? (await getPersonalLogicalEnvironment()).id : "default";
      if (!currentSelection()) return false;
      const preview = await previewArtifactEnvironment({ workspaceId: source.workspaceId, environmentId, artifactKind: "mcp", artifactId: id, artifactVersion: version });
      // 草稿或工作区已切换时，晚到的预检不得写入新草稿。
      if (!currentSelection()) return false;
      if (!preview.ready) { setError(t("chat.composer.mcpNotConfigured")); return false; }
      source.onMCPChange({ environmentId: "default", artifacts: [...(selection?.artifacts ?? []).filter(item => item.id !== id), { kind: "mcp", id, version, templateVersion: version }] });
      return true;
    } catch {
      if (currentSelection()) setError(t("chat.composer.mcpNotConfigured"));
      return false;
    } finally {
      selecting.current = false;
      if (mounted.current) setPending(undefined);
    }
  }, [t]);
  const candidates = useMemo<ChatCapabilityCandidate[]>(() => {
    const list: ChatCapabilityCandidate[] = includeMCP ? (catalog.data ?? []).flatMap(item => {
      if (item.status !== "active" || !item.latestVersion) return [];
      if (props.allowedMCPIds && !props.allowedMCPIds.has(item.id)) return [];
      const label = item.displayName || item.name;
      const version = "current";
      const content = readMCPAssetContent(item.releases.find(release => release.version === item.latestVersion)?.content);
      const needsPersonalEnvironment = Boolean(content && mcpAssetEnvironmentVariables(content).length);
      return [{ kind: "mcp", id: `mcp:${item.id}`, label, description: pending === item.id ? t("chat.composer.checkingMCP") : t("connectors.lifecycle.currentDefinition"), scope: t(labels[item.scope]),
        searchText: `MCP ${item.name} ${label} ${t(labels[item.scope])}`, selected: props.mcp?.artifacts.some(row => row.id === item.id),
        disabled: props.readOnly || Boolean(pending), reference: { kind: "mcp", id: item.id, version, label }, onSelect: isCurrent => choose(item.id, version, needsPersonalEnvironment, isCurrent) }];
    }) : [];
    for (const agent of props.agents) list.push({ kind: "agent", id: agent.employeeId ? `employee:${agent.employeeId}` : `agent:${agent.agentAssetId}`, label: agent.displayName, description: agent.restriction || agent.description, scope: agent.scope,
      searchText: `Agent ${agent.displayName} ${agent.description} ${agent.scope}`, selected: agent.employeeId ? props.selectedAgent?.employeeId === agent.employeeId : props.selectedAgent?.agentAssetId === agent.agentAssetId,
      disabled: agent.disabled, onSelect: () => { current.current.onAgent(agent); return true; } });
    return list;
  }, [includeMCP, catalog.data, props.allowedMCPIds, pending, props.readOnly, props.mcp, props.agents, props.selectedAgent, choose, t]);
  const loadingMCP = catalog.isLoading || Boolean(props.mcpCatalogLoading);
  const header = useMemo(() => {
    if (!loadingMCP && !catalog.isError && !error) return null;
    return (
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border-soft bg-surface-subtle px-3 py-1.5 text-2xs">
        {loadingMCP && <p role="status" className="text-muted-foreground">{t("chat.composer.loadingMCP")}</p>}
        {catalog.isError && <Button type="button" variant="ghost" size="xs" onClick={() => void catalog.refetch()}>{t("chat.composer.retryMCP")}</Button>}
        {error && <p role="alert" className="text-destructive">{error}</p>}
      </div>
    );
  }, [t, loadingMCP, catalog.isError, error, catalog.refetch]);
  return { candidates, header, onOpenChange: setOpen };
}

interface MenuProps extends Omit<Props, "enabled"> {
  skills: Capability[];
  selectedSkills: ChatSkillReference[];
  onSkill: (reference: ChatSkillReference) => void;
  attach: ReactNode;
  onClearAgent: () => void;
  onCreateAgent?: () => void;
  onConfigureAgent?: () => void;
  triggerRef?: RefObject<HTMLButtonElement | null>;
}

export function ComposerCapabilities(props: MenuProps | { onOpen: () => void }) {
  return "onOpen" in props ? <CapabilityTrigger onClick={props.onOpen} /> : <CapabilityMenu {...props} />;
}

function CapabilityTrigger(props: ComponentProps<typeof Button>) {
  const { t } = useI18n();
  return <Button type="button" variant="ghost" size="icon" className="size-8 min-h-8 rounded-full" aria-label={t("chat.workspaceChatPage.addContext")} {...props}><Plus className="size-4" /></Button>;
}

function CapabilityMenu(props: MenuProps) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState("");
  const catalog = useComposerCapabilities({ ...props, enabled: open });
  const skills = props.skills.flatMap(skill => {
    const release = skill.releases.find(item => item.version === skill.tags.latest && !item.yankedAt);
    if (!release) return [];
    const label = skill.draft?.displayName || skill.displayName || skill.name;
    const selected = props.selectedSkills.some(item => item.capabilityId === skill.id);
    return [{ kind: "skill" as const, id: `skill:${skill.id}`, label, description: "Skill", scope: t(labels[skill.scope === "workspace_private" ? "workspace" : skill.scope]), searchText: `Skill ${skill.name} ${label}`, selected,
      disabled: !selected && props.selectedSkills.length >= 8,
      onSelect: () => { props.onSkill({ capabilityId: skill.id, releaseVersion: release.version }); return true; } }];
  });
  const candidates = [...skills, ...catalog.candidates].filter(item => item.searchText.toLocaleLowerCase().includes(search.trim().toLocaleLowerCase()));
  const hasFooter = Boolean(props.onConfigureAgent || props.onCreateAgent || props.attach);
  return <SelectionPopover open={open} onOpenChange={next => { setOpen(next); catalog.onOpenChange(next); if (!next) setSearch(""); }}>
    <PopoverTrigger asChild><CapabilityTrigger ref={props.triggerRef} /></PopoverTrigger>
    <SelectionPopoverContent side="top" align="start" className="flex w-[min(24rem,calc(100vw-1.5rem))] flex-col overflow-hidden p-0" aria-label={t("chat.composer.capabilityType")}>
      <div className="flex h-10 shrink-0 items-center gap-2.5 border-b border-border-soft px-3.5 text-muted-foreground">
        <Search className="size-4 shrink-0" aria-hidden="true" />
        <Input
          className="h-full rounded-none border-0 bg-transparent px-0 text-xs shadow-none hover:border-transparent focus:border-transparent focus:shadow-none focus-visible:ring-0"
          value={search}
          onChange={event => setSearch(event.target.value)}
          aria-label={t("chat.composer.searchCapabilities")}
          placeholder={t("chat.composer.searchCapabilities")}
        />
      </div>
      {catalog.header}
      <div className="min-h-0 max-h-60 overflow-y-auto overscroll-contain p-1.5">
        {candidates.map(item => { const isSkill = item.id.startsWith("skill:"); const Icon = isSkill ? Sparkles : item.kind === "mcp" ? Plug : Users; const iconBoxClass = isSkill ? "rounded-md border border-warning/30 bg-warning-soft text-warning" : item.kind === "mcp" ? "rounded-md border border-success/30 bg-success-soft text-success" : "rounded-full border border-info/30 bg-info-soft text-info"; return <label key={item.id} className="flex cursor-pointer items-center gap-2.5 rounded-lg px-2.5 py-2 text-xs transition-colors hover:bg-surface-hover">
          <Checkbox checked={Boolean(item.selected)} disabled={item.disabled} onCheckedChange={checked => { if (item.kind === "agent" && checked !== true) { props.onClearAgent(); return; } if (item.kind === "mcp" && item.selected && props.mcp) props.onMCPChange({ ...props.mcp, environmentId: "default", artifacts: props.mcp.artifacts.filter(row => `mcp:${row.id}` !== item.id) }); else void item.onSelect(); }} />
          <span className={`flex size-6 shrink-0 items-center justify-center ${iconBoxClass}`}><Icon className="size-3.5" /></span><span className="min-w-0 flex-1 truncate">{item.label}</span><Badge tone="muted" className="shrink-0 text-3xs font-normal">{item.scope}</Badge>
        </label>; })}
        {!candidates.length && <p role="status" className="px-2.5 py-5 text-center text-xs text-muted-foreground">{t("chat.composer.emptyCapabilities")}</p>}
      </div>
      {hasFooter && <div className="grid gap-0.5 border-t border-border-soft p-1.5">{props.onConfigureAgent && <Button type="button" variant="ghost" size="sm" className="h-8 min-h-8 w-full justify-start gap-2.5 rounded-lg px-2.5 text-xs font-normal" onClick={() => { setOpen(false); props.onConfigureAgent?.(); }}>{t("automation.hub.configure")}</Button>}
        {props.onCreateAgent && <Button type="button" variant="ghost" size="sm" className="h-8 min-h-8 w-full justify-start gap-2.5 rounded-lg px-2.5 text-xs font-normal" onClick={() => { setOpen(false); props.onCreateAgent?.(); }}>{t("automation.hub.create")}</Button>}
      {props.attach}</div>}
    </SelectionPopoverContent>
  </SelectionPopover>;
}
