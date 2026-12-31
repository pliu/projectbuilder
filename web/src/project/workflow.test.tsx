import { MemoryRouter } from "react-router";
import type { Iteration, Project } from "../api/types";
import { IterationView } from "./Iteration";
import { act, fireEvent, render, renderHook, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { fakeProject, finding, renderApp, run } from "../testing";
import { useSharedDraft } from "../draft";

test("answers to different questions in two tabs are all kept", () => {
  const key = "draft:answers:tabs:1";
  const open = () => renderHook(() => useSharedDraft<Record<string, string>>(key, {})).result;
  const first = open();
  const second = open();
  act(() => first.current[1]((now) => ({ ...now, a: "one" })));
  act(() => second.current[1]((now) => ({ ...now, b: "two" })));
  expect(open().current[0]).toEqual({ a: "one", b: "two" });
  act(() => { window.dispatchEvent(new StorageEvent("storage", { key })); });
  expect(first.current[0]).toEqual({ a: "one", b: "two" });
  act(() => first.current[2]()); // sent
  act(() => { window.dispatchEvent(new StorageEvent("storage", { key })); });
  expect(second.current[0]).toEqual({});
  expect(localStorage.getItem(key)).toBeNull();
});

test("a full browser storage does not bring back older answers", () => {
  const key = "draft:answers:full:1";
  const { result } = renderHook(() => useSharedDraft<Record<string, string>>(key, {}));
  const type = (id: string, text: string) => act(() => result.current[1]((now) => ({ ...now, [id]: text })));
  type("a", "short");
  const full = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("quota exceeded"); });
  type("a", "a longer answer");
  type("b", "two");
  expect(result.current[0]).toEqual({ a: "a longer answer", b: "two" });
  full.mockRestore();
  type("b", "three");
  expect(JSON.parse(localStorage.getItem(key)!)).toEqual({ a: "a longer answer", b: "three" });
  act(() => result.current[2]());
  expect(localStorage.getItem(key)).toBeNull();
});

test("a question about unfinished work expires when the project changes", async () => {
  const paused: Partial<Project> = { run_state: "paused", allowed_actions: ["resume", "discard_work", "cancel"] };
  const server = fakeProject({ ...paused, version: 7 });
  renderApp("/projects/p1");
  fireEvent.click(await screen.findByRole("button", { name: "Discard unfinished work" }));
  expect(screen.getByRole("button", { name: "Discard it" })).toBeInTheDocument();
  server.change({ ...paused, version: 8 });
  await screen.findByRole("button", { name: "Discard unfinished work" });
  expect(screen.queryByRole("button", { name: "Discard it" })).toBeNull();
});

test("the response to the last task review is shown as the final fixes", () => {
  const review: Iteration = {
    task: 1, after_task: 0, task_title: "Storage", stage: "correctness", iteration: 3,
    implementer: null, review_complete: true, reviewers: [run({ kind: "review", status: "succeeded" })],
    findings: [finding({ title: "Lost write", response_action: "fixed" })],
  };
  const fix: Iteration = { ...review, iteration: 4, reviewers: [], findings: [], implementer: run({ kind: "implement", status: "succeeded" }) };
  render(
    <MemoryRouter>
      <IterationView projectId="p1" iteration={review} all={[review, fix]} />
    </MemoryRouter>,
  );
  expect(screen.getByText(/Responses in final fixes/)).toBeInTheDocument();
});
