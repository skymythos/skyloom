// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { AgentRuntimeSelect } from "./agent-runtime-select";
afterEach(cleanup);
it("搜索选择 runtime 后可以恢复自动，关闭后回焦", async () => {
 function Fixture() { const [value, setValue] = useState(""); return <AgentRuntimeSelect runtimeId={value} onChange={setValue} automaticLabel="自动（按模型）" runtimes={[{runtimeId:"codex",displayName:"Codex CLI"},{runtimeId:"pi",displayName:"Pi"}]} />; }
 const user = userEvent.setup(); render(<Fixture />);
 const trigger = screen.getByRole("combobox"); expect(trigger.textContent).toContain("自动（按模型）");
 await user.click(trigger); await user.keyboard("Codex{ArrowDown}{Enter}");
 expect(trigger.textContent).toBe("Codex"); expect(document.activeElement).toBe(trigger);
 await user.click(trigger); await user.click(screen.getByRole("option", {name:"自动（按模型）"}));
 expect(trigger.textContent).toContain("自动（按模型）");
});
it.each(["default", "compact"] as const)("%s 选择入口与候选只显示 Pi、Codex、Claude", async variant => {
 const user = userEvent.setup();
 const runtimes = [{ runtimeId: "pi", displayName: "Pi" }, { runtimeId: "codex", displayName: "Codex CLI" }, { runtimeId: "claude", displayName: "Claude Code" }];
 render(<AgentRuntimeSelect variant={variant} runtimeId="claude" runtimes={runtimes} onChange={vi.fn()} />);
 expect(screen.getByRole("combobox").textContent).toBe("Claude");
 await user.click(screen.getByRole("combobox"));
 expect(screen.getAllByRole("option").map(option => option.textContent)).toEqual(["Pi", "Codex", "Claude"]);
});

it("目录变更后保留不可用的显式选择，不回退自动", async () => {
 const onChange = vi.fn(); render(<AgentRuntimeSelect runtimeId="missing" runtimes={[]} onChange={onChange} automaticLabel="自动（按模型）" />);
 expect(screen.getByRole("combobox").textContent).toContain("missing"); expect(onChange).not.toHaveBeenCalled();
});
it("加载失败保留重试入口，冻结时不允许选择", async () => {
 const user = userEvent.setup(), retry = vi.fn();
 const view = render(<AgentRuntimeSelect failed onRetry={retry} onChange={vi.fn()} />);
 await user.click(screen.getByRole("button")); expect(retry).toHaveBeenCalledOnce();
 view.rerender(<AgentRuntimeSelect runtimeId="pi" frozen onChange={vi.fn()} />);
 expect(screen.queryByRole("combobox")).toBeNull(); expect(screen.getByLabelText("已冻结运行时").textContent).toBe("Pi");
});
