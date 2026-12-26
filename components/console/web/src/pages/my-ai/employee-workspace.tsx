import type { ReactNode } from "react";
import { activeEdition } from "../../edition";
import { useI18n } from "../../components/use-i18n";
import { PageState } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { Tabs, TabsContent } from "../../components/ui/tabs";
import { EmployeeEditorBody, EmployeeEditorNavigation, useEmployeeEditorSections } from "../../components/employee/employee-editor-layout";

export type EmployeeEditorTab = "teach" | "mcp" | "training" | "trial";

/** 创建与已创建员工共用同一配置工作面。 */
export function EmployeeWorkspace({
  tab,
  onTab,
  teach,
  mcp,
  training,
  trial,
}: {
  tab: EmployeeEditorTab;
  onTab: (tab: EmployeeEditorTab) => void;
  teach: ReactNode;
  mcp: ReactNode;
  training: ReactNode;
  trial: ReactNode;
}) {
  const { t } = useI18n();
  const sections = useEmployeeEditorSections("detail");
  const trainingEnabled = activeEdition().capabilities.employeeAutonomousTraining;
  const activeTab = !trainingEnabled && tab === "training" ? "teach" : tab;
  return (
    <Tabs value={activeTab} onValueChange={value => onTab(value as EmployeeEditorTab)} className="min-w-0">
      <EmployeeEditorNavigation items={sections} active={activeTab} label={t("employee.platform.detailTabs")} />
      <EmployeeEditorBody>
        <TabsContent value="teach" className="min-w-0">{teach}</TabsContent>
        <TabsContent value="mcp" className="min-w-0">{mcp}</TabsContent>
        {trainingEnabled && <TabsContent value="training" className="min-w-0">{training}</TabsContent>}
        <TabsContent value="trial" className="min-w-0">{trial}</TabsContent>
      </EmployeeEditorBody>
    </Tabs>
  );
}

/** 主线程培养组件未接入前的真实兜底：进入现有训练流程或说明权限边界。 */
export function EmployeeCultivationFallback({
  canTrain,
  hasEmployee,
  onStartTraining,
  onHire,
}: {
  canTrain: boolean;
  hasEmployee: boolean;
  onStartTraining?: () => void;
  onHire?: () => void;
}) {
  const { t } = useI18n();
  if (!hasEmployee) {
    return <PageState kind="empty" title={t("employee.platform.cultivation.hireFirst")} description={t("employee.platform.cultivation.hireFirstHint")} action={onHire ? <Button onClick={onHire}>{t("employee.platform.cultivation.start")}</Button> : undefined} />;
  }
  if (!canTrain) {
    return <PageState kind="empty" title={t("employee.platform.cultivation.unavailableTitle")} description={t("employee.platform.cultivation.unavailableHint")} />;
  }
  return <PageState kind="empty" title={t("employee.platform.cultivation.emptyTitle")} description={t("employee.platform.cultivation.emptyHint")} action={onStartTraining ? <Button onClick={onStartTraining}>{t("employee.platform.cultivation.startTraining")}</Button> : undefined} />;
}

export function EmployeeTrialPanel({ hasEmployee, onOpenWork }: { hasEmployee: boolean; onOpenWork?: () => void }) {
  const { t } = useI18n();
  return <PageState kind="empty" title={t("employee.platform.trial.title")} description={t(hasEmployee ? "employee.platform.trial.hint" : "employee.platform.trial.readOnly")} action={hasEmployee && onOpenWork ? <Button variant="outline" onClick={onOpenWork}>{t("employee.platform.trial.openWork")}</Button> : undefined} />;
}
