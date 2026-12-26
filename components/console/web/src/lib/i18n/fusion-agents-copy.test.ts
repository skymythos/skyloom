import { existsSync, readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { messages } from "./catalog-source";
import { feedbackMessages } from "./feedback";
import { fusionAgentsCommonMessages } from "./fusion-agents-common";
import { fusionAgentsEnvironmentsMessages } from "./fusion-agents-environments";
import { fusionAgentsFeedbackMessages } from "./fusion-agents-feedback";
import { fusionAgentsFlowsMessages } from "./fusion-agents-flows";
import { fusionAgentsMergeMessages } from "./fusion-agents-merge";
import { fusionAgentsRunsMessages } from "./fusion-agents-runs";
import { fusionAgentsStepsMessages } from "./fusion-agents-steps";

/** 一条文案的全部文本：复数形式的文案有多个值。 */
const localeTexts = (value: string | Record<string, string>) => (typeof value === "string" ? [value] : Object.values(value));

/** 剥离路径、环境变量前缀与协议字面量，只保留面向用户的品牌文本。 */
function stripTechnicalFusionLiterals(text: string): string {
  return text
    .replace(/\/home\/fusion[^\s"']*/g, "")
    .replace(/\.fusion[^\s"']*/g, "")
    .replace(/fusion_managed_role/g, "")
    .replace(/fusion-capability:\/\//g, "")
    .replace(/fusion-field-draft/g, "")
    .replace(/fusion\.io\/v1alpha1/g, "")
    .replace(/FUSION_[A-Z0-9_]*/g, "")
    .replace(/X-Fusion-[A-Za-z-]+/g, "")
    .replace(/fusion_[a-z0-9_]+/g, "");
}

const catalogs = { ...feedbackMessages, ...fusionAgentsCommonMessages, ...fusionAgentsEnvironmentsMessages, ...fusionAgentsFeedbackMessages, ...fusionAgentsFlowsMessages, ...fusionAgentsMergeMessages, ...fusionAgentsRunsMessages, ...fusionAgentsStepsMessages };

describe("Fusion Agents copy", () => {
  it("uses no contractions in English (ASD-STE100)", () => {
    const contracted = Object.entries(catalogs).filter(([, value]) => localeTexts(value.en).some((text) => /n['’]t\b/i.test(text))).map(([key]) => key);
    expect(contracted).toEqual([]);
  });

  it("calls a resume “恢复运行” everywhere", () => {
    expect(fusionAgentsCommonMessages["agents.action.resume"]["zh-CN"]).toBe("恢复运行");
    expect(fusionAgentsFeedbackMessages["agents.feedback.resumed"]["zh-CN"]).toBe("已恢复运行");
    expect(fusionAgentsFeedbackMessages["agents.feedback.resumeFailed"]["zh-CN"]).toBe("没能恢复运行");
  });

  it("ends every English hint for missing secondary data with a period", () => {
    const hints = Object.entries(fusionAgentsFeedbackMessages).filter(([key]) => key.startsWith("agents.degraded.") || key === "agents.flows.webhookLoadFailed");
    expect(hints.filter(([, value]) => !localeTexts(value.en).every((text) => text.endsWith("."))).map(([key]) => key)).toEqual([]);
  });

  it("uses SkyMythos rather than legacy Fusion brand names in user-facing copy", () => {
    const offenders = Object.entries(messages).flatMap(([key, entry]) => {
      const zh = localeTexts(entry["zh-CN"]).map(stripTechnicalFusionLiterals);
      const en = localeTexts(entry.en).map(stripTechnicalFusionLiterals);
      return [
        zh.some((text) => /\bfusion\b/i.test(text)) ? `${key}:zh-CN` : null,
        en.some((text) => /\bfusion\b/i.test(text)) ? `${key}:en` : null,
      ].filter((item): item is string => item !== null);
    });
    expect(offenders).toEqual([]);
  });

  it("uses 能力市场 / Capabilities rather than Marketplace in Chinese and English copy", () => {
    const offenders = Object.entries(messages).flatMap(([key, entry]) => [
      ...(localeTexts(entry["zh-CN"]).some((text) => /\bmarketplace\b/i.test(text)) ? [`${key}:zh-CN`] : []),
      ...(localeTexts(entry.en).some((text) => /\bmarketplace\b/i.test(text)) ? [`${key}:en`] : []),
    ]);
    expect(offenders).toEqual([]);
  });

  it("uses SkyMythos without legacy Fusion Console brand in index.html title", () => {
    const html = readFileSync(new URL("../../../index.html", import.meta.url), "utf8");
    const titleMatch = html.match(/<title>([^<]*)<\/title>/i);
    expect(titleMatch?.[1]).toBe("SkyMythos");
    expect(titleMatch?.[1]).not.toMatch(/fusion/i);
  });

  it("removes legacy Fusion and Marketplace navigation copy from IDE extension and platform docs", () => {
    const extPkg = readFileSync(new URL("../../../../../agent-runner/extensions/fusion-workspace/package.json", import.meta.url), "utf8");
    const extJs = readFileSync(new URL("../../../../../agent-runner/extensions/fusion-workspace/extension.js", import.meta.url), "utf8");
    const skillMd = readFileSync(new URL("../../../../../../libraries/harness/systemskills/platform-docs/SKILL.md", import.meta.url), "utf8");
    const enMarket = readFileSync(new URL("../../../../../../libraries/harness/systemskills/platform-docs/en/features/marketplace-connectors.md", import.meta.url), "utf8");
    const zhArch = readFileSync(new URL("../../../../../../libraries/harness/systemskills/platform-docs/zh/architecture.md", import.meta.url), "utf8");

    expect(extPkg).not.toMatch(/Fusion Workspace|添加到 Fusion|Fusion 项目/);
    expect(extJs).not.toMatch(/Fusion 对话|Fusion 项目/);
    expect(skillMd).not.toMatch(/Fusion Resume|\bMarketplace\b/);
    expect(enMarket).not.toMatch(/Open \*\*Marketplace\*\*|\bMarketplace\b/);
    expect(zhArch).not.toMatch(/Fusion Resume/);
  });

  it("uses SKYMYTHOS_* instead of legacy FUSION_* variables in OpenAPI and webhook examples", () => {
    const sharedSamples = [
      "../../pages/knowledge-base-openapi-tab.tsx",
      "../../pages/fusion-agents/flow-api-section.tsx",
      "../fusion-agents/flow-rules.ts",
    ];
    for (const rel of sharedSamples) {
      const text = readFileSync(new URL(rel, import.meta.url), "utf8");
      expect(text, rel).not.toMatch(/\$FUSION_/);
    }
    const eeGuideUrl = new URL("../../pages/knowledge-sync/api-guide.tsx", import.meta.url);
    if (existsSync(eeGuideUrl)) {
      expect(readFileSync(eeGuideUrl, "utf8")).not.toMatch(/\$FUSION_/);
    }
  });
});
