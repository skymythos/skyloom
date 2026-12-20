import { useI18n } from "./use-i18n";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "./ui/select";

export type RoleWorkIntent = "discussion" | "assignment" | "change";

export function RoleWorkIntentControl({ value, onChange, busy, requirementRevision }: {
  value: RoleWorkIntent;
  onChange: (value: RoleWorkIntent) => void;
  busy: boolean;
  requirementRevision?: number;
}) {
  const { t } = useI18n();
  return <div className="mb-2 grid gap-1 text-xs text-muted-foreground">
    <Select value={value} onValueChange={(next) => onChange(next as RoleWorkIntent)} disabled={busy}>
      <SelectTrigger aria-label={t("chat.roleWorkIntent.memberInputPurpose")}><SelectValue /></SelectTrigger>
      <SelectContent>
        <SelectItem value="discussion">{t("chat.roleWorkIntent.communicateWithMembers")}</SelectItem>
        <SelectItem value="assignment" disabled={!requirementRevision}>{t("chat.roleWorkIntent.arrangeCurrentWork")}</SelectItem>
        <SelectItem value="change" disabled={!requirementRevision}>{t("chat.roleWorkIntent.modifyCurrentJobRequirements")}</SelectItem>
      </SelectContent>
    </Select>
    <p>{value === "discussion" ? t("chat.roleWorkIntent.communicationRemainsInMemberSessions") : value === "change" ? t("chat.roleWorkIntent.theCurrentRequirementVersionWillBeUpdated", { value1: String(requirementRevision ?? t("chat.roleWorkIntent.toBeVerified")) }) : t("chat.roleWorkIntent.theResultsAreHandedBackToFusion")}</p>
  </div>;
}
