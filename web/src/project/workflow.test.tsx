import { MemoryRouter } from "react-router";
import type { Iteration } from "../api/types";
import { IterationView } from "./Iteration";
import { act, fireEvent, render, renderHook, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { fakeProject, finding, renderApp, revision, run } from "../testing";
import { useComments } from "./comments";
import { useSharedDraft } from "../draft";

test("two editors can keep comments on different parts of the design", () => {
  const r = revision();
  const open = () => renderHook(() => useComments("design", [r], r, []));
  const first = open();
  const second = open();
  act(() => first.result.current.replace("overview.md", [{ document: "overview.md", body: "a" }]));
  act(() => second.result.current.replace("", [{ document: "", body: "b" }]));
  const reopened = open();
  expect(reopened.result.current.unsent.map((c) => c.body).sort()).toEqual(["a", "b"]);
});

test("concurrent edits to the same comment survive and storage events refresh other tabs", () => {
  const r = revision();
  const open = () => renderHook(() => useComments("concurrent", [r], r, []));
  const first = open();
  act(() => first.result.current.replace("", [{ document: "", body: "start" }]));
  const second = open();
  act(() => first.result.current.replace("", [{ document: "", body: "first" }]));
  act(() => second.result.current.replace("", [{ document: "", body: "second" }]));
  act(() => { window.dispatchEvent(new StorageEvent("storage", { key: "draft:comments:concurrent:1" })); });
  expect(first.result.current.unsent.map((c) => c.body).sort()).toEqual(["first", "second"]);
});

test("editing a second comment does not bring back a stale first comment", () => {
  const r = revision();
  const open = () => renderHook(() => useComments("multiple", [r], r, []));
  const pair = (...bodies: string[]) => bodies.map((body) => ({ document: "", body }));
  const first = open();
  act(() => first.result.current.replace("", pair("a", "b")));
  const second = open();
  act(() => first.result.current.replace("", pair("edited a", "b")));
  act(() => second.result.current.replace("", pair("a", "edited b")));
  expect(open().result.current.unsent.map((c) => c.body).sort()).toEqual(["edited a", "edited b"]);
});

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

test("a cancel confirmation expires when a later build appears", async () => {
  const first = {
    number: 1, brief: "a", start_sha: "abc", end_sha: "", revision: 1, last_task: 1,
    pr_url: "", finished_at: null, product_review: null,
  };
  const server = fakeProject({ builds: [first], phase: "delivery" });
  renderApp("/projects/p1");
  fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));
  expect(screen.getByRole("button", { name: "Cancel the project" })).toBeInTheDocument();
  server.change({ builds: [
    { ...first, end_sha: "def", finished_at: "2026-12-14T12:00:00Z" },
    { ...first, number: 2, brief: "b", start_sha: "def" },
  ] });
  await screen.findByText("Build 2");
  expect(screen.queryByRole("button", { name: "Cancel the project" })).toBeNull();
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

test("a pending revision discarded with its build leaves no drafts in the next build", () => {
  const first = revision({ number: 1, decision: "pending" });
  const review = renderHook(() => useComments("audit", [first], first, [{ number: 1, revision: 1 }]));
  act(() => review.result.current.replace("", [{ document: "", body: "only for discarded build" }]));
  review.unmount();

  // Discard leaves the previous design pending. The next build gets revision 2.
  const second = revision({ number: 2, decision: "pending" });
  const next = renderHook(() => useComments("audit", [first, second], second, [
    { number: 1, revision: 1 }, { number: 2, revision: 2 },
  ]));
  expect(next.result.current.unsent).toEqual([]);
});
