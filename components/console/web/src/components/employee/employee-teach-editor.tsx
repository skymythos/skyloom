import { useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BookOpen, KeyRound, Plus, X } from "lucide-react";
import { Link, useLocation, useParams } from "react-router-dom";
import { useI18n } from "../use-i18n";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { Input } from "../ui/input";
import { SaveButton } from "../ui/save-button";
import { CapabilityPicker } from "../capabilities/capability-picker";
import { SelectControl } from "../ui/select";
import { Textarea } from "../ui/textarea";
import { ModelIcon } from "../model-icon";
import { PageFormField, PageFormGrid, PageSection } from "../product/page";
import { useCurrentIdentity } from "../../lib/auth-api";
import {
  createPlatformSkillDraft,
  listAccessibleKnowledgeBases,
  listCapabilities,
  listManagedRoleModels,
  saveSkillDraft,
  saveSkillDraftFile,
} from "../../lib/http-api";
import type { ModelRef } from "../../lib/types";
import { useAgentCapabilityCatalog } from "../../pages/agent-capability-data";
import { referenceFor, type FusionManagedCapabilityRef } from "../../pages/fusion-managed-role";

export interface EmployeeTeachValue {
  name: string;
  responsibility: string;
  instructions: string;
  capabilities: FusionManagedCapabilityRef[];
  knowledgeBaseIds?: string[];
  model?: ModelRef;
}

const modelKey = (model?: ModelRef) => (model ? JSON.stringify([model.gatewayId, model.model]) : "");
const SLUG_RE = /^[a-z][a-z0-9-]{0,62}$/;
const SECRET_KEY_RE = /^[A-Z_][A-Z0-9_]{0,127}$/;

export function teachCapabilities(
  refs: Array<{
    kind: string;
    name: string;
    version: string;
    digest: string;
    assetId?: string;
    credentialMode?: "workspace" | "obo" | "bot";
  }>,
): FusionManagedCapabilityRef[] {
  return refs.flatMap((ref) =>
    ref.kind === "skill" || ref.kind === "mcp"
      ? [
          {
            ...ref,
            kind: ref.kind,
            ...(ref.credentialMode ? { credentialMode: ref.credentialMode } : {}),
          },
        ]
      : [],
  );
}

