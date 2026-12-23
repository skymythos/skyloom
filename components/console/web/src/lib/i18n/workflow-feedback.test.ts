import { describe, expect, it } from "vitest";
import { translate, type ConsoleLocale, type Translator } from "../i18n";
import { formatWorkflowFeedback, workflowFailure, workflowMessage } from "./workflow-feedback";

const translator = (locale: ConsoleLocale): Translator => (key, values) => translate(locale, key, values);

describe("工作流反馈的双语合同", () => {
  it("成功反馈保留消息参数，并在显示时换语", () => {
    const feedback = workflowMessage("workflow.flowsPage.valuePublishedAsVValue", { value1: "Review", value2: "1.2.3" });
    expect(formatWorkflowFeedback(translator("zh-CN"), feedback)).toBe("Review 已发布为 v1.2.3");
    expect(formatWorkflowFeedback(translator("en"), feedback)).toBe("Review published as v1.2.3");
    expect(formatWorkflowFeedback(translator("en"), undefined)).toBe("");
  });

  it("错误按稳定代码换语，并保留原始诊断", () => {
    const cause = Object.assign(new Error("upstream detail"), { status: 409, code: "runtime.revision_conflict" });
    const feedback = workflowFailure(cause, "runtime.runtimeSettingsPage.checkDefaultClustersImagesAndResourceConfiguration");
    expect(formatWorkflowFeedback(translator("zh-CN"), feedback)).toBe("资源已更新，请刷新后重试。");
    expect(formatWorkflowFeedback(translator("en"), feedback)).toBe("The resource has changed. Refresh and try again.");
    expect(typeof feedback !== "string" && feedback.failure?.cause).toBe(cause);
    expect(formatWorkflowFeedback(translator("en"), workflowFailure(new Error("untrusted message"), "runtime.runtimeSettingsPage.checkDefaultClustersImagesAndResourceConfiguration"))).toBe("Check default clusters, images, and resource configuration");
  });

  it("单复数与数量格式使用当前语言", () => {
    expect(translate("en", "workflow.interface.countedFiles", { count: 1 })).toBe("1 file");
    expect(translate("en", "workflow.interface.countedFiles", { count: 2 })).toBe("2 files");
    expect(translate("zh-CN", "workflow.interface.countedFiles", { count: 1200 })).toBe("1,200 个文件");
  });
});
