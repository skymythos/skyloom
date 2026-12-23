// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { Link, MemoryRouter, useLocation } from "react-router-dom";
import { listNavigationState, listReturnSearch, observationListKeys, useListReturn } from "./list-navigation";

afterEach(cleanup);

it("only restores allowed list fields within the original workspace and resource", () => {
  const state = listNavigationState("/w/a/observability", "scope=runs&page=3&return=recursive&token=secret", observationListKeys);
  expect(listReturnSearch(state, "/w/a/observability", observationListKeys)).toBe("scope=runs&page=3");
  expect(listReturnSearch(state, "/w/b/observability", observationListKeys, "scope=overview")).toBe("scope=overview");
  expect(listReturnSearch({ consoleListReturn: { pathname: "/w/a/observability", search: 12 } }, "/w/a/observability", observationListKeys)).toBe("");
  expect(listReturnSearch(null, "/w/a/observability", observationListKeys)).toBe("");
  expect(listNavigationState("/w/a/observability", `search=${"a".repeat(2049)}`, observationListKeys).consoleListReturn.search).toBe("");
});

function ReturnJourney() {
  const location = useLocation();
  const query = new URLSearchParams(location.search);
  const back = useListReturn("/w/a/observability", observationListKeys, query.get("return") ?? "scope=runs", "return");
  return <><output data-testid="location">{location.pathname}{location.search}</output><Link to="/w/a/observability/run-1/worknodes/step?attempt=1" state={back.state}>node</Link><Link to={back.href}>list</Link></>;
}

it("migrates a legacy return query into history state and carries it through a clean node link", async () => {
  render(<MemoryRouter initialEntries={["/w/a/observability/run-1?return=scope%3Druns%26page%3D3%26return%3Drecursive"]}><ReturnJourney /></MemoryRouter>);
  await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/a/observability/run-1"));
  expect(screen.getByRole("link", { name: "node" }).getAttribute("href")).toBe("/w/a/observability/run-1/worknodes/step?attempt=1");
  fireEvent.click(screen.getByRole("link", { name: "node" }));
  expect(screen.getByRole("link", { name: "list" }).getAttribute("href")).toBe("/w/a/observability?scope=runs&page=3");
});
