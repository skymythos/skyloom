import type { ReactNode } from "react";
import { Check } from "lucide-react";
import { activeEdition } from "../../edition";
import { TabsList, TabsTrigger } from "../ui/tabs";
import { useI18n } from "../use-i18n";

type EmployeeEditorSectionID = "teach" | "mcp" | "training" | "trial";

export interface EmployeeEditorSection {
  id: EmployeeEditorSectionID;
  title: string;
  description: string;
}

/** 创建与已创建员工共用的配置工作面；创建按定义 → 系统接入 → 验收排列，详情按定义 → 系统接入 → 经验训练排列。 */
export function useEmployeeEditorSections(order: "detail" | "creation"): EmployeeEditorSection[] {
  const { t } = useI18n();
  const sections: Record<EmployeeEditorSectionID, EmployeeEditorSection> = {
    teach: { id: "teach", title: t("employee.platform.editor.teach"), description: t("employee.platform.editor.teachHint") },
    mcp: { id: "mcp", title: t("employee.platform.editor.mcp"), description: t("employee.platform.editor.mcpHint") },
    training: { id: "training", title: t("employee.platform.editor.training"), description: t("employee.platform.editor.trainingHint") },
    trial: { id: "trial", title: t("employee.platform.editor.trial"), description: t("employee.platform.editor.trialHint") },
  };
  if (order === "creation") {
    return [sections.teach, sections.mcp, sections.trial];
  }
  return activeEdition().capabilities.employeeAutonomousTraining
    ? [sections.teach, sections.mcp, sections.training]
    : [sections.teach, sections.mcp];
}

export function EmployeeEditorNavigation({
  items,
  active,
  creation = false,
  canTrial = true,
  label,
}: {
  items: EmployeeEditorSection[];
  active: string;
  creation?: boolean;
  canTrial?: boolean;
  label: string;
}) {
  const { t } = useI18n();
  if (!creation) {
    return (
      <TabsList variant="underline" aria-label={label} className="mb-6 w-full justify-start gap-6">
        {items.map((item, index) => (
          <TabsTrigger key={item.id} value={item.id} variant="underline" className="gap-2">
            <span className={`grid size-5 shrink-0 place-items-center rounded-full text-2xs font-semibold ${active === item.id ? "bg-console-action-fill text-accent-foreground" : "bg-surface-subtle text-muted-foreground"}`}>
              {index + 1}
            </span>
            <span className="text-sm">{item.title}</span>
          </TabsTrigger>
        ))}
      </TabsList>
    );
  }
  return (
    <TabsList variant="underline" aria-label={label} className={`mb-8 grid w-full gap-4 ${items.length === 3 ? "grid-cols-3" : "grid-cols-4"}`}>
      {items.map((item, index) => (
        <TabsTrigger key={item.id} value={item.id} variant="underline" disabled={creation && item.id === "trial" && !canTrial} className="h-auto justify-start gap-3 whitespace-normal pb-4 pt-1 text-left">
          <span className={`grid size-7 shrink-0 place-items-center rounded-full ${active === item.id ? "bg-console-action-fill text-accent-foreground" : "bg-surface-subtle text-muted-foreground"}`}>
            {creation && items.findIndex(entry => entry.id === active) > index ? <Check className="size-4" /> : index + 1}
          </span>
          <span className="min-w-0">
            <span className="text-sm">{item.title}{creation && item.id === "trial" && <span className="ml-2 font-normal text-muted-foreground">{t("employee.platform.editor.optional")}</span>}</span>
            <span className="mt-1 block text-xs font-normal leading-5 text-muted-foreground">{item.description}</span>
          </span>
        </TabsTrigger>
      ))}
    </TabsList>
  );
}

export function EmployeeEditorBody({ children, workbench = false }: { children: ReactNode; workbench?: boolean }) {
  return <div data-slot="employee-editor-layout" className={workbench ? "min-h-0 min-w-0 flex-1 overflow-y-auto" : "min-w-0"}>{children}</div>;
}
