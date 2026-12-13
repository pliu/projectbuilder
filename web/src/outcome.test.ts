import { expect, test } from "vitest";
import { outcome } from "./outcome";

test("describes the server's delivery choices", () => {
  const repository = "me/todo";
  expect(outcome({ kind: "none", repository: "" })).toMatch(/local repo/);
  expect(outcome({ kind: "local_branch", repository: "" })).toMatch(/local copy/);
  expect(outcome({ kind: "dry_run", repository })).toMatch(/nothing will be pushed/);
  expect(outcome({ kind: "pull_request", repository })).toMatch(/Pushes.*me\/todo/);
});
