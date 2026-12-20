import type { ChatActionProposal } from "../lib/types";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";

function publicationStatus(proposal: ChatActionProposal) {
  if (proposal.status === "rejected") return "chat.publish.rejected";
  if (proposal.status === "pending") return "chat.publish.pending";
  const receipt = proposal.result?.receipt;
  if (!receipt || receipt.status === "unknown") return "chat.publish.unknown";
  if (receipt.status === "completed") return receipt.httpStatus === 202 ? "chat.publish.accepted" : "chat.publish.completed";
  return "chat.publish.failed";
}

/** 确认只引用持久提案；不在浏览器重拼发布请求，也不把 applied 当作业务成功。 */
export function AssetPublishConfirmation({ proposal, deciding, failed, onApprove, onReject, onRefresh }: {
  proposal: ChatActionProposal;
  deciding: boolean;
  failed: boolean;
  onApprove: () => void;
  onReject: () => void;
  onRefresh: () => void;
}) {
  const { t } = useI18n();
  const body = proposal.payload.body;
  const publicTarget = typeof body === "object" && body !== null && ("targetScope" in body && body.targetScope === "public" || "scope" in body && body.scope === "public");
  const status = publicationStatus(proposal);
  return <section aria-label={t("chat.publish.title")} className="min-w-0 space-y-2 rounded-xl border bg-muted/40 p-3 text-xs">
    <p className="whitespace-pre-wrap break-words font-medium">{proposal.summary}</p>
    <p role="status" className="text-muted-foreground">{t(status)}</p>
    {publicTarget && proposal.status === "pending" && <p className="font-medium">{t("chat.publish.public")}</p>}
    <details>
      <summary className="cursor-pointer">{t("chat.publish.parameters")}</summary>
      <pre className="mt-2 max-h-48 overflow-auto whitespace-pre-wrap break-all font-mono text-2xs">{JSON.stringify({ operationId: proposal.payload.operationId, query: proposal.payload.query, body }, null, 2)}</pre>
    </details>
    {proposal.result?.receipt && <details>
      <summary className="cursor-pointer">{t("chat.publish.receipt")}</summary>
      <pre className="mt-2 max-h-48 overflow-auto whitespace-pre-wrap break-all font-mono text-2xs">{JSON.stringify(proposal.result.receipt, null, 2)}</pre>
    </details>}
    {failed && <p role="alert" className="text-destructive">{t("chat.publish.error")}</p>}
    <div className="flex flex-wrap gap-2">
      {proposal.status === "pending" && <>
        <Button size="sm" disabled={deciding} onClick={onApprove}>{t("chat.publish.confirm")}</Button>
        <Button size="sm" variant="outline" disabled={deciding} onClick={onReject}>{t("chat.publish.reject")}</Button>
      </>}
      {proposal.status === "approved" && <Button size="sm" variant="outline" disabled={deciding} onClick={onApprove}>{t("chat.publish.recover")}</Button>}
      {(failed || status === "chat.publish.unknown" || status === "chat.publish.accepted") && <Button size="sm" variant="outline" disabled={deciding} onClick={onRefresh}>{t("chat.publish.refresh")}</Button>}
    </div>
  </section>;
}
