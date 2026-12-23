// @vitest-environment jsdom
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "./table";

afterEach(cleanup);

it("共享 Table 保留表格语义、选中状态和自身滚动容器", () => {
  render(<Table aria-label="机器" tabIndex={0}><TableHeader><TableRow><TableHead scope="col">名称</TableHead><TableHead scope="col">状态</TableHead></TableRow></TableHeader><TableBody><TableRow data-state="selected"><TableHead scope="row">本地机器</TableHead><TableCell>在线</TableCell></TableRow></TableBody></Table>);
  const table = screen.getByRole("table", { name: "机器" });
  expect(table.parentElement?.getAttribute("data-slot")).toBe("table-container");
  expect(table.parentElement?.className).toContain("overflow-x-auto");
  expect(within(table).getAllByRole("columnheader")).toHaveLength(2);
  const row = within(table).getByRole("rowheader", { name: "本地机器" }).closest("tr");
  expect(row?.getAttribute("data-state")).toBe("selected");
  expect(row?.getAttribute("data-slot")).toBe("table-row");
  table.focus();
  expect(document.activeElement).toBe(table);
});

it("父工作区负责滚动时可移交容器滚动权，保留 table 属性", () => {
  render(<Table aria-label="文档" containerClassName="overflow-visible" className="table-fixed"><TableBody><TableRow><TableCell>文档</TableCell></TableRow></TableBody></Table>);
  const table = screen.getByRole("table", { name: "文档" });
  expect(table.parentElement?.className).toContain("overflow-visible");
  expect(table.parentElement?.className).not.toContain("overflow-x-auto");
  expect(table.className).toContain("table-fixed");
  expect(table.hasAttribute("containerClassName")).toBe(false);
});
