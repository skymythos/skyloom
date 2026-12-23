import { CheckCircle2, CircleHelp, Clock3, LoaderCircle, XCircle } from "lucide-react";
import { useI18n } from "../../components/use-i18n";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../components/ui/table";
import { ResourceActionLink } from "../../components/resource-actions";
import { EmployeeSourceChatLink } from "../../components/employee/employee-source-chat-link";
import { localizeColleague } from "../../lib/i18n/chat-colleague-projection";
import type { MessageKey } from "../../lib/i18n";
import type { EmployeeWorkRecord } from "../../store/colleague-store";

const outcomes = {
  success: { label: "employee.overview.executionSuccess", icon: CheckCircle2, className: "text-success" },
  failed: { label: "employee.overview.executionFailed", icon: XCircle, className: "text-destructive" },
  failure: { label: "employee.overview.executionFailed", icon: XCircle, className: "text-destructive" },
  running: { label: "employee.overview.executionRunning", icon: LoaderCircle, className: "text-info" },
  pending: { label: "employee.overview.executionPending", icon: Clock3, className: "text-muted-foreground" },
  queued: { label: "employee.overview.executionPending", icon: Clock3, className: "text-muted-foreground" },
  cancelled: { label: "employee.overview.executionCancelled", icon: XCircle, className: "text-muted-foreground" },
} satisfies Record<string, { label: MessageKey; icon: typeof CheckCircle2; className: string }>;

function WorkOutcome({ status }: { status: string }) {
  const { t } = useI18n();
  const presentation = Object.hasOwn(outcomes, status) ? outcomes[status as keyof typeof outcomes] : undefined;
  const Icon = presentation?.icon ?? CircleHelp;
  return <span className="inline-flex max-w-full items-start gap-1.5 text-xs leading-5">
    <Icon aria-hidden="true" className={`mt-0.5 size-4 shrink-0 ${presentation?.className ?? "text-muted-foreground"}`} />
    <span className="min-w-0 break-words">{t(presentation?.label ?? "employee.overview.executionUnknown")}
      {!presentation && status && <span className="block break-all text-muted-foreground">{status}</span>}
    </span>
  </span>;
}

/** 执行结果仅作展示投影；来源消息与独立工作继续使用各自的真实链接。 */
export function EmployeeOverviewRecords({ items, workspaceId }: { items: EmployeeWorkRecord[]; workspaceId: string }) {
  const { t, formatDateTime } = useI18n();
  return <Table aria-label={t("employee.overview.coordinatedWork")} className="min-w-xl table-fixed text-xs">
    <TableHeader><TableRow>
      <TableHead scope="col">{t("employee.overview.workColumn")}</TableHead>
      <TableHead scope="col" className="w-28">{t("employee.overview.statusColumn")}</TableHead>
      <TableHead scope="col" className="w-40">{t("employee.overview.timeColumn")}</TableHead>
      <TableHead scope="col" className="w-44">{t("employee.overview.sourceColumn")}</TableHead>
    </TableRow></TableHeader>
    <TableBody>{items.map(item => localizeColleague(item, t)).map(record => <TableRow key={record.id}>
      <TableCell className="whitespace-normal py-4 align-top">
        <p className="break-words font-medium [overflow-wrap:anywhere]">{record.goal}</p>
        {record.contribution && <p className="mt-1 break-words text-muted-foreground [overflow-wrap:anywhere]">{record.contribution}</p>}
      </TableCell>
      <TableCell className="whitespace-normal py-4 align-top"><WorkOutcome status={record.status} /></TableCell>
      <TableCell className="whitespace-normal py-4 align-top tabular-nums text-muted-foreground">
        {record.deliveredAt ? <time dateTime={record.deliveredAt}>{formatDateTime(record.deliveredAt)}</time> : t("employee.overview.timeUnavailable")}
      </TableCell>
      <TableCell className="whitespace-normal py-2 align-top">
        <div className="flex flex-wrap items-start gap-1">
          {record.sourceChat?.conversationId ? <EmployeeSourceChatLink source={record.sourceChat} workspaceId={workspaceId} /> : <p className="py-2 text-muted-foreground">{t("employee.overview.sourceUnavailable")}</p>}
          {record.taskHref && <ResourceActionLink to={record.taskHref}>{t("chat.myAiPage.viewJobs")}</ResourceActionLink>}
          {!record.sourceChat?.conversationId && record.href && record.href !== record.taskHref && <ResourceActionLink to={record.href}>{t("skybot.settings.viewSourceWork")}</ResourceActionLink>}
        </div>
      </TableCell>
    </TableRow>)}</TableBody>
  </Table>;
}
