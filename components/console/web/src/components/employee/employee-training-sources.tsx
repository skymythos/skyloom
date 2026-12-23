import { CursorPagination, useCursorPagination } from "../cursor-pagination";
import { useState, type ReactNode } from "react";
import { CatalogPagination } from "../catalog-pagination";
import { useQuery } from "@tanstack/react-query";
import { colleagueFailure, colleagueQueryKey, type ColleagueApi, type ColleagueScope, type EmployeeWorkRecord, type EmployeeFeedback, type Experience } from "../../store/colleague-store";
import { localizeColleague } from "../../lib/i18n/chat-colleague-projection";
import { createRequestId } from "../../lib/request-id";
import type { EmployeeMaterial } from "../../lib/employee-materials";
import { useI18n } from "../use-i18n";
import { PageState } from "../product/page";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";
import { Dialog } from "../ui/dialog";
import { SaveButton } from "../ui/save-button";
import { EmployeeSourceChatLink } from "./employee-source-chat-link";
import { ResourceActionLink } from "../resource-actions";

type Props = {
  scope: ColleagueScope;
  employeeId: string;
  api: ColleagueApi;
  onAdd: (materials: EmployeeMaterial[]) => Promise<void>;
  onClose: () => void;
};

/** 只读取当前身份可访问的工作与经验；原记录不改写，训练资料保留来源身份。 */
export function EmployeeTrainingSources({ scope, employeeId, api, onAdd, onClose }: Props) {
  const { t } = useI18n();
  const [recordPage, setRecordPage] = useState(1);
  const experiencePaging = useCursorPagination(`${employeeId}`);
  const [recordSize, setRecordSize] = useState(10);

  const [selected, setSelected] = useState<Array<{ key: string; material: EmployeeMaterial }>>([]);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  const target = { ...scope, employeeId };
  const records = useQuery({ queryKey: colleagueQueryKey(scope, "training-records", employeeId, recordPage, recordSize), queryFn: ({ signal }) => api.records({ ...target, page: recordPage, size: recordSize }, signal), retry: false, staleTime: 0 });
  const experience = useQuery({ queryKey: colleagueQueryKey(scope, "training-experience", employeeId, experiencePaging.cursor), queryFn: ({ signal }) => api.experience({ ...target, cursor: experiencePaging.cursor, size: 20, scope: "all", status: "all" }, signal), retry: false, staleTime: 0 });
  const toggle = (material: EmployeeMaterial, checked: boolean) => setSelected(items => checked ? [...items.filter(item => item.key !== material.id), { key: material.id, material: { ...material, id: createRequestId() } }] : items.filter(item => item.key !== material.id));
  async function add() {
    setSaving(true); setError(undefined);
    try { await onAdd(selected.map(item => item.material)); onClose(); }
    catch (failure) { setError(failure); setSaving(false); }
  }
  return <Dialog open title={t("employee.cultivation.chooseSources")} className="w-[min(56rem,calc(100vw-2rem))]" busy={saving} closeDisabled={saving} onClose={onClose} footer={<><Button variant="ghost" disabled={saving} onClick={onClose}>{t("employee.cultivation.cancel")}</Button><SaveButton pending={saving} disabled={!selected.length} onClick={() => void add()}>{t("employee.cultivation.addSelected", { count: selected.length })}</SaveButton></>}>
    <div className="grid gap-6">
      <SourceSection title={t("employee.cultivation.sourceWork")} pending={records.isPending} error={records.error} empty={records.data?.items.length === 0} retry={() => void records.refetch()} page={recordPage} total={records.data?.total ?? 0} onPage={setRecordPage} pageSize={recordSize} onSize={size => { setRecordSize(size); setRecordPage(1); }} disabled={saving}>
        {records.data?.items.map(raw => {
          const item = localizeColleague(raw, t);
          const material = workMaterial(item, scope.workspaceId);
          return <SourceRow key={item.id} title={item.goal} checked={selected.some(value => value.key === material.id)} disabled={saving} onChecked={checked => toggle(material, checked)}><EmployeeSourceChatLink source={item.sourceChat} workspaceId={scope.workspaceId} />{item.taskHref && <ResourceActionLink to={item.taskHref}>{t("chat.myAiPage.viewJobs")}</ResourceActionLink>}</SourceRow>;
        })}
      </SourceSection>
      <SourceSection title={t("employee.cultivation.sourceExperience")} pending={experience.isPending} error={experience.error} empty={experience.data?.items.length === 0} retry={() => void experience.refetch()} pagination={<CursorPagination page={experiencePaging.page} nextCursor={experience.data?.nextCursor} busy={saving || experience.isFetching} onPrevious={experiencePaging.previous} onNext={() => experiencePaging.next(experience.data?.nextCursor ?? "")} />} disabled={saving}>
        {experience.data?.items.map(raw => { const item = localizeColleague(raw, t); const material = experienceMaterial(item); return <SourceRow key={item.id} title={item.title} checked={selected.some(value => value.key === material.id)} disabled={saving || !item.content?.trim()} onChecked={checked => toggle(material, checked)}>{item.content && <p className="line-clamp-3 whitespace-pre-wrap text-xs text-muted-foreground">{item.content}</p>}</SourceRow>; })}
      </SourceSection>
      {api.listFeedback && <FeedbackSources scope={scope} employeeId={employeeId} list={api.listFeedback} selected={selected} toggle={toggle} saving={saving} />}
      {error !== undefined && <p role="alert" className="text-sm text-destructive">{colleagueFailure(error, t)}</p>}
    </div>
  </Dialog>;
}