export function EmployeeTeachEditor({
  value,
  onChange,
  workspaceId,
  showIdentity = true,
  showModelGateway = false,
  readOnly = false,
  disabled = false,
  skillsReadOnly = readOnly,
  stretchPrompt = false,
  onOpenMcpTab,
  renderSections,
  footer,
}: {
  value: EmployeeTeachValue;
  onChange: (patch: Partial<EmployeeTeachValue>) => void;
  workspaceId: string;
  showIdentity?: boolean;
  showModelGateway?: boolean;
  readOnly?: boolean;
  disabled?: boolean;
  skillsReadOnly?: boolean;
  stretchPrompt?: boolean;
  onOpenMcpTab?: () => void;
  renderSections?: (fields: { prompt: ReactNode; model: ReactNode; skills: ReactNode }) => ReactNode;
  footer?: ReactNode;
}) {
  const { t } = useI18n();
  const [skillDialogOpen, setSkillDialogOpen] = useState(false);
  const models = useQuery({
    queryKey: ["managed-role-default-models", workspaceId],
    queryFn: () => listManagedRoleModels(workspaceId),
    enabled: Boolean(workspaceId),
    retry: false,
  });
  const catalog = useAgentCapabilityCatalog(workspaceId);
  const knowledgeBases = useQuery({
    queryKey: ["employee-accessible-knowledge", workspaceId],
    queryFn: () => (typeof listAccessibleKnowledgeBases === "function" ? listAccessibleKnowledgeBases(workspaceId) : Promise.resolve([])),
    enabled: Boolean(workspaceId),
    retry: false,
  });
  const modelOptions = (models.data?.models ?? []).map((item) => ({
    value: modelKey(item.modelRef),
    label: showModelGateway ? `${item.displayName} · ${item.modelRef.gatewayId}` : item.displayName,
    icon: <ModelIcon modelId={item.modelId} iconBrand={item.iconBrand} />,
  }));
  const { workspaceId: routeWorkspaceId = workspaceId } = useParams();
  const location = useLocation();
  const returnTo = `${location.pathname}${location.search}`;

  const selectedKnowledgeIds = value.knowledgeBaseIds ?? [];
  const availableKnowledgeOptions = (knowledgeBases.data ?? [])
    .filter((kb) => !selectedKnowledgeIds.includes(kb.id))
    .map((kb) => ({ value: kb.id, label: kb.name }));

  const mountedSkillSecrets = [
    ...new Set(
      value.capabilities
        .filter((ref) => ref.kind === "skill")
        .flatMap((ref) => (catalog.data ?? []).find((opt) => opt.kind === "skill" && opt.name === ref.name)?.requiredSecrets ?? []),
    ),
  ];

  const prompt = (
    <PageFormField
      label={t("employee.platform.editor.prompt")}
      htmlFor="employee-teach-prompt"
      className={stretchPrompt ? "flex min-h-64 flex-1 flex-col" : undefined}
    >
      <Textarea
        id="employee-teach-prompt"
        rows={12}
        className={stretchPrompt ? "h-auto min-h-0 flex-1 resize-none" : "h-auto"}
        disabled={readOnly || disabled}
        value={value.instructions}
        placeholder={t("employee.platform.editor.promptPlaceholder")}
        onChange={(event) => onChange({ instructions: event.target.value })}
      />
    </PageFormField>
  );

  const knowledge = (
    <PageSection variant="plain" title={t("employee.platform.editor.knowledge")}>
      <div className="grid gap-2.5">
        {!readOnly && availableKnowledgeOptions.length > 0 && (
          <SelectControl
            ariaLabel={t("employee.platform.editor.knowledge")}
            placeholder={t("employee.platform.editor.knowledgePlaceholder")}
            value=""
            options={availableKnowledgeOptions}
            disabled={disabled}
            triggerClassName="max-w-sm"
            onChange={(kbId) => {
              if (kbId && !selectedKnowledgeIds.includes(kbId)) {
                onChange({ knowledgeBaseIds: [...selectedKnowledgeIds, kbId] });
              }
            }}
          />
        )}
        {selectedKnowledgeIds.length > 0 ? (
          <div className="flex flex-wrap gap-2">
            {selectedKnowledgeIds.map((kbId) => {
              const kb = (knowledgeBases.data ?? []).find((item) => item.id === kbId);
              return (
                <Badge key={kbId} tone="muted" className="gap-1.5 py-1">
                  <BookOpen className="size-3" aria-hidden="true" />
                  <span>{kb?.name ?? kbId}</span>
                  {!readOnly && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="xs"
                      aria-label={`${t("employee.platform.editor.knowledgeRemove")} ${kb?.name ?? kbId}`}
                      className="size-4 p-0"
                      disabled={disabled}
                      onClick={() => onChange({ knowledgeBaseIds: selectedKnowledgeIds.filter((id) => id !== kbId) })}
                    >
                      <X className="size-3" aria-hidden="true" />
                    </Button>
                  )}
                </Badge>
              );
            })}
          </div>
        ) : (
          <p className="text-xs text-muted-foreground">{t("employee.platform.editor.knowledgeEmpty")}</p>
        )}
      </div>
    </PageSection>
  );

  const skills = (
    <PageSection
      variant="plain"
      title={t("employee.platform.editor.skills")}
      actions={
        <div className="flex flex-wrap items-center gap-2">
          {!skillsReadOnly && (
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={disabled}
              onClick={() => setSkillDialogOpen(true)}
            >
              <Plus aria-hidden="true" />
              {t("employee.platform.editor.newTeamSkill")}
            </Button>
          )}
          <Button variant="ghost" size="sm" asChild>
            <Link to={`/w/${encodeURIComponent(routeWorkspaceId)}/marketplace?type=skill&returnTo=${encodeURIComponent(returnTo)}`}>
              {t("employee.platform.editor.writeSkill")}
            </Link>
          </Button>
        </div>
      }
    >
      <div className="grid gap-2.5">
        <CapabilityPicker
          kinds={["skill"]}
          value={value.capabilities}
          options={catalog.data ?? []}
          loading={catalog.isPending}
          failed={catalog.isError}
          onRetry={() => void catalog.refetch()}
          disabled={skillsReadOnly || disabled}
          onChange={(capabilities) => onChange({ capabilities })}
        />
        {mountedSkillSecrets.length > 0 && onOpenMcpTab && (
          <div>
            <Button type="button" variant="outline" size="xs" className="gap-1.5" onClick={onOpenMcpTab}>
              <KeyRound className="size-3" aria-hidden="true" />
              {t("employee.platform.editor.skillSecretsJump", { keys: mountedSkillSecrets.join(", ") })}
            </Button>
          </div>
        )}
      </div>
    </PageSection>
  );

  const model = (
    <PageSection variant="plain" title={t("employee.platform.editor.model")}>
      <SelectControl
        ariaLabel={t("employee.platform.editor.model")}
        placeholder={t("employee.platform.editor.modelPlaceholder")}
        value={modelKey(value.model)}
        options={modelOptions}
        disabled={readOnly || disabled || models.isPending || !modelOptions.length}
        triggerClassName="w-full"
        onChange={(next) =>
          onChange({ model: models.data?.models.find((item) => modelKey(item.modelRef) === next)?.modelRef })
        }
      />
      {models.isPending && <p role="status" className="mt-2 text-xs text-muted-foreground">{t("employee.platform.editor.modelsLoading")}</p>}
      {models.isError && (
        <div className="mt-2 flex items-center gap-2">
          <p role="alert" className="text-xs text-destructive">{t("employee.platform.editor.modelsFailed")}</p>
          <Button variant="ghost" size="sm" onClick={() => void models.refetch()}>{t("employee.platform.editor.retry")}</Button>
        </div>
      )}
    </PageSection>
  );

  return (
    <div className={stretchPrompt ? "flex h-full min-h-full flex-col gap-6 [&>*]:shrink-0" : "grid gap-6"} data-slot="employee-teach-editor">
      {showIdentity && (
        <PageFormGrid>
          <PageFormField label={t("employee.platform.editor.name")} htmlFor="employee-teach-name">
            <Input
              id="employee-teach-name"
              disabled={readOnly || disabled}
              value={value.name}
              placeholder={t("employee.platform.editor.namePlaceholder")}
              onChange={(event) => onChange({ name: event.target.value })}
            />
          </PageFormField>
          <PageFormField label={t("employee.platform.editor.responsibility")} htmlFor="employee-teach-responsibility">
            <Input
              id="employee-teach-responsibility"
              disabled={readOnly || disabled}
              value={value.responsibility}
              placeholder={t("employee.platform.editor.responsibilityPlaceholder")}
              onChange={(event) => onChange({ responsibility: event.target.value })}
            />
          </PageFormField>
        </PageFormGrid>
      )}
      {renderSections ? renderSections({ prompt, model, skills }) : <>{prompt}{model}{knowledge}{skills}</>}
      {footer}
      {skillDialogOpen && (
        <QuickCreateTeamSkillDialog
          workspaceId={routeWorkspaceId}
          onClose={() => setSkillDialogOpen(false)}
          onCreated={(ref) => {
            setSkillDialogOpen(false);
            if (!value.capabilities.some((item) => item.kind === "skill" && item.name === ref.name)) {
              onChange({ capabilities: [...value.capabilities, ref] });
            }
          }}
        />
      )}
    </div>
  );
}

