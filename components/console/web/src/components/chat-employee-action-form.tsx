import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { ArrowRight } from "lucide-react";
import { Link } from "react-router-dom";
import { completeChatActionForm, getCurrentIdentity, requestHTTPEnvelope } from "../lib/http-api";
import type { ExecutionEnvironment } from "../lib/execution-environment";
import type { ChatActionProposal, MarketplaceAsset } from "../lib/types";
import { AgentCreateForm } from "../pages/agent-create-page";
import { emptyFusionManagedRole } from "../pages/fusion-managed-role";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Disclosure } from "./ui/disclosure";
import { useI18n } from "./use-i18n";
import type { EmployeeDraftPatch } from "./employee/employee-draft-context";
import { EmployeeDraftUndo, useEmployeeDraftProposal } from "./employee/employee-draft-proposal";
import { mergeEmployeeCapabilities, proposalCapabilityRefs } from "./employee/employee-draft-capabilities";

type EmployeeReceipt = Parameters<typeof completeChatActionForm>[4];
const definitionReceipt = (workspaceId: string, assetId: string): EmployeeReceipt => ({ resourceKind: "employee_definition", resourceId: assetId, link: `/w/${workspaceId}/my-ai/agents/${assetId}` });

const payloadString = (proposal: ChatActionProposal, key: string) => {
  const value = proposal.payload[key];
  return typeof value === "string" ? value : "";
};

// 可见草稿的所有页面均成功且数量一致，才继续匹配此前的创建结果。
async function recoverEmployee(workspaceId: string, assetName: string): Promise<MarketplaceAsset | null> {
  if (!assetName) throw new Error("missing proposal asset name");
  const identity = await getCurrentIdentity();
  if (!identity.userId) throw new Error("missing identity");
  const seen = new Set<string>();
  const matches: MarketplaceAsset[] = [];
  for (const scope of ["workspace", "public"] as const) {
    let total: number | undefined;
    let count = 0;
    for (let page = 1; ; page++) {
      const result = await requestHTTPEnvelope<MarketplaceAsset[]>("marketplace.asset.list", { scope, ...(scope === "workspace" ? { workspaceId } : {}), kind: "agent", page, size: 100 });
      if (!Array.isArray(result.data) || !Number.isSafeInteger(result.total) || result.total! < 0 || (total !== undefined && total !== result.total)) throw new Error("incomplete asset listing");
      total = result.total;
      for (const asset of result.data) {
        if (!asset.id || seen.has(asset.id)) throw new Error("duplicate asset listing");
        seen.add(asset.id);
        if (asset.kind === "agent" && asset.name === assetName && asset.authorUserId === identity.userId && asset.status === "active") matches.push(asset);
      }
      count += result.data.length;
      if (count > total! || (count < total! && result.data.length !== 100)) throw new Error("incomplete asset listing");
      if (count === total) break;
    }
  }
  if (matches.length > 1) throw new Error("ambiguous asset listing");
  return matches[0] ?? null;
}

