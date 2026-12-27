import { act, renderHook } from "@testing-library/react";
import { expect, test } from "vitest";
import { revision } from "../testing";
import { useComments } from "./comments";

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
