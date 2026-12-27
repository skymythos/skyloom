import type { ReactNode } from "react";
import { useConsolePreferences } from "../../components/console-preferences";
import { cn } from "../../lib/utils";
import lark from "./lark.png";
import slack from "./slack.svg";
import wecom from "./wecom.png";
import dingtalk from "./dingtalk.png";

export type ConnectorBrandAsset = { light: string; dark?: string };

export const loginBrands: Record<string, ConnectorBrandAsset> = {
  lark: { light: lark },
  feishu: { light: lark },
  slack: { light: slack },
  wecom: { light: wecom },
  dingtalk: { light: dingtalk },
};

/** 只按服务提供方映射渲染品牌图标，供登录页轻量入口与全量连接器映射复用。 */
export function BrandIconFromMap(
  registry: Record<string, ConnectorBrandAsset>,
  { provider, fallback, className }: { provider?: string; fallback: ReactNode; className?: string },
) {
  const { resolvedTheme } = useConsolePreferences();
  const brand = provider && Object.hasOwn(registry, provider) ? registry[provider] : undefined;
  if (!brand) return fallback;
  return <img src={resolvedTheme === "dark" ? brand.dark ?? brand.light : brand.light} alt="" aria-hidden="true" className={cn("size-4.5 object-contain", className)} />;
}

/** 登录页只渲染企业 OAuth/扫码支持的三方品牌图标，避免打包其余仓库与协作连接器静态资源。 */
export function EnterpriseLoginBrandIcon(props: { provider?: string; fallback: ReactNode; className?: string }) {
  return BrandIconFromMap(loginBrands, props);
}
