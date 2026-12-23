// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { MCPOpenAPIDocument } from "./mcp-openapi-document";
afterEach(cleanup);
function Document() { const [value, setValue] = useState("openapi: 3.1.0\ninfo: {title: old}"); return <MCPOpenAPIDocument value={value} onChange={setValue} />; }
it.each([["openapi.yaml", "openapi: 3.1.0\ninfo: {title: uploaded}"], ["openapi.json", '{"openapi":"3.1.0","paths":{}}']])("上传%s保留受控原文且无粘贴编辑入口", async (name, source) => {
  render(<Document />);
  const user = userEvent.setup();
  await user.upload(screen.getByLabelText("上传 OpenAPI 文件"), new File([source], name));
  const field = screen.getByLabelText("已上传的 OpenAPI 文档");
  await waitFor(() => expect(field.textContent).toBe(source));
  expect(screen.getByText(name)).toBeTruthy();
  expect(screen.queryByRole("textbox")).toBeNull();
});
it("无效内容或超过2MiB的文件保留原文且显示可恢复错误", async () => {
  render(<Document />);
  const user = userEvent.setup();
  const field = screen.getByLabelText("已上传的 OpenAPI 文档");
  const original = field.textContent;
  const upload = screen.getByLabelText("上传 OpenAPI 文件");
  await user.upload(upload, new File(["not an OpenAPI document"], "bad.yaml"));
  await screen.findByRole("alert");
  expect(field.textContent).toBe(original);
  await user.upload(upload, new File(["x".repeat((2 << 20) + 1)], "large.yaml"));
  expect((await screen.findByRole("alert")).textContent).toContain("超过 2 MiB");
  expect(field.textContent).toBe(original);
});
