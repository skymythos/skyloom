import contractSpecURL from "../../docs/llm-gateway-key-management.openapi.yaml?url";
import { lazy, Suspense, useEffect, useId, useRef, useState } from "react";
import { PageDisclosureSection, PageFormField, PageFormGrid } from "../components/product/page";
import { Dialog } from "../components/ui/dialog";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { Switch } from "../components/ui/switch";
import { useI18n } from "../components/use-i18n";
import { getKeyManagement, saveKeyManagement, verifyKeyManagement, type KeyManagementInput, type KeyManagementProvider, type KeyManagementStatus } from "../lib/llm-gateway-key-management-api";

const GatewayKeyContract = lazy(() => import("./llm-gateway-key-contract"));

type Draft = { enabled: boolean; provider: KeyManagementProvider; baseUrl: string; scope: string; memberId: string; userId: string; quota: string; token: string };
const providers: KeyManagementProvider[] = ["apigo", "openrouter", "llmgateway", "new-api", "one-api", "custom"];
const managementDefaults: Partial<Record<KeyManagementProvider, string>> = {
  apigo: "https://openapi.apigo.ai",
  openrouter: "https://openrouter.ai/api/v1",
  llmgateway: "https://internal.llmgateway.io",
};
const defaultURL = (provider: KeyManagementProvider) => managementDefaults[provider] ?? "";
const initialDraft = (provider: KeyManagementProvider): Draft => ({ enabled: false, provider, baseUrl: defaultURL(provider), scope: "", memberId: "", userId: "", quota: "", token: "" });
const fromStatus = (status: KeyManagementStatus, provider: KeyManagementProvider): Draft => ({ enabled: status.enabled, provider: status.provider ?? provider, baseUrl: status.baseUrl ?? defaultURL(provider), scope: status.scope ?? "", memberId: status.memberId ?? "", userId: status.userId ?? "", quota: status.quota?.toString() ?? "", token: "" });

