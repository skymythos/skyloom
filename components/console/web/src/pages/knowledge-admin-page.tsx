import { useCurrentIdentity } from "../lib/auth-api";
import { useI18n } from "../components/use-i18n";
import {
  PageColumn,
  PageFrame,
  PageHeader,
  PageState,
} from "../components/product/page";
import {
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from "../components/ui/tabs";
import { KnowledgeEmbeddingSettings } from "./knowledge-admin-embedding";
import { useKnowledgeNavigation } from "./knowledge-admin-common";
import { KnowledgeCatalog } from "./knowledge-admin-catalog";
import { KnowledgeBaseDetails } from "./knowledge-admin-reader";

export function KnowledgeAdminPage() {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  const { params, change } = useKnowledgeNavigation();
  if (identity.isPending)
    return (
      <PageFrame>
        <PageState kind="loading" title={t("common.loading")} />
      </PageFrame>
    );
  const admin = identity.data?.platformRole
    ? identity.data.platformRole === "admin"
    : Boolean(identity.data?.isAdmin || identity.data?.isSystemAdmin);
  if (!admin || !identity.data)
    return (
      <PageFrame>
        <PageState kind="error" title={t("knowledgeAdmin.denied")} />
      </PageFrame>
    );
  const tab =
    params.get("knowledgeTab") === "embedding" ? "embedding" : "overview";
  return (
    <PageFrame data-slot="knowledge-admin-page">
      <PageColumn variant="settings">
        <PageHeader
          title={t("knowledgeAdmin.title")}
          description={t("knowledgeAdmin.description")}
        />
        <Tabs
          value={tab}
          activationMode="manual"
          onValueChange={(next) => change({ knowledgeTab: next })}
        >
          <TabsList
            variant="underline"
            className="mb-5 w-full justify-start"
            aria-label={t("knowledgeAdmin.tabs")}
          >
            <TabsTrigger variant="underline" value="overview">
              {t("knowledgeAdmin.overview")}
            </TabsTrigger>
            <TabsTrigger variant="underline" value="embedding">
              {t("knowledgeAdmin.embedding")}
            </TabsTrigger>
          </TabsList>
          <TabsContent value="overview" forceMount hidden={tab !== "overview"}>
            <KnowledgeOverview ownerId={identity.data.userId} />
          </TabsContent>
          <TabsContent
            value="embedding"
            forceMount
            hidden={tab !== "embedding"}
          >
            <KnowledgeEmbeddingSettings
              ownerId={identity.data.userId}
              visible={tab === "embedding"}
            />
          </TabsContent>
        </Tabs>
      </PageColumn>
    </PageFrame>
  );
}

function KnowledgeOverview({ ownerId }: { ownerId: string }) {
  const { params } = useKnowledgeNavigation();
  const baseId = params.get("knowledgeBase") ?? "";
  if (baseId)
    return (
      <KnowledgeBaseDetails
        key={`${ownerId}:${baseId}`}
        ownerId={ownerId}
        baseId={baseId}
      />
    );
  return <KnowledgeCatalog ownerId={ownerId} />;
}
