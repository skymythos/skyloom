import { useI18n } from "../components/use-i18n";
import { PageSection } from "../components/product/page";
import { AccountIdentityLinkSection } from "./account-identity-link-section";
import { AccountPasswordSection } from "./account-password-section";

export function AccountLoginMethodsSection({ passwordBlocked = false }: { passwordBlocked?: boolean }) {
  const { t } = useI18n();
  return <PageSection title={t("account.loginMethods")} description={t("account.loginMethodsDescription")}>
    <div className="divide-y divide-border">
      <AccountPasswordSection blocked={passwordBlocked} />
      <AccountIdentityLinkSection blocked={passwordBlocked} />
    </div>
  </PageSection>;
}
