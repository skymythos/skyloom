import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { ArrowLeft, LoaderCircle, MessageCircle } from "lucide-react";
import { useCurrentIdentity } from "../lib/auth-api";
import { safeWorkspaceReturnTo } from "../lib/marketplace-catalog-helpers";
import { parseCreationDefinition, readCreationMetadata, updateCreationMetadata } from "../lib/marketplace-creation-source";
import { SkillCreateDialog } from "../pages/skill-create-dialog";
import { useMarketplaceCreation } from "./marketplace-creation-context";
import { useRegisterResourceCreationPage } from "./resource-creation-session";
import { ResourceCreationStageOne, CreationModeCapsule } from "./resource-creation-stage-one";
import { LinkedResourceDraftsBar, ResourceCandidateReviewBanner } from "./resource-creation-stage-two-bars";
import { PageColumn, PageFormField, PageFormGrid, MarketplacePageFrame as PageFrame, PageHeader } from "./product/page";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { SelectControl } from "./ui/select";
import { Textarea } from "./ui/textarea";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { useI18n } from "./use-i18n";

const LazyPlatformResourceForm = lazy(() => import("./platform-resource-form").then(module => ({ default: module.PlatformResourceForm })));

function starterMarketplaceSource(kind: "skill" | "flow" | "worknode"): string {
  if (kind === "skill") {
    return "---\nname: new-skill\ndescription: Skill description\n---\n\n# New Skill\n";
  }
  if (kind === "flow") {
    return "apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata:\n  name: new-flow\nspec:\n  title: New Flow\n  worknodes:\n    - id: step\n      title: Step\n      kind: generated\n      model: task-default\n      prompt: Describe what this step should do.\n      outputs:\n        - result\n";
  }
  return "apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata:\n  name: new-worknode\nspec:\n  title: New WorkNode\n  model: task-default\n  unitGate: manual\n  prompt: Describe what this WorkNode should do.\n";
}

