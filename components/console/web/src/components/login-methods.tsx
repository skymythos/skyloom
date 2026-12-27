import { type ReactNode } from "react";
import type { EnterpriseProviderStatus } from "../lib/types";
import { EnterpriseLoginTabs } from "./enterprise-login-tabs";

export type ActiveQRLogin = {
  id: string;
  authorizationUrl: string;
  expiresAt: string;
  expired?: boolean;
};

type LoginMethodsProps = {
  passwordForm: ReactNode;
  enterpriseProvider: EnterpriseProviderStatus | null;
  organizationId: string;
  returnTo: string;
  qrLogin?: ActiveQRLogin | null;
  qrPending: boolean;
  qrError: unknown;
  onQRLogin: () => void;
  onCancelQRLogin?: () => void;
  onMethodChange?: (method: "enterprise" | "password") => void;
};

/** 只有已实现的企业提供方才能进入企业 OAuth/扫码链路。 */
export function isEnterpriseLoginProvider(provider: EnterpriseProviderStatus) {
  return ["lark", "feishu", "slack", "wecom", "dingtalk"].includes(provider.id)
    && provider.active === true && (provider.loginEnabled ?? provider.enabled);
}

export function LoginMethods(props: LoginMethodsProps) {
  const provider = props.enterpriseProvider;
  if (!provider) return props.passwordForm;

  return (
    <EnterpriseLoginTabs
      passwordForm={props.passwordForm}
      provider={provider}
      organizationId={props.organizationId}
      returnTo={props.returnTo}
      qrLogin={props.qrLogin}
      qrPending={props.qrPending}
      qrError={props.qrError}
      onQRLogin={props.onQRLogin}
      onCancelQRLogin={props.onCancelQRLogin}
      onMethodChange={props.onMethodChange}
    />
  );
}
