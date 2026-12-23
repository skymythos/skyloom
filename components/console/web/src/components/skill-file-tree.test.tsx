// @vitest-environment jsdom

import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SkillFileTree } from "./skill-file-tree";

const files = [{ path: "SKILL.md" }, { path: "README.md" }, { path: "scripts/helpers/check.sh" }];
afterEach(cleanup);

describe("SkillFileTree", () => {
  it("retains nested folder disclosure, file selection and a caller-provided accessible name", async () => {
    const user = userEvent.setup(), select = vi.fn();
    render(<SkillFileTree files={files} selected="README.md" onSelect={select} ariaLabel="Hook 包文件树" />);
    expect(screen.getByRole("navigation", { name: "Hook 包文件树" })).toBeTruthy();
    expect(screen.getByTitle("README.md").getAttribute("aria-current")).toBe("true");
    await user.click(screen.getByRole("button", { name: "scripts" }));
    expect(screen.queryByRole("button", { name: "check.sh" })).toBeNull();
    const folder = screen.getByRole("button", { name: "scripts" });
    folder.focus(); await user.keyboard("{Enter}");
    await user.click(screen.getByRole("button", { name: "check.sh" }));
    expect(select).toHaveBeenCalledWith("scripts/helpers/check.sh");
  });

  it("preserves the Skill root-file protection and optional delete action", async () => {
    const user = userEvent.setup(), select = vi.fn(), remove = vi.fn();
    render(<SkillFileTree files={files} onSelect={select} onDelete={remove} />);
    const root = screen.getByTitle("SKILL.md").parentElement!;
    expect(within(root).getAllByRole("button")).toHaveLength(1);
    const readme = screen.getByTitle("README.md").parentElement!;
    await user.click(within(readme).getAllByRole("button")[1]);
    expect(remove).toHaveBeenCalledWith("README.md");
    expect(select).not.toHaveBeenCalled();
  });

  it("renders directory entries without phantom blank rows and emits trailing slash on folder delete", async () => {
    const user = userEvent.setup(), select = vi.fn(), remove = vi.fn();
    render(
      <SkillFileTree
        files={[
          { path: "SKILL.md" },
          { path: "references/", kind: "directory" },
          { path: "references/empty/", kind: "directory" },
          { path: "scripts/check.sh" },
        ]}
        onSelect={select}
        onDelete={remove}
      />,
    );
    expect(screen.queryByTitle("references/")).toBeNull();
    expect(screen.queryByTitle("references/empty/")).toBeNull();
    expect(screen.getByRole("button", { name: "references" }).textContent).toContain("0");
    expect(screen.getByRole("button", { name: "empty" }).textContent).toContain("0");
    await user.click(screen.getByRole("button", { name: "删除 scripts/" }));
    expect(remove).toHaveBeenCalledWith("scripts/");
    expect(select).not.toHaveBeenCalled();
  });
});
