import { PageSearch, PageToolbar } from "./product/page";
import { Button } from "./ui/button";
import { SelectControl } from "./ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { useI18n } from "./use-i18n";
import type { ReactNode } from "react";
import type { KnowledgeCatalogLocation } from "../lib/knowledge-catalog";

export function KnowledgeCatalogFilters({ location, query, onQuery, onChange }: {
  location: KnowledgeCatalogLocation;
  query: string;
  onQuery: (value: string) => void;
  onChange: (change: Partial<KnowledgeCatalogLocation>) => void;
}) {
  const { t } = useI18n();
  return <PageToolbar>
    <PageSearch label={t("knowledge.searchLabel")} placeholder={t("knowledge.searchPlaceholder")}
      value={query} onChange={(event) => onQuery(event.target.value)} />
    {location.view === "all" && <SelectControl ariaLabel={t("knowledge.category")} placeholder={t("knowledge.categoryAll")} value={location.category} triggerClassName="w-40"
      options={[
        { value: "all", label: t("knowledge.categoryAll") },
        { value: "personal", label: t("knowledge.categoryPersonal") },
        { value: "team", label: t("knowledge.categoryTeam") },
      ]} onChange={(category) => onChange({ category: category as KnowledgeCatalogLocation["category"] })} />}
    <SelectControl ariaLabel={t("knowledge.activity")} placeholder={t("knowledge.activityAll")} value={location.activity} triggerClassName="w-40"
      options={[
        { value: "all", label: t("knowledge.activityAll") },
        { value: "recent", label: t("knowledge.recent") },
        { value: "favorites", label: t("knowledge.favorites") },
      ]} onChange={(activity) => onChange({ activity: activity as KnowledgeCatalogLocation["activity"] })} />
    {(query || location.category !== "all" || location.activity !== "all") && <Button variant="ghost"
      onClick={() => { onQuery(""); onChange({ query: "", category: "all", activity: "all" }); }}>
      {t("knowledge.knowledgePage.clearFilters")}
    </Button>}
  </PageToolbar>;
}

export function KnowledgeWorkspaceGroups({ location, onChange, children }: {
  location: KnowledgeCatalogLocation;
  onChange: (change: Partial<KnowledgeCatalogLocation>) => void;
  children: ReactNode;
}) {
  const { t } = useI18n();
  if (location.view !== "workspace") return children;
  return <Tabs value={location.group} onValueChange={(group) => onChange({ group: group as KnowledgeCatalogLocation["group"] })}>
    <TabsList variant="underline" aria-label={t("knowledge.workspaceGroup")}>
      <TabsTrigger variant="underline" value="owned">{t("knowledge.owned")}</TabsTrigger>
      <TabsTrigger variant="underline" value="shared">{t("knowledge.sharedWorkspaces")}</TabsTrigger>
    </TabsList>
    <TabsContent value={location.group} className="pt-4">{children}</TabsContent>
  </Tabs>;
}
