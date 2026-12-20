// @vitest-environment jsdom
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { ResourceAudit } from "./resource-audit";

afterEach(cleanup);

it("shows compact list authors without inventing an unknown editor or repeating dates", () => {
  render(<ResourceAudit variant="list" createdBy="creator" createdAt="2026-11-01T10:00:00Z" updatedAt="2026-11-02T10:00:00Z" />);
  const record = screen.getByLabelText("创建与编辑记录");
  expect(within(record).getByText("创建者").nextElementSibling?.textContent).toBe("creator");
  expect(within(record).getByText("最近编辑者").nextElementSibling?.textContent).toBe("未知");
  expect(within(record).queryByText("创建时间")).toBeNull();
  expect(within(record).queryByText("最近编辑时间")).toBeNull();
});

it("keeps unknown historic audit fields unknown without attributing edits to the creator", () => {
  render(<ResourceAudit createdBy="creator" createdAt="2026-11-01T10:00:00Z" updatedAt="invalid" />);
  const record = screen.getByLabelText("创建与编辑记录");
  expect(within(record).getByText("creator")).toBeTruthy();
  expect(within(record).getAllByText("未知")).toHaveLength(2);
  expect(within(record).getByText("最近编辑者").nextElementSibling?.textContent).toBe("未知");
});

it("keeps Go zero and Unix epoch timestamps unknown for historic or builtin resources", () => {
  render(<ResourceAudit createdAt="0001-01-01T00:00:00Z" updatedAt="1970-01-01T00:00:00Z" />);
  const record = screen.getByLabelText("创建与编辑记录");
  expect(within(record).getAllByText("未知")).toHaveLength(4);
  expect(record.textContent).not.toContain("1970");
});

it("shows the server editor and avoids repeating the creator or update time when already displayed", () => {
  render(<ResourceAudit hideCreator hideUpdatedAt createdBy="creator" createdAt="2026-11-01T10:00:00Z" updatedBy="editor" updatedAt="2026-11-02T10:00:00Z" />);
  const record = screen.getByLabelText("创建与编辑记录");
  expect(within(record).queryByText("创建者")).toBeNull();
  expect(within(record).queryByText("最近编辑时间")).toBeNull();
  expect(within(record).getByText("最近编辑者").nextElementSibling?.textContent).toBe("editor");
});