function QuickCreateTeamSkillDialog({
  workspaceId,
  onClose,
  onCreated,
}: {
  workspaceId: string;
  onClose: () => void;
  onCreated: (ref: FusionManagedCapabilityRef) => void;
}) {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  const queryClient = useQueryClient();
  const [displayName, setDisplayName] = useState("");
  const [slug, setSlug] = useState("");
  const [slugEdited, setSlugEdited] = useState(false);
  const [instructions, setInstructions] = useState("");
  const [secretsRaw, setSecretsRaw] = useState("");

  const parsedSecrets = secretsRaw
    .split(",")
    .map((s) => s.trim().toUpperCase())
    .filter(Boolean);
  const validSecrets = parsedSecrets.every((s) => SECRET_KEY_RE.test(s));
  const valid = Boolean(displayName.trim() && SLUG_RE.test(slug.trim()) && instructions.trim() && validSecrets);

  const create = useMutation({
    mutationFn: async () => {
      const name = slug.trim();
      const title = displayName.trim();
      const owner = identity.data?.displayName || identity.data?.userId || "Workspace";
      const created = await createPlatformSkillDraft({
        workspaceId,
        scope: "workspace_private",
        name,
        displayName: title,
        owner,
      });
      const frontmatterLines = [
        "---",
        `name: ${name}`,
        `description: ${JSON.stringify(title)}`,
        ...(parsedSecrets.length ? [`requiredSecrets: [${parsedSecrets.join(", ")}]`] : []),
        "---",
        "",
        `# ${title}`,
        "",
        instructions.trim(),
        "",
      ];
      const mdBytes = btoa(unescape(encodeURIComponent(frontmatterLines.join("\n"))));
      const withFile = await saveSkillDraftFile({
        workspaceId,
        capabilityId: created.capabilityId,
        path: "SKILL.md",
        dataBase64: mdBytes,
        expectedRevision: created.revision,
      });
      await saveSkillDraft({
        workspaceId,
        capabilityId: created.capabilityId,
        expectedRevision: withFile.revision,
        scope: "workspace_private",
        displayName: title,
      });
      await queryClient.invalidateQueries({ queryKey: ["agent-capability-catalog", workspaceId] });
      const caps = typeof listCapabilities === "function" ? await listCapabilities({ workspaceId, kind: "skill" }) : [];
      const match = caps.find((item) => item.name === name);
      const release = match?.releases.find((r) => r.version === match.tags.latest) ?? match?.releases[0];
      if (match && release) {
        return referenceFor(match, release);
      }
      return null;
    },
    onSuccess: (ref) => {
      if (ref) onCreated(ref);
      else onClose();
    },
  });

  return (
    <Dialog
      open
      title={t("employee.platform.editor.newTeamSkillTitle")}
      onClose={onClose}
      busy={create.isPending}
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose}>
            {t("employee.platform.copy.cancel")}
          </Button>
          <SaveButton type="button" pending={create.isPending} disabled={!valid} onClick={() => create.mutate()}>
            {t("employee.platform.editor.newTeamSkillSubmit")}
          </SaveButton>
        </>
      }
    >
      <div className="grid gap-4">
        <PageFormField label={t("employee.platform.editor.newTeamSkillName")} htmlFor="quick-skill-title">
          <Input
            id="quick-skill-title"
            value={displayName}
            placeholder={t("employee.platform.editor.newTeamSkillNamePlaceholder")}
            onChange={(e) => {
              const nextTitle = e.target.value;
              setDisplayName(nextTitle);
              if (!slugEdited) {
                const auto = nextTitle
                  .toLowerCase()
                  .replace(/[^a-z0-9]+/g, "-")
                  .replace(/^-+|-+$/g, "");
                setSlug(auto ? (/^[a-z]/.test(auto) ? auto : `skill-${auto}`).slice(0, 63) : "");
              }
            }}
          />
        </PageFormField>
        <PageFormField label={t("employee.platform.editor.newTeamSkillSlug")} htmlFor="quick-skill-slug">
          <Input
            id="quick-skill-slug"
            value={slug}
            placeholder="reconcile-bills"
            onChange={(e) => {
              setSlugEdited(true);
              setSlug(e.target.value.toLowerCase());
            }}
          />
        </PageFormField>
        <PageFormField label={t("employee.platform.editor.newTeamSkillPrompt")} htmlFor="quick-skill-md">
          <Textarea
            id="quick-skill-md"
            rows={5}
            value={instructions}
            placeholder={t("employee.platform.editor.newTeamSkillPromptPlaceholder")}
            onChange={(e) => setInstructions(e.target.value)}
          />
        </PageFormField>
        <PageFormField label={t("employee.platform.editor.newTeamSkillSecrets")} htmlFor="quick-skill-secrets">
          <Input
            id="quick-skill-secrets"
            value={secretsRaw}
            placeholder={t("employee.platform.editor.newTeamSkillSecretsPlaceholder")}
            onChange={(e) => setSecretsRaw(e.target.value.toUpperCase())}
          />
        </PageFormField>
        {create.isError && (
          <p role="alert" className="text-xs text-destructive">
            {t("employee.platform.editor.newTeamSkillFailed")}
          </p>
        )}
      </div>
    </Dialog>
  );
}
