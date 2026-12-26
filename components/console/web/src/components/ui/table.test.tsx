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

it("默认固定首尾两列且仅对三列及以上的行生效，支持 end 与 none 覆盖", () => {
  render(
    <>
      <Table aria-label="默认列表">
        <TableHeader><TableRow><TableHead>名称</TableHead><TableHead>状态</TableHead><TableHead>操作</TableHead></TableRow></TableHeader>
        <TableBody><TableRow><TableCell>A</TableCell><TableCell>在线</TableCell><TableCell>编辑</TableCell></TableRow></TableBody>
      </Table>
      <Table aria-label="仅尾列" stickyColumns="end">
        <TableBody><TableRow><TableCell>A</TableCell><TableCell>B</TableCell></TableRow></TableBody>
      </Table>
      <Table aria-label="不固定" stickyColumns="none">
        <TableBody><TableRow><TableCell>A</TableCell><TableCell>B</TableCell><TableCell>C</TableCell></TableRow></TableBody>
      </Table>
    </>,
  );
  const bothTable = screen.getByRole("table", { name: "默认列表" });
  expect(bothTable.getAttribute("data-sticky-columns")).toBe("both");
  expect(bothTable.className).toContain("border-separate");
  expect(bothTable.className).toContain("[&_tr:has(>:nth-child(3))>:first-child]:sticky");
  expect(bothTable.className).toContain("[&_tr:has(>:nth-child(3))>:last-child]:sticky");
  expect(bothTable.className).toContain("[&_tr:has(>:nth-child(3))>:first-child]:left-0");
  expect(bothTable.className).toContain("[&_tr:has(>:nth-child(3))>:last-child]:right-0");

  const endTable = screen.getByRole("table", { name: "仅尾列" });
  expect(endTable.getAttribute("data-sticky-columns")).toBe("end");
  expect(endTable.className).toContain("[&_tr>:last-child]:sticky");
  expect(endTable.className).not.toContain(">:first-child]:sticky");

  const noneTable = screen.getByRole("table", { name: "不固定" });
  expect(noneTable.getAttribute("data-sticky-columns")).toBe("none");
  expect(noneTable.className).not.toContain(":sticky");
});
