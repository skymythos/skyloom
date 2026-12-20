import { ChevronDown } from "lucide-react";
import { PageSection } from "../../components/product/page";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../../components/ui/disclosure";
import { useI18n } from "../../components/use-i18n";
import type { FormationSource } from "../../store/colleague-store";
import { formationSourceAvailability, formationSourceKey } from "./formation-sources";

export function FormationSourceDetails({ sources }: { sources: FormationSource[] }) {
  const { t } = useI18n();
  const stateKeys = { active: "formationFlow.activeSource", candidate: "formationFlow.needs_validation", excluded: "formationFlow.excluded", counterexample: "formationFlow.counterexample" } as const;
  return <PageSection title={t("formationFlow.selectedSources")}>
    {!sources.length && <p className="text-xs text-muted-foreground">{t("formationFlow.missingSource")}</p>}
    <ul className="divide-y divide-border">{sources.map(source => <li key={formationSourceKey(source)}>
      <DisclosureRoot>
        <DisclosureTrigger className="group flex w-full min-w-0 items-center justify-between gap-3 rounded-sm py-3 text-left outline-none focus-visible:ring-3 focus-visible:ring-focus-soft">
          <span className="min-w-0"><span className="block break-words text-xs font-medium">{source.employeeName} · {source.title}</span><span className="mt-1 block text-xs text-muted-foreground">{t("formationFlow.sourceVersion", { revision: source.revision })} · {(source.available ? t(stateKeys[source.state]) : formationSourceAvailability(source, t))} · {t("formationFlow.sourceScope")}: {t(source.projectId ? "formationFlow.projectScope" : source.workspaceId ? "formationFlow.workspaceScope" : "formationFlow.personalScope")}{source.projectId ? ` · ${source.projectId}` : ""}</span></span><ChevronDown className="size-4 shrink-0 transition-transform group-data-[state=open]:rotate-180" aria-hidden="true" />
        </DisclosureTrigger>
        <DisclosureContent><p className="mb-3 whitespace-pre-wrap break-words text-xs leading-5 text-muted-foreground">{source.content}</p></DisclosureContent>
      </DisclosureRoot>
    </li>)}</ul>
  </PageSection>;
}
