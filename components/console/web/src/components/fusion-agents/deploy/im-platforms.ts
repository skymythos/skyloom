import type { MessageKey } from "../../../lib/i18n";
import type { EnterpriseProvider } from "../../../lib/types";

export type IMPlatform = {
  id: EnterpriseProvider;
  labelKey: MessageKey;
  fields: readonly { key: string; labelKey: MessageKey; placeholder?: string; secret?: boolean }[];
};

export const IM_PLATFORMS: readonly IMPlatform[] = [
  {
    id: "feishu",
    labelKey: "autopilot.im.provider.feishu",
    fields: [
      { key: "appId", labelKey: "autopilot.im.field.appId" },
      { key: "appSecret", labelKey: "autopilot.im.field.appSecret", secret: true },
    ],
  },
  {
    id: "lark",
    labelKey: "autopilot.im.provider.lark",
    fields: [
      { key: "appId", labelKey: "autopilot.im.field.appId" },
      { key: "appSecret", labelKey: "autopilot.im.field.appSecret", secret: true },
    ],
  },
  {
    id: "slack",
    labelKey: "autopilot.im.provider.slack",
    fields: [
      { key: "appId", labelKey: "autopilot.im.field.appId" },
      { key: "botToken", labelKey: "autopilot.im.field.botToken", placeholder: "xoxb-...", secret: true },
      { key: "appToken", labelKey: "autopilot.im.field.appToken", placeholder: "xapp-...", secret: true },
      { key: "signingSecret", labelKey: "autopilot.im.field.signingSecret", secret: true },
    ],
  },
  {
    id: "wecom",
    labelKey: "autopilot.im.provider.wecom",
    fields: [
      { key: "botId", labelKey: "autopilot.im.field.botId" },
      { key: "secret", labelKey: "autopilot.im.field.secret", secret: true },
    ],
  },
  {
    id: "dingtalk",
    labelKey: "autopilot.im.provider.dingtalk",
    fields: [
      { key: "appKey", labelKey: "autopilot.im.field.appKey" },
      { key: "appSecret", labelKey: "autopilot.im.field.appSecret", secret: true },
      { key: "robotCode", labelKey: "autopilot.im.field.robotCode" },
    ],
  },
];
