import { useI18n } from "../components/use-i18n";
import { EmbeddingGatewaySettingsPage } from "./embedding-gateway-settings-page";

export function KnowledgeEmbeddingSettings({
  ownerId,
  visible = true,
}: {
  ownerId: string;
  visible?: boolean;
}) {
  const { t } = useI18n();
  return (
    <EmbeddingGatewaySettingsPage
      key={ownerId}
      embedded
      mode="settings"
      visible={visible}
      retainServiceDrafts
      formAriaLabel={t("knowledgeAdmin.embedding")}
    />
  );
}
