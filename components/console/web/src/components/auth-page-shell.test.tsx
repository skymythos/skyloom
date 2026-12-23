// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { AuthPageShell } from "./auth-page-shell";

afterEach(cleanup);

it("keeps one main landmark, accessible branding and the result content in the shared auth shell", () => {
  render(<AuthPageShell artwork={false}><section><h1>登录结果</h1></section></AuthPageShell>);
  expect(screen.getAllByRole("main")).toHaveLength(1);
  expect(screen.getByText("SkyMythos.ai")).toBeTruthy();
  expect(screen.getByText("你的 AI 工程工作台")).toBeTruthy();
  expect(screen.getByRole("heading", { level: 1, name: "登录结果" })).toBeTruthy();
  expect(screen.getByText("SkyMythos · 从想法到交付")).toBeTruthy();
});

it("renders the split interactive showcase and single main landmark by default", () => {
  render(<AuthPageShell><section><h1>登录工程工作台</h1></section></AuthPageShell>);
  expect(screen.getAllByRole("main")).toHaveLength(1);
  expect(screen.getByText("SkyMythos.ai")).toBeTruthy();
  expect(screen.getByText("安全工作台认证")).toBeTruthy();
  expect(screen.getByRole("heading", { level: 1, name: "登录工程工作台" })).toBeTruthy();
  expect(screen.getByText("SkyMythos · 从想法到交付")).toBeTruthy();
});
