import { currentTemplateDefinition } from "../lib/template-definition";
import { useI18n } from "../components/use-i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { useRef, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { useParams } from "react-router-dom";
import { parseDocument } from "yaml";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../components/ui/disclosure";
import { FileUpload } from "../components/ui/file-upload";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { Textarea } from "../components/ui/textarea";
import { canManageWorkspaceResource } from "../lib/access";
import { createMarketplaceAssetDraft } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { marketplaceDefinitionMaxBytes, readMarketplaceDefinitionURL } from "../lib/marketplace-definition-source";
import { createRequestId } from "../lib/request-id";
import type { MarketplaceAsset, MarketplaceVisibility } from "../lib/types";

type TemplateKind = "flow" | "worknode";
type TemplateDefinition = { apiVersion: string; kind: string; metadata: Record<string, unknown> & { name: string }; spec: Record<string, unknown> };
type DraftFields = { name: string | undefined; displayName: string; description: string };
const emptyFields: DraftFields = { name: undefined, displayName: "", description: "" };
const validName = (name: string) => /^[a-z][a-z0-9-]{0,62}$/.test(name);

/** 读取定义来源只生成本地预览，明确确认后才提交市场草稿。 */
export function MarketplaceTemplateCreate({ kind, scope, onClose, onCreated }: { kind: TemplateKind; scope: MarketplaceVisibility; onClose: () => void; onCreated: (asset: MarketplaceAsset) => void }) {
  const { t, formatError } = useI18n();
  const { workspaceId = "" } = useParams();
  const identity = useCurrentIdentity();
  const title = kind === "flow" ? "Flow Template" : "WorkNode";
  const allowedScopes = canManageWorkspaceResource(identity.data, workspaceId) ? [{ value: "workspace", label: t("template.lifecycle.workspace") }, { value: "public", label: t("template.lifecycle.public") }] : [];
  const [selectedScope, setScope] = useState<MarketplaceVisibility>(scope === "public" ? "public" : "workspace");
  const [fields, setFields] = useState<DraftFields>(emptyFields);
  const [definition, setDefinition] = useState<TemplateDefinition>();
  const [source, setSource] = useState("");
  const [url, setURL] = useState("");
  const [reading, setReading] = useState(false);
  const [error, setError] = useState<unknown>("");
  const defaultName = useRef(`${kind}-${createRequestId().slice(0, 8)}`);
  const requestKey = useRef(createRequestId());
  const busy = useRef(false);
  const name = fields.name ?? (slug(fields.displayName) || defaultName.current);
  const mutation = useMutation({
    mutationFn: () => {
      if (!definition) throw new LocalizedError("catalog.marketplaceTemplateCreate.loadADefinitionUrlOrSelectAYamlJson");
      // 保留来源中的节点、能力与绑定，仅替换用户明确编辑的展示字段。
      const content = {
        ...definition,
        spec: { ...definition.spec, title: fields.displayName.trim(), description: fields.description.trim() },
      };
      return createMarketplaceAssetDraft({ kind, name, displayName: fields.displayName.trim(), scope: selectedScope, workspaceId, content: currentTemplateDefinition(content), idempotencyKey: requestKey.current });
    },
    onSuccess: onCreated,
    onError: (reason) => setError(reason),
    onSettled: () => { busy.current = false; },
  });
  const pending = reading || mutation.isPending;
  function updateFields(patch: Partial<DraftFields>) {
    setFields((previous) => ({ ...previous, ...patch }));
    requestKey.current = createRequestId(); setError("");
  }
  async function readSource(label: string, read: () => Promise<string>) {
    if (busy.current) return;
    busy.current = true; setReading(true); setDefinition(undefined); setSource(""); setError("");
    try {
      const next = parseDefinition(await read(), kind);
      setDefinition(next); setSource(label);
      setFields({ name: next.metadata.name, displayName: typeof next.spec.title === "string" ? next.spec.title : next.metadata.name, description: typeof next.spec.description === "string" ? next.spec.description : "" });
      requestKey.current = createRequestId();
    } catch (reason) { setError(reason); }
    finally { busy.current = false; setReading(false); }
  }
  function submit() {
    if (busy.current) return;
    if (!allowedScopes.some((option) => option.value === selectedScope)) { setError(new LocalizedError("catalog.marketplaceTemplateCreate.youDoNotHavePermissionToCreateDraftsIn")); return; }
    if (!definition) { setError(new LocalizedError("catalog.marketplaceTemplateCreate.loadADefinitionUrlOrSelectAYamlJson")); return; }
    if (!validName(name) || !fields.displayName.trim()) { setError(new LocalizedError("catalog.marketplaceTemplateCreate.enterAResourceNamePurposeAndValidId")); return; }
    busy.current = true; setError(""); mutation.mutate();
  }
  return <Dialog open title={t("catalog.marketplaceTemplateCreate.importExistingDefinition")} busy={pending} closeDisabled={pending} onClose={onClose} footer={<><Button type="button" variant="ghost" disabled={pending} onClick={onClose}>{t("catalog.marketplaceTemplateCreate.cancel")}</Button><Button type="submit" form="template-create-form" disabled={pending}>{pending ? reading ? t("catalog.marketplaceTemplateCreate.loading") : t("catalog.marketplaceTemplateCreate.saving") : t("template.lifecycle.import")}</Button></>}>
    <form id="template-create-form" className="space-y-5" onSubmit={(event) => { event.preventDefault(); submit(); }}>
      <div className="space-y-4">
        <p className="text-xs leading-6 text-muted-foreground">{kind === "flow" ? t("catalog.marketplaceTemplateCreate.useFusionFlowDefinitionsPreservingWorknodeReferencesAndInput") : t("catalog.marketplaceTemplateCreate.useFusionWorknodeDefinitionsWithExecutionInstructionsCapabilitiesInputs")}</p>
        <label className="grid gap-2 text-xs">{title} {t("catalog.marketplaceTemplateCreate.definitionUrl")}<Input aria-label={t("catalog.marketplaceTemplateCreate.importSourceUrl")} disabled={pending} value={url} onChange={(event) => { setURL(event.target.value); setDefinition(undefined); setSource(""); setError(""); }} placeholder={`https://example.com/${kind === "flow" ? "review-flow" : "code-review-node"}.yaml`} /></label>
        <Button type="button" variant="outline" size="sm" disabled={pending || !url.trim()} onClick={() => void readSource(url.trim(), () => readMarketplaceDefinitionURL(url))}>{t("catalog.marketplaceTemplateCreate.loadDefinition")}</Button>
        <DisclosureRoot><DisclosureTrigger asChild><Button type="button" variant="ghost" size="sm">{t("catalog.marketplaceTemplateCreate.orImportALocalFile")}</Button></DisclosureTrigger><DisclosureContent className="mt-2"><FileUpload ariaLabel={t("catalog.marketplaceTemplateCreate.templateFile")} title={t("catalog.marketplaceTemplateCreate.orSelectAYamlJsonFile")} description={t("catalog.marketplaceTemplateCreate.checkTheDraftInformationAfterLoadingThenConfirmImport")} accept=".yaml,.yml,.json" disabled={pending} onFiles={(files) => { const file = files?.[0]; if (file) void readSource(file.name, async () => { if (file.size > marketplaceDefinitionMaxBytes) throw new LocalizedError("catalog.marketplaceTemplateCreate.definitionFilesMustNotExceed2Mb"); return file.text(); }); }} /></DisclosureContent></DisclosureRoot>
        {definition && <p role="status" className="break-all text-xs text-muted-foreground">{t("catalog.sentences.marketplace_template_create.loaded61", { value0: source, value1: definition.metadata.name })}</p>}
        <p className="text-xs leading-5 text-muted-foreground">{t("catalog.marketplaceTemplateCreate.theUrlMustAllowCrossOriginBrowserAccessIf")}</p>
      </div>
      <label className="grid gap-2 text-xs">{t("catalog.marketplaceTemplateCreate.resourceName")}<Input aria-label={t("catalog.marketplaceTemplateCreate.resourceName")} value={fields.displayName} disabled={pending} onChange={(event) => updateFields({ displayName: event.target.value })} placeholder={t("catalog.marketplaceTemplateCreate.enterName")} /></label>
      <label className="grid gap-2 text-xs">{t("catalog.marketplaceTemplateCreate.purpose")}<Textarea aria-label={t("catalog.marketplaceTemplateCreate.purpose")} value={fields.description} disabled={pending} onChange={(event) => updateFields({ description: event.target.value })} rows={3} /></label>
      <div className="space-y-2"><p className="text-xs">{t("template.lifecycle.scope")}</p><SelectControl ariaLabel={t("catalog.marketplaceTemplateCreate.templateScope")} placeholder={t("catalog.marketplaceTemplateCreate.selectScope")} value={selectedScope} options={allowedScopes} disabled={pending} onChange={(value) => { setScope(value as MarketplaceVisibility); requestKey.current = createRequestId(); }} /></div>
      <DisclosureRoot><DisclosureTrigger asChild><Button type="button" variant="ghost" size="sm">{t("catalog.marketplaceTemplateCreate.resourceId")}</Button></DisclosureTrigger><DisclosureContent className="mt-2"><label className="grid gap-2 text-xs">{t("catalog.marketplaceTemplateCreate.resourceId")}<Input aria-label={t("catalog.marketplaceTemplateCreate.resourceId")} value={name} disabled onChange={(event) => updateFields({ name: event.target.value })} placeholder="release-check" /><span className="text-muted-foreground">{t("catalog.marketplaceTemplateCreate.usedToReferenceTheResourceAndCannotChangeAfter")}</span></label></DisclosureContent></DisclosureRoot>
      {Boolean(error) && <p role="alert" className="rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-xs">{formatError(error)}</p>}
    </form>
  </Dialog>;
}

function slug(value: string) { return value.trim().toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "").slice(0, 63); }
function parseDefinition(source: string, kind: TemplateKind): TemplateDefinition {
  const doc = parseDocument(source);
  if (doc.errors.length) throw new LocalizedError("catalog.marketplaceTemplateCreate.theFileIsNotAValidYamlJsonDefinition");
  const value = doc.toJS();
  if (!value || value.apiVersion !== "fusion.io/v1alpha1" || value.kind !== (kind === "flow" ? "Flow" : "WorkNode") || !value.spec || typeof value.spec !== "object" || Array.isArray(value.spec) || typeof value.metadata?.name !== "string" || !validName(value.metadata.name)) throw new LocalizedError("catalog.marketplaceTemplateCreate.incorrectResourceTypeOrIdImportTheMatchingDefinition", { value0: kind === "flow" ? "Flow" : "WorkNode" });
  return value;
}
