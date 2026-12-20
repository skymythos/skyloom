// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { Checkbox } from "./checkbox";

afterEach(cleanup);

it("keeps the partial selection accessible and cycles by keyboard", async () => {
  function Selection() {
    const [checked, setChecked] = useState<boolean | "indeterminate">("indeterminate");
    return <label><Checkbox checked={checked} onCheckedChange={setChecked} />来源目录</label>;
  }
  const user = userEvent.setup();
  render(<Selection />);
  const checkbox = screen.getByRole("checkbox", { name: "来源目录" });
  expect(checkbox.className).toContain("data-[state=checked]:bg-console-action-fill");
  expect(checkbox.className).not.toContain("data-[state=checked]:bg-primary");
  expect(checkbox.getAttribute("aria-checked")).toBe("mixed");
  await user.tab();
  expect(document.activeElement).toBe(checkbox);
  await user.keyboard(" ");
  expect(checkbox.getAttribute("aria-checked")).toBe("true");
  await user.keyboard(" ");
  expect(checkbox.getAttribute("aria-checked")).toBe("false");
});
