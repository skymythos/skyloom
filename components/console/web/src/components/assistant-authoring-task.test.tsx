// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as clipboard from "../lib/clipboard";
import { AssistantAuthoringTask } from "./assistant-authoring-task";

vi.mock("../lib/clipboard", () => ({
  copyTextToClipboard: vi.fn(),
}));

beforeEach(() => {
  vi.resetAllMocks();
});

afterEach(cleanup);

const task = {
  id: "task-1",
  origin: "test",
  label: "Prompt",
  mode: "polish" as const,
  purpose: "instructions" as const,
  value: "原文",
  apply: vi.fn().mockReturnValue("applied"),
};

describe("AssistantAuthoringTask", () => {
  it("disables copy without candidate and copies candidate with feedback via copyTextToClipboard", async () => {
    const user = userEvent.setup();
    vi.mocked(clipboard.copyTextToClipboard).mockResolvedValue(true);

    const { rerender } = render(<AssistantAuthoringTask task={task} onDismiss={vi.fn()} />);
    expect((screen.getByRole("button", { name: "复制建议" }) as HTMLButtonElement).disabled).toBe(true);

    rerender(<AssistantAuthoringTask task={task} candidate="润色后的 Prompt" onDismiss={vi.fn()} />);
    const copyButton = screen.getByRole("button", { name: "复制建议" }) as HTMLButtonElement;
    expect(copyButton.disabled).toBe(false);

    await user.click(copyButton);
    await waitFor(() => expect(clipboard.copyTextToClipboard).toHaveBeenCalledWith("润色后的 Prompt"));
    expect(await screen.findByRole("button", { name: "已复制" })).toBeTruthy();
  });
});
