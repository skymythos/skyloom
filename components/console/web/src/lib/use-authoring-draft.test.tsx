// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useNavigate } from "react-router-dom";
import { afterEach, expect, it } from "vitest";
import { ClientDraftScope, ClientDraftScopeContext } from "./client-draft-scope";
import { useAuthoringDraft } from "./use-authoring-draft";

afterEach(cleanup);
function Editor() {
  const [draft, update] = useAuthoringDraft("workspace", "node-draft", () => "initial");
  const navigate = useNavigate();
  return <><input aria-label="Draft" value={draft} onChange={event => update(event.target.value)} /><button onClick={() => navigate("/create")}>Create</button></>;
}
function Creation() {
  const navigate = useNavigate();
  return <button onClick={() => navigate(-1)}>Back</button>;
}
function Harness({scope}:{scope:ClientDraftScope}) {
  return <ClientDraftScopeContext value={scope}><MemoryRouter initialEntries={["/edit"]}><Routes><Route path="/edit" element={<Editor />} /><Route path="/create" element={<Creation />} /></Routes></MemoryRouter></ClientDraftScopeContext>;
}
it("Employee 创建页面浏览器返回后恢复原配置草稿", () => {
  render(<Harness scope={new ClientDraftScope("owner", "workspace")} />);
  fireEvent.change(screen.getByLabelText("Draft"), {target:{value:"unsaved task and environment"}});
  fireEvent.click(screen.getByRole("button",{name:"Create"}));
  expect(screen.queryByLabelText("Draft")).toBeNull();
  fireEvent.click(screen.getByRole("button",{name:"Back"}));
  expect((screen.getByLabelText("Draft") as HTMLInputElement).value).toBe("unsaved task and environment");
});
it("身份切换及每次退出都清空缓存，不能恢复前一个人的配置", () => {
  const first = new ClientDraftScope("first", "workspace");
  const second = new ClientDraftScope("second", "workspace");
  const view = render(<Harness scope={first} />);
  fireEvent.change(screen.getByLabelText("Draft"), {target:{value:"first private task"}});
  view.rerender(<Harness scope={second} />);
  expect((screen.getByLabelText("Draft") as HTMLInputElement).value).toBe("initial");
  for (const value of ["second draft", "another second draft"]) {
    fireEvent.change(screen.getByLabelText("Draft"), {target:{value}});
    act(() => {second.clear(); second.activate();});
    expect((screen.getByLabelText("Draft") as HTMLInputElement).value).toBe("initial");
  }
});
