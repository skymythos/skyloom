import { describe, expect, it } from "vitest";
import { HTTPClientError } from "../../lib/http-error";
import { translate } from "../../lib/i18n";
import { deriveSendErrorPresentation } from "./workspace-chat-recovery";

const t = (key: Parameters<typeof translate>[1], params?: Parameters<typeof translate>[2]) =>
  translate("zh-CN", key, params);

describe("deriveSendErrorPresentation", () => {
  it("surfaces structured HTTPClientError messages when hasTeamSelection is true and falls back on unknown errors", () => {
    const structured = new HTTPClientError(403, "actor_not_authorized", "forbidden");
    const known = deriveSendErrorPresentation({
      sendError: structured,
      dispatchError: undefined,
      mainHistoryPaused: false,
      hasTeamSelection: true,
      t,
    });
    expect(known.message).toBe(t("errors.forbidden"));

    const unknown = deriveSendErrorPresentation({
      sendError: new Error("boom"),
      dispatchError: undefined,
      mainHistoryPaused: false,
      hasTeamSelection: true,
      t,
    });
    expect(unknown.message).toBe(t("chat.workspaceChatPage.teamPreparationOrTaskDeliveryFailedAnd"));
  });
});
