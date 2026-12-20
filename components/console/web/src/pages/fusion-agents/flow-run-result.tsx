import type { UseQueryResult } from "@tanstack/react-query";
import { PageSection } from "../../components/product/page";
import { QueryState } from "../../components/query-state";
import { RunStatusText } from "../../components/fusion-agents/primitives";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { useI18n } from "../../components/use-i18n";
import type { RunDetail } from "../../lib/fusion-agents/contract";
import { useWaits } from "../../lib/fusion-agents/api-context";
import { runText } from "../../lib/fusion-agents/run-projection";
import { RunStepsSection } from "./run-steps-section";
import { RunResultText } from "./run-output-view";
import { ArtifactRow, WaitActions } from "./run-pages";

export function FlowRunResult({ query, started, changed }: { query: UseQueryResult<RunDetail, Error>; started: boolean; changed: boolean }) {
  const { t } = useI18n();
  const run = query.data;
  const waits = useWaits(run?.status === "waiting");
  const errorsOnly = query.isError && Boolean(run);
  return <PageSection><Tabs defaultValue="result" className="min-w-0">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <TabsList variant="underline" aria-label={t("automation.run.details")}><TabsTrigger variant="underline" value="result">{t("automation.run.result")}</TabsTrigger><TabsTrigger variant="underline" value="nodes">{t("automation.run.nodes")}</TabsTrigger><TabsTrigger variant="underline" value="raw">{t("automation.run.raw")}</TabsTrigger></TabsList>
      {run && <div className="flex items-center gap-3 text-xs">{changed && <span className="text-muted-foreground">{t("automation.run.changed")}</span>}<span role="status" aria-live="polite" aria-atomic="true"><RunStatusText status={run.status} /></span></div>}
    </div>
    {started ? <QueryState query={query} isEmpty={false} empty={{ title: t("automation.run.idle") }}>
      {run && <>
        {errorsOnly && <QueryState query={{ ...query, data: undefined }} isEmpty={false} empty={{ title: "" }}>{null}</QueryState>}
        <TabsContent value="result" className="min-h-40 py-6"><div className="grid gap-4">
          <div role={run.status === "failed" ? "alert" : undefined}><RunResultText text={runText(t, run.conclusion)} /></div>
          {run.status === "waiting" && <QueryState query={waits} isEmpty={false} empty={{ title: "" }}>{(waits.data ?? []).filter((wait) => wait.runId === run.id).map((wait) => <div key={wait.id} className="grid gap-2"><p className="text-sm">{wait.title}</p><WaitActions wait={wait} /></div>)}</QueryState>}
          {run.artifacts.map((artifact) => <ArtifactRow key={artifact.file.uri} runId={run.id} artifact={artifact} located={false} />)}
        </div></TabsContent>
        <TabsContent value="nodes" className="py-4"><RunStepsSection steps={run.steps} embedded /></TabsContent>
        <TabsContent value="raw" className="py-4"><pre className="max-h-72 overflow-auto rounded-md bg-muted/40 p-4 font-mono text-xs leading-6" aria-label={t("automation.run.raw")}>{JSON.stringify(run, null, 2)}</pre></TabsContent>
      </>}
    </QueryState> : ["result", "nodes", "raw"].map((tab) => <TabsContent key={tab} value={tab} className="min-h-40 py-6 text-sm text-muted-foreground">{t("automation.run.idle")}</TabsContent>)}
  </Tabs></PageSection>;
}
