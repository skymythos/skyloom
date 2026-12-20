// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import type { EnvironmentVariableDraft } from "../../lib/environment-config-api";
import { newEnvironmentVariable } from "../../lib/environment-variable-draft";
import { EnvironmentVariableEditor } from "./environment-variable-editor";

afterEach(cleanup);

function Editor({ initial = [newEnvironmentVariable("EXAMPLE")] }: { initial?: EnvironmentVariableDraft[] }) {
  const [variables, setVariables] = useState(initial);
  return <><EnvironmentVariableEditor variables={variables} onChange={setVariables} /><output aria-label="草稿">{JSON.stringify(variables)}</output></>;
}

it("环境编辑器只允许名称和实际值，引用外观的文本不改变类型", () => {
  render(<Editor />);
  expect(screen.queryByRole("combobox")).toBeNull();
  expect(screen.queryByText("取值类型")).toBeNull();
  expect(screen.queryByText("引用变量名")).toBeNull();
  fireEvent.change(screen.getByLabelText("EXAMPLE的值"), { target: { value: "env.TOKEN" } });
  expect(JSON.parse(screen.getByLabelText("草稿").textContent!)[0].binding).toEqual({ kind: "literal", value: "env.TOKEN" });
});

it("存量引用不提供引用或敏感标记编辑，只有填写实际值才替换", async () => {
  const user = userEvent.setup();
  const legacy = { ...newEnvironmentVariable("ALIAS"), revision: 2, secret: false, savedValueAvailable: true, binding: { kind: "envRef" as const, key: "TOKEN" } };
  render(<Editor initial={[{ ...newEnvironmentVariable("TOKEN"), revision: 1, binding: { kind: "literal" } }, legacy]} />);
  expect(screen.getAllByRole("checkbox", { name: "作为敏感值保存" })[1].hasAttribute("disabled")).toBe(true);
  await user.click(screen.getAllByRole("button", { name: "替换" })[1]);
  expect(JSON.parse(screen.getByLabelText("草稿").textContent!)[1].binding).toEqual(legacy.binding);
  fireEvent.change(screen.getByLabelText("ALIAS的值"), { target: { value: "actual-value" } });
  expect(JSON.parse(screen.getByLabelText("草稿").textContent!)[1].binding).toEqual({ kind: "literal", value: "actual-value" });
  expect(screen.getAllByRole("checkbox", { name: "作为敏感值保存" })[1].hasAttribute("disabled")).toBe(false);
  expect(JSON.parse(screen.getByLabelText("草稿").textContent!)[1].secret).toBe(true);
  await user.click(screen.getAllByRole("checkbox", { name: "作为敏感值保存" })[1]);
  expect(JSON.parse(screen.getByLabelText("草稿").textContent!)[1].secret).toBe(false);
});
