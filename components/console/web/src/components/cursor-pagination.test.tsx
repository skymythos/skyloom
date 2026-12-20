// @vitest-environment jsdom
import { useState } from "react";
import { cleanup,render,screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach,expect,it } from "vitest";
import { CursorPagination,useCursorPagination } from "./cursor-pagination";
afterEach(cleanup);
function QueryPages(){
 const [filter,setFilter]=useState("A");const paging=useCursorPagination(filter);
 return <><button onClick={()=>setFilter(filter==="A"?"B":"A")}>切换查询</button><output>{filter}:{paging.page}:{paging.cursor}</output><CursorPagination page={paging.page} nextCursor="cursor-2" busy={false} onPrevious={paging.previous} onNext={()=>paging.next("cursor-2")}/></>;
}
it("更改查询再返回原查询也从首页开始，不复用旧范围游标",async()=>{
 render(<QueryPages/>);const user=userEvent.setup();
 await user.click(screen.getByRole("button",{name:"下一页"}));expect(screen.getByText("A:2:cursor-2")).toBeTruthy();
 await user.click(screen.getByRole("button",{name:"切换查询"}));expect(screen.getByText("B:1:")).toBeTruthy();
 await user.click(screen.getByRole("button",{name:"切换查询"}));expect(screen.getByText("A:1:")).toBeTruthy();
 expect(screen.getByRole("button",{name:"上一页"})).toHaveProperty("disabled",true);
});
