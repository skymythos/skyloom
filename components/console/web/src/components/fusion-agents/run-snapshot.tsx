import type { RunDetail, RunEnvironmentSnapshot, RunModelSnapshot } from "../../lib/fusion-agents/contract";
import { useEnvironments } from "../../lib/fusion-agents/api-context";
import type { MessageKey } from "../../lib/i18n";
import { PageSection } from "../product/page";
import { Disclosure } from "../ui/disclosure";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../ui/table";
import { useI18n } from "../use-i18n";

const SOURCE_LABEL: Record<string, MessageKey> = { workspace: "agents.runs.snapshot.source.workspace", platform: "agents.runs.snapshot.source.platform" };

function EnvironmentSnapshot({ snapshot, name }: { snapshot: RunEnvironmentSnapshot; name: string }) {
  const { t } = useI18n();
  const count = snapshot.capabilities.length;
  return (
    <Disclosure title={t("agents.runs.snapshot.environment", { name, revision: snapshot.revision })} meta={<span className="text-xs">{t("agents.runs.snapshot.capabilityCount", { count })}</span>}>
      {count === 0 ? <p className="text-xs text-muted-foreground">{t("agents.runs.snapshot.noCapabilities")}</p> : (
        <Table className="text-xs">
          <TableHeader><TableRow>
            <TableHead>{t("agents.runs.snapshot.kind")}</TableHead><TableHead>{t("agents.runs.snapshot.name")}</TableHead>
            <TableHead>{t("agents.runs.snapshot.ref")}</TableHead><TableHead>{t("agents.runs.snapshot.digest")}</TableHead>
          </TableRow></TableHeader>
          <TableBody>
            {snapshot.capabilities.map((c) => (
              <TableRow key={`${c.kind}/${c.ref}`}>
                <TableCell>{c.kind}</TableCell>
                <TableCell className="font-semibold">{c.name}</TableCell>
                <TableCell className="font-mono">{c.ref}</TableCell>
                <TableCell className="max-w-56 truncate font-mono text-muted-foreground" title={c.digest}>{c.digest}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </Disclosure>
  );
}

function ModelSnapshots({ models }: { models: RunModelSnapshot[] }) {
  const { t } = useI18n();
  return (
    <Disclosure title={t("agents.runs.snapshot.models")} meta={<span className="text-xs">{t("agents.runs.snapshot.modelCount", { count: models.length })}</span>}>
      <Table className="text-xs">
        <TableHeader><TableRow>
          <TableHead>{t("agents.runs.snapshot.ref")}</TableHead><TableHead>{t("agents.runs.snapshot.model")}</TableHead><TableHead>{t("agents.runs.snapshot.protocol")}</TableHead>
          <TableHead>{t("agents.runs.snapshot.gatewayRevision")}</TableHead><TableHead>{t("agents.runs.snapshot.credentialRevision")}</TableHead><TableHead>{t("agents.runs.snapshot.credentialSource")}</TableHead>
        </TableRow></TableHeader>
        <TableBody>
          {models.map((m) => (
            <TableRow key={m.ref}>
              <TableCell className="font-mono">{m.ref}</TableCell>
              <TableCell className="font-semibold">{m.model}</TableCell>
              <TableCell>{m.protocol}</TableCell>
              <TableCell className="tabular-nums">{m.gatewayRevision}</TableCell>
              <TableCell className="tabular-nums">{m.credentialRevision}</TableCell>
              <TableCell>{SOURCE_LABEL[m.credentialSource] ? t(SOURCE_LABEL[m.credentialSource]!) : m.credentialSource}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </Disclosure>
  );
}

/** 准入时冻结的环境能力和模型绑定，用折叠块展示 kind、name、ref、digest。 */
export function RunSnapshotSection({ run }: { run: RunDetail }) {
  const { t } = useI18n();
  const environments = useEnvironments().data ?? [];
  if (run.environments.length === 0 && run.models.length === 0) return null;
  return (
    <PageSection title={t("agents.runs.snapshot.title")} description={t("agents.runs.snapshot.hint")}>
      <div className="grid gap-2">
        {run.environments.map((e) => <EnvironmentSnapshot key={e.environmentId} snapshot={e} name={environments.find((x) => x.id === e.environmentId)?.name ?? e.environmentId} />)}
        {run.models.length > 0 && <ModelSnapshots models={run.models} />}
      </div>
    </PageSection>
  );
}