function FeedbackSources({ scope, employeeId, list, selected, toggle, saving }: Pick<Props, "scope" | "employeeId"> & {
  list: NonNullable<ColleagueApi["listFeedback"]>;
  selected: Array<{ key: string }>;
  toggle: (material: EmployeeMaterial, checked: boolean) => void;
  saving: boolean;
}) {
  const { t } = useI18n();
  const [page, setPage] = useState(1);
  const [size, setSize] = useState(10);
  const feedback = useQuery({ queryKey: colleagueQueryKey(scope, "feedback", employeeId, page, size), queryFn: ({ signal }) => list({ ...scope, employeeId, page, size }, signal), retry: false });
  return <SourceSection title={t("employee.cultivation.sourceFeedback")} pending={feedback.isPending} error={feedback.error} empty={feedback.data?.items.length === 0} retry={() => void feedback.refetch()} page={page} total={feedback.data?.total ?? 0} onPage={setPage} pageSize={size} onSize={value => { setSize(value); setPage(1); }} disabled={saving}>
    {feedback.data?.items.map(item => { const material = feedbackMaterial(item); return <SourceRow key={item.id} title={item.content} checked={selected.some(value => value.key === material.id)} disabled={saving} onChecked={checked => toggle(material, checked)}><p className="text-xs text-muted-foreground">{item.authorUserId}</p></SourceRow>; })}
  </SourceSection>;
}

function feedbackMaterial(item: EmployeeFeedback): EmployeeMaterial {
  return { id: `feedback:${item.id}`, kind: "markdown", name: item.content.slice(0, 120), content: [`feedbackId: ${item.id}`, `employeeId: ${item.employeeId}`, item.sourceEmployeeId && `sourceEmployeeId: ${item.sourceEmployeeId}`, `authorUserId: ${item.authorUserId}`, item.workspaceId && `workspaceId: ${item.workspaceId}`, item.workRecordId && `workRecordId: ${item.workRecordId}`, `createdAt: ${item.createdAt}`, "", item.content].filter(Boolean).join("\n") };
}

function SourceSection({pagination, title, pending, error, empty, retry, children, page=1, total=0, onPage=()=>{}, pageSize=20, onSize=()=>{}, disabled }: { pagination?: ReactNode; title: string; pending: boolean; error: unknown; empty: boolean; retry: () => void; children: ReactNode; page?: number; total?: number; onPage?: (page: number) => void; pageSize?: number; onSize?: (size: number) => void; disabled: boolean }) {
  const { t } = useI18n();
  return <section className="grid gap-3" aria-label={title}><h3 className="text-sm font-semibold">{title}</h3>{pending ? <PageState kind="loading" title={t("employee.cultivation.loading")} /> : error ? <PageState kind="error" title={t("employee.cultivation.failed")} action={<Button variant="outline" onClick={retry}>{t("employee.cultivation.refresh")}</Button>} /> : empty ? <p className="text-sm text-muted-foreground">{t("employee.cultivation.noSources")}</p> : children}{(pagination || total > 5) && <fieldset disabled={disabled || pending}>{pagination ?? <CatalogPagination total={total} page={page} pageSize={pageSize} onPageChange={onPage} onPageSizeChange={onSize} />}</fieldset>}</section>;
}

function SourceRow({ title, checked, disabled, onChecked, children }: { pagination?: ReactNode; title: string; checked: boolean; disabled: boolean; onChecked: (checked: boolean) => void; children: ReactNode }) {
  return <article className="flex min-w-0 items-start gap-3 rounded-lg bg-surface-subtle p-3"><Checkbox aria-label={title} checked={checked} disabled={disabled} onCheckedChange={value => onChecked(value === true)} /><div className="grid min-w-0 flex-1 gap-2"><p className="break-words text-sm">{title}</p><div className="flex min-w-0 flex-wrap gap-2">{children}</div></div></article>;
}

function workMaterial(item: EmployeeWorkRecord, workspaceId: string): EmployeeMaterial {
  const source = item.sourceChat;
  return { id: `work:${item.id}`, kind: "markdown", name: item.goal.slice(0, 120), content: [`sourceId: ${item.id}`, `workspaceId: ${workspaceId}`, source && `conversationId: ${source.conversationId}`, source?.turnId && `turnId: ${source.turnId}`, source?.messageId && `messageId: ${source.messageId}`, item.taskHref && `source: ${item.taskHref}`, "", item.goal, item.contribution, ...item.details].filter(Boolean).join("\n") };
}

function experienceMaterial(item: Experience): EmployeeMaterial {
  return { id: `experience:${item.id}:${item.revision}`, kind: "markdown", name: item.title.slice(0, 120), content: [`sourceId: ${item.id}`, `revision: ${item.revision}`, `evidenceIds: ${item.evidenceRefs.join(", ")}`, "", item.title, item.content].filter(Boolean).join("\n") };
}
