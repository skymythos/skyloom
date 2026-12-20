// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { ConsolePreferencesProvider } from "../console-preferences";
import { localeHourCycle, TimeField } from "./time-field";

afterEach(() => {
  cleanup();
  window.localStorage.removeItem("fusion-language");
});

let latest = "";

function Host({ initial, hourCycle }: { initial: string; hourCycle?: 12 | 24 }) {
  const [value, setValue] = useState(initial);
  latest = value;
  return <ConsolePreferencesProvider><TimeField ariaLabel="At" value={value} hourCycle={hourCycle} onChange={setValue} /></ConsolePreferencesProvider>;
}

describe("TimeField", () => {
  it("follows the hour cycle of the language", () => {
    expect(localeHourCycle("zh-CN")).toBe(24);
    expect(localeHourCycle("en-US")).toBe(12);
  });

  it("uses 24-hour selects in Chinese", async () => {
    const user = userEvent.setup();
    render(<Host initial="09:05" />);
    expect(screen.getByRole("group", { name: "At" }).getAttribute("data-slot")).toBe("time-field");
    expect(screen.queryByRole("radiogroup", { name: "At：上午或下午" })).toBeNull();
    const hour = screen.getByRole("combobox", { name: "At：时" });
    expect(hour.textContent).toContain("09");
    await user.click(hour);
    await user.click(await screen.findByRole("option", { name: "18" }));
    expect(latest).toBe("18:05");
    expect(document.activeElement).toBe(hour);
    await user.click(screen.getByRole("combobox", { name: "At：分" }));
    await user.click(await screen.findByRole("option", { name: "30" }));
    expect(latest).toBe("18:30");
  });

  it("uses 12-hour selects and an AM/PM toggle in English", async () => {
    window.localStorage.setItem("fusion-language", "en");
    const user = userEvent.setup();
    render(<Host initial="21:15" />);
    const hour = screen.getByRole("combobox", { name: "At: hour" });
    expect(hour.textContent).toContain("9");
    expect(screen.getByRole("radio", { name: "PM" }).getAttribute("aria-checked")).toBe("true");
    await user.click(screen.getByRole("radio", { name: "AM" }));
    expect(latest).toBe("09:15");
    await user.click(hour);
    await user.click(await screen.findByRole("option", { name: "12" }));
    expect(latest).toBe("00:15");
    await user.keyboard("{Tab}{Tab}");
    expect(document.activeElement).toBe(screen.getByRole("radio", { name: "AM" }));
    await user.keyboard("{ArrowRight} ");
    expect(latest).toBe("12:15");
  });

  it("accepts an explicit hour cycle", () => {
    render(<Host initial="13:00" hourCycle={12} />);
    expect(screen.getByRole("combobox", { name: "At：时" }).textContent).toContain("1");
    expect(screen.getByRole("radio", { name: "下午" }).getAttribute("aria-checked")).toBe("true");
  });
});
