import { lazy, Suspense, useEffect, useRef, useSyncExternalStore } from "react";
import { ArrowLeft } from "lucide-react";
import { Link } from "react-router-dom";
import { MyAiPageFrame as PageFrame, PageHeader, PageSection, PageState } from "../../components/product/page";

const KnowledgeMarkdownEditor = lazy(() => import("../../components/knowledge-markdown-editor").then((m) => ({ default: m.KnowledgeMarkdownEditor })));
import { Button } from "../../components/ui/button";
import { SaveButton } from "../../components/ui/save-button";
import { useI18n } from "../../components/use-i18n";
import { useClientDraftScope } from "../../lib/client-draft-scope";
import { skybotImportStore } from "../../lib/skybot-import-draft";
import { QueryError } from "./query-error";
import { useGlobalAgentsDraft } from "./use-global-agents-draft";

export function GlobalAgentsPage({ ownerId, workspaceId, fromAccount = false, onBack, onImport, onOpenProjectsChat }: { ownerId: string; workspaceId: string; fromAccount?: boolean; onBack: () => void; onImport?: () => void; onOpenProjectsChat?: () => void }) {
  return <ScopedGlobalAgentsPage key={`${ownerId}:${workspaceId}`} ownerId={ownerId} workspaceId={workspaceId} fromAccount={fromAccount} onBack={onBack} onImport={onImport} onOpenProjectsChat={onOpenProjectsChat} />;
}
function ScopedGlobalAgentsPage({ ownerId, workspaceId, fromAccount, onBack, onImport, onOpenProjectsChat }: { ownerId: string; workspaceId: string; fromAccount: boolean; onBack: () => void; onImport?: () => void; onOpenProjectsChat?: () => void }) {
  const { t } = useI18n();
  const { query, draft, save, limitError, submit, reload, change } = useGlobalAgentsDraft(ownerId, workspaceId);
  const scope = useClientDraftScope(workspaceId);
  const imports = skybotImportStore(scope, ownerId);
  const { source } = useSyncExternalStore(imports.subscribe, imports.snapshot);
  const submitRef = useRef(submit);
  submitRef.current = submit;
  useEffect(() => {
    const handle = (event: KeyboardEvent) => {
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "s" && !event.defaultPrevented) {
        event.preventDefault();
        submitRef.current();
      }
    };
    window.addEventListener("keydown", handle);
    return () => window.removeEventListener("keydown", handle);
  }, []);
  return <PageFrame variant="workbench">
    <form className="flex min-h-0 flex-1 flex-col" onSubmit={event => { event.preventDefault(); submit(); }}>
    <PageHeader breadcrumb={<span className="inline-flex flex-wrap items-center gap-2">
      {fromAccount && <><Button variant="link" size="inline" asChild><Link to="/account/profile"><ArrowLeft className="size-3.5" aria-hidden="true" />{t("shell.navigation.backToPersonalSettings")}</Link></Button><span aria-hidden="true">/</span></>}
      <Button type="button" variant="link" size="inline" onClick={onBack}>{t("product.skybot")}</Button>
    </span>}
      title={t("chat.myAiNavigation.aboutMe")} description={t("skybot.agents.description")}
      actions={<SaveButton type="submit" pending={save.isPending} disabled={!draft || draft.conflict || query.isError} />} />
    {onImport && <PageSection className="mb-3 shrink-0" title={t("skybot.import.fromComputer")} description={t("skybot.import.migrationDescription")}
      actions={<Button type="button" variant="outline" size="sm" disabled={save.isPending} onClick={onImport}>{t(source ? "skybot.import.open" : "skybot.import.start")}</Button>}>{null}</PageSection>}
    {query.isPending && !draft && <PageState kind="loading" title={t("common.loading")} />}
    {query.isError && <QueryError error={query.error} retry={() => void query.refetch()} />}
    {draft && !query.isError && <>
      <div role="note" className="mb-2 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
        <span className="min-w-0 flex-1">{t("skybot.agents.scopeBanner")}</span>
        {onOpenProjectsChat && (
          <Button type="button" variant="link" size="inline" onClick={onOpenProjectsChat}>
            {t("skybot.agents.openProjectsChat")}
          </Button>
        )}
      </div>
      {!draft.enabled && draft.revision > 0 && <p className="text-xs text-muted-foreground">{t("skybot.agents.disabled")}</p>}
      {limitError && <p role="alert" className="text-xs text-destructive">{t("skybot.agents.limit")}</p>}
      {draft.conflict && <div className="flex items-center gap-3"><p role="alert" className="text-xs text-destructive">{t("skybot.agents.conflict")}</p><Button type="button" size="sm" variant="outline" onClick={() => void reload()}>{t("skybot.agents.reload")}</Button></div>}
      {save.isError && !draft.conflict && <p role="alert" className="text-xs text-destructive">{t("skybot.agents.saveFailed")}</p>}
      <Suspense fallback={<PageState kind="loading" title={t("common.loading")} />}>
        <KnowledgeMarkdownEditor value={draft.text} onChange={change} onSave={submit} disabled={save.isPending} allowSplit={false}
          ariaLabel={t("skybot.agents.title")} hint={t("skybot.agents.hint")} />
      </Suspense>
      <footer className="flex shrink-0 justify-between gap-3 border-t border-border py-2 pr-12 text-xs text-muted-foreground"><span>{t(draft.text === draft.savedText ? "skybot.agents.saved" : "skybot.agents.unsaved")} · {t("skybot.agents.revision", { value1: draft.revision })}</span><span>{t("skybot.agents.count", { value1: Array.from(draft.text).length })}</span></footer>
    </>}
    </form>
  </PageFrame>;
}
