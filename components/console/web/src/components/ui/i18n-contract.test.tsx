// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ConsolePreferencesProvider, useConsolePreferences } from "../console-preferences";
import { useI18n } from "../use-i18n";
import { Dialog } from "./dialog";
import { Input } from "./input";
import { MultiSelect } from "./multi-select";
import { FilePicker } from "./file-upload";

beforeEach(() => window.localStorage.clear());
afterEach(() => { cleanup(); window.localStorage.clear(); });

function LocaleSwitch() {
  const { setLanguage } = useConsolePreferences();
  return <button type="button" onClick={() => setLanguage("en")}>Use English</button>;
}

it("updates an open dialog's accessible name without replacing the draft or losing Escape behavior", async () => {
  const onClose = vi.fn();
  function Editor() {
    const { t } = useI18n();
    const [draft, setDraft] = useState("Agent instructions");
    return <Dialog open title={t("common.assistant")} onClose={onClose}>
      <Input id="agent-draft" aria-label="Draft" value={draft} onChange={event => setDraft(event.target.value)} />
      <LocaleSwitch />
    </Dialog>;
  }
  render(<ConsolePreferencesProvider><Editor /></ConsolePreferencesProvider>);
  const user = userEvent.setup();
  const input = screen.getByRole("textbox", { name: "Draft" });
  await user.type(input, " with MCP");
  await user.click(screen.getByRole("button", { name: "Use English" }));
  expect(screen.getByRole("dialog", { name: "Assistant" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "Close Assistant" })).toBeTruthy();
  expect(screen.getByRole("textbox", { name: "Draft" })).toBe(input);
  expect((input as HTMLInputElement).value).toBe("Agent instructions with MCP");
  expect(document.documentElement.lang).toBe("en");
  await user.keyboard("{Escape}");
  expect(onClose).toHaveBeenCalledOnce();
});

it("localizes a live multiselect and keeps its query, selected values and focus contract", async () => {
  function Picker() {
    const [value, setValue] = useState(["mcp"]);
    return <><LocaleSwitch /><MultiSelect label="Capabilities" placeholder="Select" searchable options={[{ value: "mcp", label: "MCP" }, { value: "skill", label: "Skill" }]} value={value} onValueChange={setValue} /></>;
  }
  render(<ConsolePreferencesProvider><Picker /></ConsolePreferencesProvider>);
  const user = userEvent.setup();
  const trigger = screen.getByRole("button", { name: "Capabilities" });
  await user.click(trigger);
  const search = screen.getByRole("textbox", { name: "搜索Capabilities" });
  await user.type(search, "none");
  fireEvent.click(screen.getByRole("button", { name: "Use English", hidden: true }));
  expect(screen.getByRole("textbox", { name: "Search Capabilities" })).toBe(search);
  expect((search as HTMLInputElement).value).toBe("none");
  expect(screen.getByText("No matching options")).toBeTruthy();
  expect(screen.getAllByText("1 item selected")).toHaveLength(2);
  await user.clear(search);
  expect(screen.getByRole("checkbox", { name: "MCP" }).getAttribute("aria-checked")).toBe("true");
  await user.keyboard("{Escape}");
  await waitFor(() => expect(document.activeElement).toBe(trigger));
});

it("localizes built-in file picker actions in both directions", () => {
  render(<ConsolePreferencesProvider><LocaleSwitch /><FilePicker directory onFiles={() => undefined} /></ConsolePreferencesProvider>);
  expect(screen.getByRole("button", { name: "上传文件夹" })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Use English" }));
  expect(screen.getByRole("button", { name: "Upload folder" })).toBeTruthy();
  expect(screen.getByLabelText("Select folder")).toBeTruthy();
});
