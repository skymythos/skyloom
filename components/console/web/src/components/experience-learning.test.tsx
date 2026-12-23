// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach,expect,it,vi } from "vitest";
import { ExperienceLearningDetails,ExperienceLearningSummary } from "./experience-learning";
afterEach(cleanup);
const target={workspaceId:"workspace-a",scope:"task" as const,scopeId:"task-a"};
it("展示实际任务投递回执，并链接精确记忆",()=>{render(<MemoryRouter><ExperienceLearningDetails target={target} capture={{status:"captured",results:[{id:"native-id",title:"已保存经验",revision:123,state:"active",scope:"project",projectId:"project-a"}]}} onBack={()=>{}} /></MemoryRouter>);expect(screen.getByText("已保存经验")).toBeTruthy();expect(screen.getByRole("link",{name:"查看记忆"}).getAttribute("href")).toContain("memoryId=native-id");});
it("真实投递失败可重试",async()=>{const retry=vi.fn();render(<MemoryRouter><ExperienceLearningDetails target={target} capture={{status:"failed"}} onRetryCapture={retry} onBack={()=>{}} /></MemoryRouter>);await userEvent.setup().click(screen.getByRole("button",{name:"重试经验捕获"}));expect(retry).toHaveBeenCalledOnce();});
it("概览使用实际投递状态",()=>{render(<ExperienceLearningSummary capture={{status:"processing"}} onOpen={()=>{}}/>);expect(screen.getByRole("button",{name:"查看经验沉淀进度"})).toBeTruthy();});