export function MarketplaceCreationEditor() {
  const creation = useMarketplaceCreation();
  const task = creation?.task;
  const [searchParams] = useSearchParams();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const identity = useCurrentIdentity();
  const returnTo = task ? safeWorkspaceReturnTo(task.workspaceId, searchParams.get("returnTo")) : null;
  const { t, formatError } = useI18n();
  const [reviewing, setReviewing] = useState(false);
  const [manualStage, setManualStage] = useState(false);
  const [zipImportOpen, setZipImportOpen] = useState(false);
  const enteredTaskIdRef = useRef("");
  const forceStageOneTaskIdRef = useRef("");
  useEffect(() => {
    setManualStage(false);
    forceStageOneTaskIdRef.current = "";
  }, [task?.id]);
  const hasEnteredCurrentTask = Boolean(task?.id) && enteredTaskIdRef.current === task?.id;
  const resetToAssistantStageOne = () => {
    if (!task || !creation) return;
    setManualStage(false);
    enteredTaskIdRef.current = "";
    const trimmed = task.source.trim();
    const isUntouchedStarter = trimmed === "" || trimmed === starterMarketplaceSource(task.kind).trim();
    if (isUntouchedStarter) {
      forceStageOneTaskIdRef.current = task.id;
      creation.update("");
      return;
    }
    creation.reopen();
  };
  const resourceSession = useRegisterResourceCreationPage(task ? {
    instanceKey: `${task.workspaceId}:market:${task.id}`,
    kind: task.kind,
    scope: task.scope,
    hasLocalDraft: (Boolean(task.source.trim()) && forceStageOneTaskIdRef.current !== task.id) || manualStage || hasEnteredCurrentTask,
    onEnterManual: () => {
      forceStageOneTaskIdRef.current = "";
      setManualStage(true);
      if (!task.source.trim()) creation.update(starterMarketplaceSource(task.kind));
    },
    onReturnToAssistant: resetToAssistantStageOne,
  } : undefined);
  const handledDraftRef = useRef("");
  const notifiedResultRef = useRef("");
  useEffect(() => {
    const primary = resourceSession?.primaryDraft;
    if (!task || !creation || !primary || primary.resourceKind !== task.kind) return;
    const candidateSource = primary.pending ? primary.pending.candidate.source : primary.source;
    const versionKey = `${primary.draftId}:${primary.revision}:${primary.pending?.proposalId ?? ""}`;
    if (handledDraftRef.current === versionKey) return;
    handledDraftRef.current = versionKey;
    creation.receive(task.id, candidateSource, primary.pending ? -1 : task.revision, `proposal:${versionKey}`);
  }, [resourceSession?.primaryDraft, task, creation]);
  useEffect(() => {
    if (!task?.result || !resourceSession?.primaryDraft) return;
    if (notifiedResultRef.current === task.result.id) return;
    notifiedResultRef.current = task.result.id;
    resourceSession.notifyCreated({ resourceKind: task.kind, resourceId: task.result.id });
  }, [task?.result, task?.kind, resourceSession]);
  if (!task) return null;
  const resource = t(`marketCreate.${task.kind}`);
  const metadata = readCreationMetadata(task.kind, task.source);
  const update = (patch: { name?: string; description?: string }) => creation.update(updateCreationMetadata(task.kind, task.source, patch));
  let invalid: unknown;
  if (task.source) {
    try { parseCreationDefinition(task.kind, task.source); } catch (error) { invalid = error; }
  }
  const selectedChildDraft = resourceSession?.active && resourceSession.selectedDraftId !== "primary"
    ? resourceSession.childDrafts.find(draft => draft.draftId === resourceSession.selectedDraftId)
    : undefined;
  const enterManual = () => {
    forceStageOneTaskIdRef.current = "";
    setManualStage(true);
    creation.closeAssistant();
    if (resourceSession) resourceSession.enterManualMode();
    else if (!task.source.trim()) creation.update(starterMarketplaceSource(task.kind));
  };
  const returnToAssistant = () => {
    if (resourceSession) {
      resourceSession.returnToAssistantMode();
      return;
    }
    resetToAssistantStageOne();
  };
  const forcedStageOne = Boolean(task.id) && forceStageOneTaskIdRef.current === task.id;
  const inStageTwo = !forcedStageOne && (Boolean(task.source) || manualStage || hasEnteredCurrentTask || Boolean(resourceSession?.active && resourceSession.stage === "stage2"));
  if (task.source.trim() && task.source.trim() !== starterMarketplaceSource(task.kind).trim()) {
    forceStageOneTaskIdRef.current = "";
  }
  if (inStageTwo) enteredTaskIdRef.current = task.id;
  if (!inStageTwo) {
    return (
      <PageFrame variant="workbench" className="pb-6" data-slot="marketplace-creation-editor">
        <PageColumn className="flex min-h-0 flex-1 flex-col">
          <ResourceCreationStageOne
            kind={task.kind}
            back={{
              label: t("marketCreate.back"),
              to: ".",
              onClick: (event) => {
                event.preventDefault();
                creation.hideEditor();
              },
            }}
            onManualCreate={enterManual}
          />
        </PageColumn>
      </PageFrame>
    );
  }
  const canSwitchMode = !task.result && !task.busy && !selectedChildDraft;
  const capsuleMode = zipImportOpen ? "zip" : creation.assistantOpen ? "assistant" : "form";
  return <PageFrame data-slot="marketplace-creation-editor"><PageColumn className="@container gap-5">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <Button variant="ghost" size="sm" className="w-fit" disabled={task.busy} onClick={creation.hideEditor}><ArrowLeft className="size-4" aria-hidden="true" />{t("marketCreate.back")}</Button>
      {canSwitchMode && (
        <CreationModeCapsule
          value={capsuleMode}
          showZip={task.kind === "skill"}
          onValueChange={(nextMode) => {
            if (nextMode === "zip") {
              setZipImportOpen(true);
              return;
            }
            setZipImportOpen(false);
            if (nextMode === "assistant") {
              if (task.source.trim() && task.source.trim() !== starterMarketplaceSource(task.kind).trim()) {
                creation.reopen();
              } else {
                returnToAssistant();
              }
            } else {
              creation.closeAssistant();
              enterManual();
            }
          }}
        />
      )}
    </div>
    {zipImportOpen && (
      <SkillCreateDialog
        initialMode="zip"
        workspaceId={task.workspaceId}
        owner={identity.data?.displayName || identity.data?.email || ""}
        initialScope={task.scope === "public" ? "public" : "workspace_private"}
        canPublishPrivate
        canPublishPublic
        onClose={() => setZipImportOpen(false)}
        onDraft={(draft) => {
          setZipImportOpen(false);
          creation.hideEditor();
          navigate(`/w/${encodeURIComponent(task.workspaceId)}/marketplace/skills/${encodeURIComponent(draft.capabilityId)}?edit=1`);
        }}
        onCatalogChanged={() => {
          void queryClient.invalidateQueries({ queryKey: ["capabilities", task.workspaceId, "skill"] });
          void queryClient.invalidateQueries({ queryKey: ["skill-drafts", task.workspaceId] });
          void queryClient.invalidateQueries({ queryKey: ["skybot-marketplace-skills"] });
        }}
        onSynced={() => {
          setZipImportOpen(false);
          void queryClient.invalidateQueries({ queryKey: ["capabilities", task.workspaceId, "skill"] });
          void queryClient.invalidateQueries({ queryKey: ["skybot-marketplace-skills"] });
        }}
      />
    )}
    <PageHeader back={returnTo ? { label: t("marketplace.backToPrevious"), to: returnTo } : undefined} title={t("marketCreate.title", { resource })} description={t("marketCreate.description")} meta={<span>{t(task.scope === "public" ? "skill.lifecycle.public" : "skill.lifecycle.workspace")} · {task.result ? t("marketCreate.created", { name: task.result.name }) : t("marketCreate.unsaved")}</span>} actions={task.result ? <Button asChild><Link to={task.result.href}>{t("marketCreate.open")}</Link></Button> : undefined} />
    <>
        {resourceSession?.active && resourceSession.childDrafts.length ? (
          <LinkedResourceDraftsBar
            primaryKind={task.kind}
            primaryTitle={metadata.name || undefined}
            primaryDraft={resourceSession.primaryDraft}
            childDrafts={resourceSession.childDrafts}
            selectedDraftId={resourceSession.selectedDraftId}
            onSelectDraft={resourceSession.setSelectedDraftId}
          />
        ) : null}
        {selectedChildDraft && resourceSession ? (
          <Suspense fallback={<p role="status" className="flex items-center gap-2 text-xs text-muted-foreground"><LoaderCircle aria-hidden="true" className="size-4 animate-spin" />{t("common.loading")}</p>}>
            <LazyPlatformResourceForm
              key={selectedChildDraft.draftId}
              workspaceId={task.workspaceId}
              draftId={selectedChildDraft.draftId}
              kind={selectedChildDraft.resourceKind}
              source={selectedChildDraft.source}
              scope={selectedChildDraft.scope}
              revision={selectedChildDraft.revision}
              disabled={resourceSession.controller.busy.includes(selectedChildDraft.draftId)}
              onChange={(source, scope) => resourceSession.controller.store.edit(selectedChildDraft.draftId, source, scope)}
              onCreated={(result) => resourceSession.controller.created(selectedChildDraft.draftId, result)}
              onBusyChange={(busy) => resourceSession.controller.store.busy(selectedChildDraft.draftId, busy)}
              onCancel={() => resourceSession.setSelectedDraftId("primary")}
            />
          </Suspense>
        ) : (
          <>
            {task.candidate && (resourceSession?.active ? (
              <ResourceCandidateReviewBanner
                currentContent={task.source}
                candidateContent={task.candidate}
                disabled={task.busy}
                onKeep={() => {
                  creation.keep();
                  if (resourceSession?.primaryDraft?.pending) resourceSession.controller.store.review(resourceSession.primaryDraft.draftId, false);
                }}
                onAdopt={() => {
                  creation.adopt();
                  if (resourceSession?.primaryDraft?.pending) resourceSession.controller.store.review(resourceSession.primaryDraft.draftId, true);
                }}
              />
            ) : (
              <div role="status" className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border p-3"><p className="text-xs leading-5">{t("marketCreate.conflict")}</p><Button variant="outline" size="sm" onClick={() => setReviewing(true)}>{t("marketCreate.reviewCandidate")}</Button></div>
            ))}
            <Dialog open={!resourceSession?.active && reviewing && !!task.candidate} title={t("marketCreate.reviewCandidate")} onClose={() => setReviewing(false)} className="w-full max-w-3xl" footer={<><Button variant="ghost" onClick={() => { creation.keep(); setReviewing(false); }}>{t("marketCreate.keep")}</Button><Button onClick={() => { creation.adopt(); setReviewing(false); }}>{t("marketCreate.replace")}</Button></>}><p className="mb-3 text-xs leading-5 text-muted-foreground">{t("marketCreate.conflict")}</p><pre className="overflow-auto whitespace-pre-wrap break-words font-mono text-xs leading-6">{task.candidate}</pre></Dialog>
            <PageFormGrid columns={3}><PageFormField label={t(task.kind === "skill" ? "catalog.labels.skillName" : "marketCreate.name")} htmlFor="market-create-name"><Input id="market-create-name" value={metadata.name} disabled={task.busy || !!task.retained || !!task.result || !metadata.editable} onChange={event => update({ name: event.target.value })} /></PageFormField><PageFormField label={t("skill.skillCreateDialog.purpose")} htmlFor="market-create-description"><Input id="market-create-description" value={metadata.description} disabled={task.busy || !!task.result || !metadata.editable} onChange={event => update({ description: event.target.value })} /></PageFormField><PageFormField label={t("marketplace.scope")}><SelectControl ariaLabel={t("marketplace.scope")} placeholder={t("marketplace.scope")} value={task.scope} disabled={task.busy || !!task.retained || !!task.result} options={[{ value: "workspace", label: t("skill.lifecycle.workspace") }, { value: "public", label: t("skill.lifecycle.public") }]} onChange={value => creation.setScope(value as "workspace" | "public")} /></PageFormField></PageFormGrid>
            {!metadata.editable && <p role="status" className="text-xs leading-5">{t("marketCreate.fixSource")}</p>}
            <Tabs defaultValue="edit"><TabsList aria-label={t("marketCreate.definition")}><TabsTrigger value="edit">{t("marketCreate.edit")}</TabsTrigger><TabsTrigger value="preview">{t("marketCreate.preview")}</TabsTrigger></TabsList><TabsContent value="edit" className="mt-3"><PageFormField label={task.kind === "skill" ? "SKILL.md" : t("marketCreate.fileName", { kind: task.kind === "flow" ? "Flow" : "WorkNode" })} htmlFor="market-create-source"><Textarea id="market-create-source" value={task.source} disabled={task.busy || !!task.result} onChange={event => creation.update(event.target.value)} className="min-h-96 font-mono text-xs leading-6" /></PageFormField></TabsContent><TabsContent value="preview" className="mt-3"><pre className="max-h-128 overflow-auto rounded-xl bg-muted/40 p-4 font-mono text-xs leading-6 whitespace-pre-wrap break-words">{task.source}</pre></TabsContent></Tabs>
            {Boolean(task.error || invalid) && <p role="alert" className="text-xs leading-5 text-destructive">{formatError(task.error || invalid)}</p>}
            <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-4">
              <span className="text-xs text-muted-foreground">{t("marketCreate.confirmHint")}</span>
              <div className="flex flex-wrap items-center gap-2">
                <Button variant="outline" onClick={creation.reopen}><MessageCircle className="size-4" aria-hidden="true" />{t("marketCreate.continue")}</Button>
                {!task.result && (
                  <Button type="button" disabled={!task.source || !!invalid || task.busy || !!task.candidate} onClick={() => void creation.create()}>
                    {task.busy && <LoaderCircle className="size-3.5 motion-safe:animate-spin" aria-hidden="true" />}
                    {t(task.busy ? "marketCreate.creating" : "marketCreate.create", { resource })}
                  </Button>
                )}
              </div>
            </div>
          </>
        )}
    </>
  </PageColumn></PageFrame>;
}
