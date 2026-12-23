// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { RadioGroup, RadioGroupItem } from "./radio-group";

afterEach(cleanup);

describe("shadcn RadioGroup", () => {
  it("uses Radix radio semantics without native radio inputs", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(
      <RadioGroup aria-label="作用域" defaultValue="private" onValueChange={onChange}>
        <RadioGroupItem aria-label="Private" value="private" />
        <RadioGroupItem aria-label="Public" value="public" />
      </RadioGroup>,
    );

    expect(document.querySelector('input[type="radio"]')).toBeNull();
    const publicRadio = screen.getByRole("radio", { name: "Public" });
    expect(publicRadio.className).toContain("data-[state=checked]:bg-console-action-fill");
    await user.click(publicRadio);
    expect(onChange).toHaveBeenCalledWith("public");
    expect(publicRadio.getAttribute("aria-checked")).toBe("true");
  });
});
