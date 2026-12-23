import { useI18n } from "./use-i18n";
export function RoleAgentNativeInfo() {
  const { t } = useI18n();
  return (
    <section
      className="mt-4 rounded-xl bg-surface-subtle p-3"
      aria-label={t("chat.roleAgentNativeInfo.nativeSubagent")}
    >
      <h3 className="text-xs font-semibold">{t("chat.roleAgentNativeInfo.nativeSubagent")}</h3>
      <p className="mt-1 text-xs leading-5 text-muted-foreground">
        {t("chat.roleAgentNativeInfo.scheduledByTheOwningCLIAndRetained")}</p>
    </section>
  );
}
