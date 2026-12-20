// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "vitest";
import { ContentMinimap } from "./content-minimap";

afterEach(cleanup);
const entries = Array.from({ length: 5 }, (_, i) => ({ id: String(i), title: `消息 ${i + 1}`, summary: `实际正文 ${i + 1}`, kind: "user" as const }));
function Preview() {
  const [active, setActive] = useState(0);
  return <ContentMinimap entries={entries} activeIndex={active} onSeek={setActive} label="消息导航" />;
}
describe("内容消息轴原语", () => {
  it("使用 Radix 垂直滑块，方向键、Home/End 与摘要同步", async () => {
    const user = userEvent.setup(); render(<Preview />);
    const slider = screen.getByRole("slider", { name: "消息导航" });
    expect(slider.getAttribute("aria-orientation")).toBe("vertical");
    await user.tab();
    expect(document.activeElement).toBe(slider);
    await user.keyboard("{ArrowDown}");
    expect(slider.getAttribute("aria-valuenow")).toBe("1");
    expect(slider.getAttribute("aria-valuetext")).toContain("实际正文 2");
    expect(await screen.findByRole("tooltip")).toBeTruthy();
    await user.keyboard("{End}");
    expect(slider.getAttribute("aria-valuenow")).toBe("4");
    await user.keyboard("{ArrowUp}");
    expect(slider.getAttribute("aria-valuenow")).toBe("3");
    await user.keyboard("{Home}");
    expect(slider.getAttribute("aria-valuenow")).toBe("0");
  });
  it("不足两条内容不显示无效导航", () => {
    render(<ContentMinimap entries={entries.slice(0, 1)} activeIndex={0} onSeek={() => {}} label="消息导航" />);
    expect(screen.queryByRole("slider")).toBeNull();
  });
});