/** 提供可嵌入草稿；保存后保留服务端 revision，以便外层部分失败时重试。 */
export function useLLMGatewayKeySettings({ gatewayId, catalogType, existing, ownerId }: { gatewayId: string; catalogType?: string; existing: boolean; ownerId: string }) {
  const { t } = useI18n();
  const provider = gatewayId !== "managed-maas" && providers.includes(catalogType as KeyManagementProvider) ? catalogType as KeyManagementProvider : undefined;
  const [draft, setDraft] = useState<Draft>(() => initialDraft(provider ?? "custom"));
  const [baseline, setBaseline] = useState<Draft>(() => initialDraft(provider ?? "custom"));
  const [status, setStatus] = useState<KeyManagementStatus>();
  const [loading, setLoading] = useState(existing);
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [contractOpen, setContractOpen] = useState(false);
  const id = useId();
  const loadedIdentity = useRef<{ identity: string; existing: boolean } | undefined>(undefined);
  useEffect(() => {
    const identity = `${ownerId}:${gatewayId}:${provider}`;
    const previous = loadedIdentity.current;
    loadedIdentity.current = { identity, existing };
    // 新建网关已保存后，仍保留管理配置草稿，供部分失败重试。
    if (previous?.identity === identity && !previous.existing && existing) return;
    let cancelled = false;
    const controller = new AbortController();
    const empty = initialDraft(provider ?? "custom");
    setDraft(empty); setBaseline(empty); setStatus(undefined); setError("");
    if (!existing || !provider) { setLoading(false); return () => controller.abort(); }
    setLoading(true);
    getKeyManagement(gatewayId, controller.signal).then(value => {
      if (cancelled) return;
      const next = fromStatus(value, provider); setStatus(value); setDraft(next); setBaseline(next); setLoading(false);
    }).catch(() => { if (!cancelled) { setError(t("llmGatewayKeyManagement.loadFailed")); setLoading(false); } });
    return () => { cancelled = true; controller.abort(); };
  }, [gatewayId, existing, provider, ownerId, attempt]);
  const dirty = JSON.stringify(draft) !== JSON.stringify(baseline);
  const memberId = draft.memberId.trim();
  const memberChanged = memberId !== baseline.memberId.trim();
  const targetChanged = draft.provider !== baseline.provider || draft.baseUrl.trim() !== baseline.baseUrl.trim()
    || draft.scope.trim() !== baseline.scope.trim() || draft.userId.trim() !== baseline.userId.trim() || memberChanged;
  const quotaValid = !["new-api", "one-api"].includes(draft.provider) || /^[1-9]\d*$/.test(draft.quota) && Number.isSafeInteger(Number(draft.quota));
  let urlValid = false;
  try { const u = new URL(draft.baseUrl); urlValid = u.protocol === "https:" || u.protocol === "http:" && ["localhost", "127.0.0.1", "[::1]"].includes(u.hostname); } catch { /* 无效地址 */ }
  const scopeRequired = draft.provider === "llmgateway" || draft.provider === "apigo";
  const valid = !loading && !error && (!draft.enabled || urlValid && quotaValid && (!scopeRequired || !!draft.scope.trim()) && (!!draft.token.trim() || !!status?.configured && !targetChanged));
  const input = (idValue: string): KeyManagementInput => ({ gatewayId: idValue, enabled: draft.enabled, provider: draft.provider, baseUrl: draft.baseUrl.trim(), scope: draft.scope.trim() || undefined, memberId: draft.provider === "apigo" && memberId ? memberId : undefined, userId: draft.userId.trim() || undefined, quota: draft.quota ? Number(draft.quota) : undefined, token: draft.token.trim() || undefined, expectedRevision: status?.revision ?? 0 });
  async function verify() {
    if (!draft.enabled) return;
    if (!valid) throw new Error(t("llmGatewayKeyManagement.incomplete"));
    await verifyKeyManagement(input(gatewayId));
  }
  async function save(idValue: string) {
    if (!dirty) return;
    if (!valid) throw new Error(t("llmGatewayKeyManagement.incomplete"));
    const result = await saveKeyManagement(input(idValue));
    const next = fromStatus(result, draft.provider); setStatus(result); setDraft(next); setBaseline(next);
  }
  const set = (change: Partial<Draft>) => setDraft(value => ({ ...value, ...change }));
  const summary = !draft.enabled ? "llmGatewayKeyManagement.off" : valid ? "llmGatewayKeyManagement.on" : "llmGatewayKeyManagement.incompleteStatus";
  const fields = <div className="grid gap-4">
    <p className="text-xs leading-relaxed text-muted-foreground">{t("llmGatewayKeyManagement.purposeHint")}</p>
    <div className="flex items-center gap-3"><Switch id={`${id}-enabled`} checked={draft.enabled} onCheckedChange={enabled => set({ enabled })} /><label htmlFor={`${id}-enabled`}>{t("llmGatewayKeyManagement.enabled")}</label></div>
    {status && <p className="text-xs text-muted-foreground">{t("llmGatewayKeyManagement.counts", { ready: status.ready, pending: status.pending, failed: status.failed })}</p>}
    {draft.enabled && <PageFormGrid>
      <PageFormField htmlFor={`${id}-base`} label={t("llmGatewayKeyManagement.baseUrl")} hint={draft.provider === "apigo" ? t("llmGatewayKeyManagement.apigoBaseUrlHint") : undefined}><Input id={`${id}-base`} type="url" value={draft.baseUrl} onChange={event => set({ baseUrl: event.target.value })} required /></PageFormField>
      {draft.provider === "apigo" && <>
        <PageFormField
          htmlFor={`${id}-scope`}
          label={t("llmGatewayKeyManagement.workspaceId")}
          hint={<span id={`${id}-workspace-guide`}>{t("llmGatewayKeyManagement.apigoWorkspaceIdHint")}</span>}
        >
          <Input id={`${id}-scope`} aria-describedby={`${id}-workspace-guide`} value={draft.scope} onChange={event => set({ scope: event.target.value })} required />
        </PageFormField>
        <PageFormField
          htmlFor={`${id}-member`}
          label={t("llmGatewayKeyManagement.memberId")}
          hint={<div id={`${id}-member-guide`} className="space-y-1">
            <p>{t("llmGatewayKeyManagement.apigoMemberIdHint")}</p>
            <p>{t("llmGatewayKeyManagement.apigoMemberAssignmentHint")}</p>
          </div>}
        >
          <Input id={`${id}-member`} name="memberId" aria-describedby={`${id}-member-guide`} autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false} value={draft.memberId} onChange={event => set({ memberId: event.target.value })} />
        </PageFormField>
      </>}
      {draft.provider === "llmgateway" && <PageFormField htmlFor={`${id}-scope`} label={t("llmGatewayKeyManagement.projectId")}><Input id={`${id}-scope`} value={draft.scope} onChange={event => set({ scope: event.target.value })} required /></PageFormField>}
      {draft.provider === "new-api" && <PageFormField htmlFor={`${id}-user`} label={t("llmGatewayKeyManagement.userId")}><Input id={`${id}-user`} value={draft.userId} onChange={event => set({ userId: event.target.value })} /></PageFormField>}
      {["new-api", "one-api"].includes(draft.provider) && <PageFormField htmlFor={`${id}-quota`} label={t("llmGatewayKeyManagement.quota")}><Input id={`${id}-quota`} inputMode="numeric" value={draft.quota} onChange={event => set({ quota: event.target.value })} required /></PageFormField>}
      <PageFormField
        htmlFor={`${id}-token`}
        label={t("llmGatewayKeyManagement.token")}
        hint={draft.provider === "apigo" ? <div id={`${id}-token-guide`} className="space-y-1">
          <p>{t("llmGatewayKeyManagement.apigoTokenHint")}</p>
          {status?.configured && memberChanged && <p>{t("llmGatewayKeyManagement.apigoMemberChangedTokenHint")}</p>}
        </div> : undefined}
      >
        <Input id={`${id}-token`} type="password" autoComplete="new-password" aria-describedby={draft.provider === "apigo" ? `${id}-token-guide` : undefined} value={draft.token} onChange={event => set({ token: event.target.value })} required={!status?.configured || targetChanged} />
      </PageFormField>
      {status?.configured && !targetChanged && <p className="text-xs text-muted-foreground">{t("llmGatewayKeyManagement.reuse")}</p>}
      {draft.provider === "custom" && <div className="text-xs text-muted-foreground">
        {t("llmGatewayKeyManagement.customIntro")} <Button type="button" variant="link" size="inline" onClick={() => setContractOpen(true)}>{t("llmGatewayKeyManagement.contract")}</Button>
        <Dialog
          open={contractOpen}
          title={t("llmGatewayKeyManagement.contract")}
          layer="nested"
          className="w-full max-w-4xl"
          bodyClassName="min-w-0"
          initialFocusSelector='[data-slot="gateway-key-contract"]'
          onClose={() => setContractOpen(false)}
          footer={<Button variant="outline" asChild>
            <a href={contractSpecURL} download="llm-gateway-key-management.openapi.yaml">{t("llmGatewayKeyManagement.downloadOpenAPI")}</a>
          </Button>}
        >
          <article data-slot="gateway-key-contract" tabIndex={-1}>
            <Suspense fallback={<p role="status">{t("common.loading")}</p>}>
              <GatewayKeyContract />
            </Suspense>
          </article>
        </Dialog>
      </div>}
    </PageFormGrid>}
  </div>;
  const view = !provider ? null : <div className="mt-4">
    <PageDisclosureSection title={t("llmGatewayKeyManagement.title")} summary={loading ? undefined : t(error ? "llmGatewayKeyManagement.unavailable" : summary)}>
      {loading ? <p role="status">{t("llmGatewayKeyManagement.loading")}</p>
        : error ? <div role="alert"><p>{error}</p><Button type="button" variant="outline" onClick={() => setAttempt(value => value + 1)}>{t("common.retry")}</Button></div>
        : fields}
    </PageDisclosureSection>
  </div>;
  return { view, valid: !provider || valid, dirty: !!provider && dirty, enabled: !!provider && draft.enabled, verify, save };
}
