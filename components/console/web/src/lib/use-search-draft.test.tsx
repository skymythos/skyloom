// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { useState } from "react";
import { useSearchDraft } from "./use-search-draft";

afterEach(() => { cleanup(); vi.useRealTimers(); });

function Search({ initial = "first" }: { initial?: string }) {
  const [applied, setApplied] = useState(initial);
  const [scope, setScope] = useState("a");
  const [draft, setDraft] = useSearchDraft(applied, setApplied, scope);
  return <><input aria-label="search" value={draft} onChange={event => setDraft(event.target.value)} /><output>{applied}</output><button onClick={() => setApplied(initial)}>initial</button><button onClick={() => setApplied("history")}>history</button><button onClick={() => setScope("b")}>scope</button></>;
}

it("keeps typing local, applies only after a pause, and cancels stale work after history or scope changes", () => {
  vi.useFakeTimers();
  render(<Search />);
  const input = screen.getByRole("textbox") as HTMLInputElement;
  fireEvent.change(input, { target: { value: "draft" } });
  expect(screen.getByRole("status").textContent).toBe("first");
  act(() => vi.advanceTimersByTime(300));
  expect(screen.getByRole("status").textContent).toBe("draft");
  fireEvent.change(input, { target: { value: "pending" } });
  fireEvent.click(screen.getByText("history"));
  expect(input.value).toBe("history");
  act(() => vi.advanceTimersByTime(300));
  expect(screen.getByRole("status").textContent).toBe("history");
  fireEvent.change(input, { target: { value: "other pending" } });
  fireEvent.click(screen.getByText("scope"));
  expect(input.value).toBe("history");
  act(() => vi.advanceTimersByTime(300));
});

it("does not resurrect a submitted draft when history returns to the initial empty query", () => {
  vi.useFakeTimers();
  render(<Search initial="" />);
  const input = screen.getByRole("textbox") as HTMLInputElement;
  fireEvent.change(input, { target: { value: "B" } });
  act(() => vi.advanceTimersByTime(300));
  expect(screen.getByRole("status").textContent).toBe("B");
  fireEvent.click(screen.getByText("initial"));
  expect(input.value).toBe("");
  act(() => vi.advanceTimersByTime(1000));
  expect(input.value).toBe("");
  expect(screen.getByRole("status").textContent).toBe("");
});
