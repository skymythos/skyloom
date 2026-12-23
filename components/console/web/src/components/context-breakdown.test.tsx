// @vitest-environment jsdom
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ContextBreakdownBar, ContextBreakdownList, contextBreakdownItems, contextBreakdownSummary } from "./context-breakdown";

afterEach(cleanup);

describe("共享上下文构成", () => {
  it.each(["muted", "category"] as const)("%s 配色保留分类顺序、Token 数和已用量分母", percentageTone => {
    const items = contextBreakdownItems([{ category: "tools", tokens: 3000 }, { category: "system_prompt", tokens: 6000 }], 12000);
    render(<><ContextBreakdownBar items={items} scale={12000} label={contextBreakdownSummary(items)} />
      <ContextBreakdownList items={items} total={12000} estimated={false} percentageTone={percentageTone} /></>);
    expect(screen.getByRole("img", { name: "系统 Prompt 6,000，工具定义 3,000" })).toBeTruthy();
    const rows = within(screen.getByRole("list", { name: "上下文占用明细" })).getAllByRole("listitem");
    expect(rows.map(row => row.textContent)).toEqual(["系统 Prompt6,00050.0%", "工具定义3,00025.0%"]);
  });
});
