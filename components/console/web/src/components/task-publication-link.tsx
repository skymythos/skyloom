import { ExternalLink, GitPullRequest } from "lucide-react";
import type { TaskSnapshot } from "../lib/types";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

export function TaskPublicationLink({ publication }: { publication: TaskSnapshot["mergeRequest"] }) {
  const { t } = useI18n();
  if (!publication) return null;
  const kind = publication.provider === "github" ? "PR" : "MR";
  return (
    <Button asChild variant="outline" className="shrink-0" data-slot="task-publication-link">
      <a
        href={publication.url}
        target="_blank"
        rel="noreferrer"
        aria-label={t("workflow.worknodeInspector.openValueValue", { value1: kind, value2: publication.number })}
      >
        <GitPullRequest size={14} />
        {kind} #{publication.number}
        <ExternalLink size={12} />
      </a>
    </Button>
  );
}
