import { ManagedAgentDraftSummary } from "./managed-agent-draft-summary";
import type { ReactNode } from "react";
import type { AutopilotManagedAgent } from "../../../api/generated/models";
import { Button } from "../../ui/button";
import { useI18n } from "../../use-i18n";
import { EmployeeEditorBody, EmployeeEditorNavigation, type EmployeeEditorSection } from "../../employee/employee-editor-layout";
import { Tabs, TabsContent } from "../../ui/tabs";

export type WizardStep = "teach" | "mcp" | "trial";

export function ManagedAgentWizard({
  draft, step, setStep, definition, mcp, deployment, feedback, actions,
}: {
  draft: AutopilotManagedAgent;
  step: WizardStep;
  setStep: (step: WizardStep) => void;
  definition: ReactNode;
  mcp: ReactNode;
  deployment: ReactNode;
  feedback: ReactNode;
  actions: ReactNode;
}) {
  const { t } = useI18n();
  const sections: EmployeeEditorSection[] = [
    { id: "teach", title: t("autopilot.editor.step1Title"), description: t("autopilot.editor.step1Desc") },
    { id: "mcp", title: t("autopilot.editor.step2Title"), description: t("autopilot.editor.step2Desc") },
    { id: "trial", title: t("autopilot.editor.step3Title"), description: t("autopilot.editor.step3Desc") },
  ];

  return (
    <div className="grid gap-6">
      <Tabs value={step} onValueChange={(v) => setStep(v as WizardStep)}>
        <EmployeeEditorNavigation items={sections} active={step} label={t("autopilot.agents.title")} />
        <EmployeeEditorBody>
          <TabsContent value="teach" className="grid gap-4">
            {definition}
          </TabsContent>
          <TabsContent value="mcp">
            {mcp}
          </TabsContent>
          <TabsContent value="trial">
            {deployment}
          </TabsContent>
        </EmployeeEditorBody>
      </Tabs>

      {feedback}
      <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-4">
        <ManagedAgentDraftSummary draft={draft} />
        <div className="flex flex-wrap items-center gap-2">
          {step !== "teach" && (
            <Button
              type="button"
              variant="ghost"
              onClick={() => setStep(step === "trial" ? "mcp" : "teach")}
            >
              {t("autopilot.editor.prevStep")}
            </Button>
          )}
          {step !== "trial" && (
            <Button
              type="button"
              variant="outline"
              onClick={() => setStep(step === "teach" ? "mcp" : "trial")}
            >
              {t("autopilot.editor.nextStep")}
            </Button>
          )}
          {actions}
        </div>
      </div>
    </div>
  );
}
