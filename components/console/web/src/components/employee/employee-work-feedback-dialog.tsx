import { useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useI18n } from "../use-i18n";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { PageFormField, PageState } from "../product/page";
import { ResourceActionLink } from "../resource-actions";
import { SelectControl } from "../ui/select";
import { Textarea } from "../ui/textarea";
import { createRequestId } from "../../lib/request-id";
import { useSettingsMutation } from "../../lib/settings-mutation";
import { EmployeeSourceChatLink } from "./employee-source-chat-link";
import { colleagueFailure, colleagueQueryKey, type ColleagueApi, type ColleagueScope, type Employee } from "../../store/colleague-store";

/** 工作与反馈按需打开：工作记录、经验与反馈都是真实数据；反馈不会修改员工配置。 */
export function EmployeeWorkFeedbackDialog({ employee, scope, api, onClose, onTraining, onShare }: {
  employee: Employee;
  scope: ColleagueScope;
  api: ColleagueApi;
  onClose: () => void;
  onTraining?: () => void;
  onShare?: () => void;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [content, setContent] = useState("");
  const [recordId, setRecordId] = useState("");
  const feedbackKey = useRef<{ signature: string; key: string } | null>(null);
  const feedbackQueryKey = colleagueQueryKey(scope, "header-feedback", employee.id);
  const records = useQuery({ queryKey: colleagueQueryKey(scope, "header-records", employee.id, employee.revision), queryFn: ({ signal }) => api.records({ ...scope, employeeId: employee.id, page: 1, size: 10 }, signal), retry: false });
  const experience = useQuery({ queryKey: colleagueQueryKey(scope, "header-experience", employee.id, employee.revision), queryFn: ({ signal }) => api.experience({ ...scope, employeeId: employee.id, size: 5, scope: "all", status: "all" }, signal), retry: false });
  const feedback = useQuery({ queryKey: feedbackQueryKey, queryFn: ({ signal }) => api.listFeedback!({ ...scope, employeeId: employee.id, page: 1, size: 20 }, signal), enabled: Boolean(api.listFeedback), retry: false });
  const submit = useSettingsMutation({
    meta: { feedback: { success: "employee.platform.feedback.submitted", error: "inline" } },
    mutationFn: async (value: string) => {
      if (!api.submitFeedback) throw new Error("feedback unavailable");
      const signature = JSON.stringify([employee.id, value, recordId]);
      if (feedbackKey.current?.signature !== signature) feedbackKey.current = { signature, key: createRequestId() };
      return api.submitFeedback({ ...scope, employeeId: employee.id, content: value, ...(recordId ? { workRecordId: recordId } : {}), idempotencyKey: feedbackKey.current.key });
    },
    onSuccess: () => { feedbackKey.current = null; setContent(""); setRecordId(""); void client.invalidateQueries({ queryKey: feedbackQueryKey }); },
  });
  const available = Boolean(api.submitFeedback && api.listFeedback);
  const linked = (records.data?.items ?? []).flatMap(item => item.evidenceId ? [{ value: item.evidenceId, label: item.goal }] : []);
  function send() {
    const value = content.trim();
    if (!value || submit.isPending) return;
    void submit.mutateAsync(value).catch(() => { /* 原位保留错误、内容与幂等键，允许重试。 */ });
  }
  return <Dialog open title={t("employee.platform.work.title")} className="w-[min(48rem,calc(100vw-2rem))]" onClose={onClose} footer={<><Button variant="ghost" onClick={onClose}>{t("employee.platform.work.close")}</Button>{onShare && <Button variant="outline" onClick={onShare}>{t("employee.platform.share.title")}</Button>}{onTraining && <Button onClick={onTraining}>{t("employee.platform.editor.training")}</Button>}</>}>
    <div className="grid gap-7">
      <section className="grid gap-3">
        <h3 className="text-sm font-semibold">{t("employee.platform.work.records")}</h3>
        {records.isPending && <PageState kind="loading" title={t("employee.platform.work.loading")} />}
        {records.isError && <PageState kind="error" title={t("employee.platform.work.failed")} action={<Button variant="outline" onClick={() => void records.refetch()}>{t("employee.platform.editor.retry")}</Button>} />}
        {records.data?.items.length === 0 && <p className="text-sm text-muted-foreground">{t("employee.platform.work.empty")}</p>}
        {records.data?.items.map(item => <article key={item.id} className="grid gap-1 border-b border-border py-2 text-sm last:border-b-0"><div className="flex min-w-0 items-start justify-between gap-3"><span className="min-w-0 break-words">{item.goal}</span><span className="shrink-0 text-xs text-muted-foreground">{item.status}</span></div><div className="flex flex-wrap items-center gap-3 text-xs">{item.sourceChat && <EmployeeSourceChatLink source={item.sourceChat} workspaceId={scope.workspaceId} />}{item.taskHref && <ResourceActionLink to={item.taskHref}>{t("chat.myAiPage.viewJobs")}</ResourceActionLink>}</div></article>)}
      </section>
      <section className="grid gap-3">
        <h3 className="text-sm font-semibold">{t("employee.platform.work.experience")}</h3>
        {experience.isPending && <PageState kind="loading" title={t("employee.platform.work.loading")} />}
        {experience.isError && <PageState kind="error" title={t("employee.platform.work.failed")} action={<Button variant="outline" onClick={() => void experience.refetch()}>{t("employee.platform.editor.retry")}</Button>} />}
        {experience.data?.items.length === 0 && <p className="text-sm text-muted-foreground">{t("employee.platform.work.empty")}</p>}
        {experience.data?.items.map(item => <article key={item.id} className="flex min-w-0 items-start justify-between gap-3 border-b border-border py-2 text-sm last:border-b-0"><span className="min-w-0 break-words">{item.title}</span><span className="shrink-0 text-xs text-muted-foreground">{item.status}</span></article>)}
      </section>
      <section className="grid gap-3" data-slot="employee-feedback">
        <h3 className="text-sm font-semibold">{t("employee.platform.feedback.title")}</h3>
        <p className="text-xs text-muted-foreground">{t("employee.platform.feedback.hint")}</p>
        {!available ? <p className="text-sm text-muted-foreground">{t("employee.platform.feedback.unavailable")}</p> : <>
          <PageFormField label={t("employee.platform.feedback.contentLabel")} htmlFor="employee-feedback-content"><Textarea id="employee-feedback-content" rows={3} maxLength={4000} value={content} disabled={submit.isPending} onChange={event => { setContent(event.target.value); submit.reset(); }} /></PageFormField>
          {linked.length > 0 && <SelectControl ariaLabel={t("employee.platform.feedback.record")} value={recordId || "none"} placeholder={t("employee.platform.feedback.noRecord")} options={[{ value: "none", label: t("employee.platform.feedback.noRecord") }, ...linked]} disabled={submit.isPending} onChange={value => { setRecordId(value === "none" ? "" : value); submit.reset(); }} />}
          {submit.error && <p role="alert" className="text-sm text-destructive">{colleagueFailure(submit.error, t)}</p>}
          <div><Button disabled={submit.isPending || !content.trim()} onClick={send}>{t(submit.isPending ? "employee.platform.feedback.submitting" : "employee.platform.feedback.submit")}</Button></div>
          {feedback.isPending && <PageState kind="loading" title={t("employee.platform.work.loading")} />}
          {feedback.isError && <PageState kind="error" title={t("employee.platform.feedback.loadFailed")} action={<Button variant="outline" onClick={() => void feedback.refetch()}>{t("employee.platform.editor.retry")}</Button>} />}
          {feedback.data?.items.length === 0 && <p className="text-sm text-muted-foreground">{t("employee.platform.feedback.empty")}</p>}
          {feedback.data?.items.map(item => <article key={item.id} className="grid gap-1 border-b border-border py-2 text-sm last:border-b-0"><p className="whitespace-pre-wrap break-words">{item.content}</p><div className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground"><span>{t("employee.platform.feedback.author", { id: item.authorUserId })}</span><time dateTime={item.createdAt}>{formatTime(item.createdAt)}</time>{item.workRecordId && <span>{t("employee.platform.feedback.linkedRecord")}</span>}</div></article>)}
          {feedback.data && feedback.data.total > feedback.data.items.length && <p className="text-xs text-muted-foreground">{t("employee.platform.feedback.more", { count: feedback.data.items.length })}</p>}
        </>}
      </section>
    </div>
  </Dialog>;
}

function formatTime(value: string) {
  const time = new Date(value);
  return Number.isNaN(time.getTime()) ? value : time.toLocaleString();
}
