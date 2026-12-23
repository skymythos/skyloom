import type { ReactNode } from "react";
import github from "./github.svg";
import githubDark from "./github-dark.svg";
import gitlab from "./gitlab.svg";
import linear from "./linear.svg";
import jira from "./jira.svg";
import notion from "./notion.svg";
import notionDark from "./notion-dark.svg";
import context7 from "./context7.png";
import wecom from "./wecom.png";
import dingtalk from "./dingtalk.png";
import { BrandIconFromMap, loginBrands, type ConnectorBrandAsset } from "./login-brands";

const brands: Record<string, ConnectorBrandAsset> = {
  ...loginBrands,
  github: { light: github, dark: githubDark },
  gitlab: { light: gitlab },
  linear: { light: linear },
  jira: { light: jira },
  notion: { light: notion, dark: notionDark },
  context7: { light: context7 },
  wecom: { light: wecom },
  dingtalk: { light: dingtalk },
};

/** 只按服务提供方标识匹配品牌，未知或自定义服务保留调用方的通用图标。 */
export function ConnectorBrandIcon(props: { provider?: string; fallback: ReactNode; className?: string }) {
  return BrandIconFromMap(brands, props);
}