/** 创建页直接填入生成内容；独立入口由真实创建表单提交。 */
export function EmployeeActionForm({ proposal, workspaceId, sourceDraftId, executionEnvironment, onReject, rejecting, onCompleted }: {
  proposal: ChatActionProposal;
  workspaceId: string;
  sourceDraftId?: string;
  executionEnvironment?: ExecutionEnvironment;
  onReject: () => void;
  rejecting: boolean;
  onCompleted: () => void;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [createdId, setCreatedId] = useState("");
  const [draftApplied, setDraftApplied] = useState(false);
  const draftEdit = useEmployeeDraftProposal(workspaceId);
  const { draft } = draftEdit;
  const displayName = payloadString(proposal, "displayName");
  const recovery = useQuery({
    queryKey: ["employee-proposal-recovery", workspaceId, proposal.id, payloadString(proposal, "assetName")],
    queryFn: () => recoverEmployee(workspaceId, payloadString(proposal, "assetName")),
    enabled: proposal.status === "pending" && !createdId && !draft,
    retry: false,
    refetchOnMount: "always",
  });
  const recoveredId = createdId || recovery.data?.id || "";
  const checking = !draft && !createdId && (recovery.isPending || recovery.isFetching);
  const blocked = checking || (!draft && !createdId && recovery.isError);
  const receipt = useMutation({
    mutationFn: (result: EmployeeReceipt) => completeChatActionForm(workspaceId, proposal.id, proposal.revision, `action-form:${proposal.id}:receipt`, result, ...(executionEnvironment ? [executionEnvironment] : [])),
    onSuccess: onCompleted,
  });
  const base = "grid gap-3 rounded-2xl border p-4";
  function applyToDraft() {
    const patch: EmployeeDraftPatch = {};
    for (const key of ["displayName", "description", "instructions"] as const) if (typeof proposal.payload[key] === "string") patch[key] = payloadString(proposal, key);
    const suggested = proposalCapabilityRefs(proposal.payload.capabilityRefs);
    if (suggested?.length) patch.capabilityRefs = mergeEmployeeCapabilities(draft?.read().capabilityRefs ?? [], suggested);
    if (!draftEdit.apply(patch, `${proposal.id}:${proposal.revision}`)) return false;
    setDraftApplied(true);
    receipt.mutate({ resourceKind: "employee_draft", resourceId: proposal.id });
    return true;
  }
  const attempted = useRef(new Set<string>());
  useEffect(() => {
    const key = `${proposal.id}:${proposal.revision}`;
    if (proposal.status !== "pending" || !draft?.applyGenerated || !sourceDraftId || sourceDraftId !== draft.draftId || attempted.current.has(key)) return;
    if (applyToDraft()) attempted.current.add(key);
  });
  function review() {
    if (draft) applyToDraft(); else setOpen(true);
  }

  if ((proposal.status === "applied" && proposal.result?.resourceKind === "employee_draft") || (draftApplied && receipt.isSuccess)) return <section className={`${base} border-success bg-success-soft`}><strong className="text-sm">{t("agentCreate.draftApplicationRecorded")}</strong><p className="text-xs text-muted-foreground">{t(draftEdit.undone ? "agentCreate.draftUndone" : "agentCreate.draftApplied")}</p><EmployeeDraftUndo state={draftEdit} /></section>;
  if (proposal.status === "applied") return <section className={`${base} border-success bg-success-soft`}>
    <strong className="text-sm">{t("employee.actionForm.created", { name: displayName })}</strong>
    <Link className="inline-flex items-center gap-1 justify-self-start text-xs text-success hover:underline" to={proposal.result?.link || `/w/${workspaceId}/my-ai/agents/${proposal.result?.resourceId ?? ""}`}>{t("employee.actionForm.view")}<ArrowRight aria-hidden="true" className="size-3" /></Link>
  </section>;
  if (proposal.status === "rejected") return <section className={`${base} border-border bg-surface-subtle`}>
    <strong className="text-sm">{proposal.summary}</strong>
    <small className="text-2xs text-muted-foreground">{t("employee.actionForm.rejected")}</small>
  </section>;

  const initialRole = { ...emptyFusionManagedRole(), displayName, description: payloadString(proposal, "description"), instructions: payloadString(proposal, "instructions"), capabilityRefs: proposalCapabilityRefs(proposal.payload.capabilityRefs) ?? [] };
  return <section className={`${base} border-border bg-surface-subtle`}>
    <header className="flex items-start justify-between gap-4">
      <div className="grid gap-1">
        <strong className="text-sm">{proposal.summary}</strong>
        <small className="text-2xs text-muted-foreground">{t("employee.actionForm.hint")}</small>
      </div>
      <span className="shrink-0 rounded-full bg-warning-soft px-2 py-0.5 text-3xs text-warning">{t("chat.workspaceChatPage.toBeConfirmed")}</span>
    </header>
    <p className="text-xs font-medium">{displayName}</p>
    {draft && <Disclosure title={t("agentCreate.reviewDraft")}><div className="grid gap-3 text-xs"><p className="whitespace-pre-wrap">{payloadString(proposal, "description")}</p><p className="whitespace-pre-wrap">{payloadString(proposal, "instructions")}</p></div></Disclosure>}
    {draftApplied && !recoveredId && <p role="status" className="text-xs text-muted-foreground">{t(draftEdit.undone ? "agentCreate.draftUndone" : "agentCreate.draftApplied")}</p>}
    {checking && <p role="status" className="text-xs text-muted-foreground">{t("employee.actionForm.checking")}</p>}
    {!createdId && recovery.isError && <p role="alert" className="text-xs text-destructive">{t("employee.actionForm.checkFailed")} <Button variant="link" size="inline" onClick={() => void recovery.refetch()}>{t("employee.actionForm.checkRetry")}</Button></p>}
    {recoveredId && <Link className="inline-flex items-center gap-1 justify-self-start text-xs text-success hover:underline" to={`/w/${encodeURIComponent(workspaceId)}/my-ai/agents/${encodeURIComponent(recoveredId)}`}>{t("employee.actionForm.view")}<ArrowRight aria-hidden="true" className="size-3" /></Link>}
    {receipt.isError && <p role="alert" className="rounded-lg bg-destructive-soft px-2.5 py-2 text-2xs text-destructive">{t(draftApplied ? "agentCreate.draftReceiptFailed" : "employee.actionForm.receiptFailed")}</p>}
    <footer className="flex justify-end gap-2">
      <Button variant="outline" size="sm" disabled={blocked || rejecting || receipt.isPending || Boolean(recoveredId) || draftApplied} onClick={onReject}>{t("chat.workspaceChatPage.reject")}</Button>
      {draftApplied
        ? <Button size="sm" disabled={receipt.isPending || receipt.isSuccess} onClick={() => receipt.mutate({ resourceKind: "employee_draft", resourceId: proposal.id })}>{t("employee.actionForm.retry")}</Button>
        : recoveredId
        ? <Button size="sm" disabled={blocked || receipt.isPending} onClick={() => receipt.mutate(definitionReceipt(workspaceId, recoveredId))}>{t("employee.actionForm.retry")}</Button>
        : <Button size="sm" disabled={blocked || rejecting} onClick={review}>{t(draft ? "agentCreate.applyDraft" : "employee.actionForm.review")}</Button>}
    </footer>
    <EmployeeDraftUndo state={draftEdit} />
    {open && <Dialog open title={t("agentCreate.title")} className="w-[min(60rem,calc(100vw-2rem))]" busy={busy} closeDisabled={busy} onClose={() => setOpen(false)}>
      <AgentCreateForm registerDraft={false} workspaceId={workspaceId} initialRole={initialRole} assetName={payloadString(proposal, "assetName")} onBusyChange={setBusy} onCancel={() => setOpen(false)} onCreated={asset => { setOpen(false); setCreatedId(asset.id); receipt.mutate(definitionReceipt(workspaceId, asset.id)); }} />
    </Dialog>}
  </section>;
}
