import { expect, test } from "vitest";
import { formatDollars, formatDuration, formatTime, runCost, runTime, totalCost, totalTime } from "./format";
import type { Run } from "./api/types";
import { run, usage } from "./testing";

test.each([
  [0, "0s"],
  [499, "0s"],
  [59_600, "1m 0s"],
  [192_000, "3m 12s"],
  [3_600_000, "1h 0m"],
  [90_061_000, "25h 1m"],
])("%i ms is %s", (ms, text) => expect(formatDuration(ms)).toBe(text));

test.each([
  [0, "$0.00"],
  [0.001, "<$0.01"],
  [0.005, "$0.01"],
  [1234.5, "$1,234.50"],
])("%f dollars is %s", (amount, text) => expect(formatDollars(amount)).toBe(text));

test.each([
  [{}, "$1.84"],
  [{ unknown_cost: 1 }, "at least $1.84 (1 turn unknown)"],
  [{ turns: 5, unknown_cost: 2 }, "at least $1.84 (2 turns unknown)"],
  [{ unknown_cost: 2, cost_usd: 0 }, "unknown (2 turns)"],
  [{ simulated: true }, "$1.84, simulated"],
  [{ estimated: true }, "$1.84, estimated"],
  [{ estimated: true, simulated: true }, "$1.84, estimated, simulated"],
  [{ simulated: true, unknown_cost: 1 }, "at least $1.84 (1 turn unknown), simulated"],
])("the cost of %j is %s", (change, text) => expect(totalCost(usage(change))).toBe(text));

test("a time that is partly or wholly unknown", () => {
  expect(totalTime(usage())).toBe("3m 12s");
  expect(totalTime(usage({ unknown_duration: 1 }))).toBe("at least 3m 12s (1 turn unknown)");
  expect(totalTime(usage({ unknown_duration: 2 }))).toBe("unknown (2 turns)");
});

test("the cost of one turn", () => {
  const ended = (change: Partial<Run>) => run({ status: "succeeded", ...change });
  expect(runCost(run())).toBe("");
  expect(runCost(run({ status: "interrupted", started_at: null }))).toBe("");
  expect(runCost(ended({}))).toBe("unknown");
  expect(runCost(ended({ cost_usd: 0.21, cost_source: "reported" }))).toBe("$0.21");
  expect(runCost(ended({ cost_usd: 0.21, cost_source: "calculated" }))).toBe("$0.21 (estimated)");
  expect(runCost(ended({ cost_usd: 0, cost_source: "simulated" }))).toBe("$0.00 (simulated)");
});

test("the time of one turn", () => {
  expect(runTime(run({ duration_ms: 192_000 }))).toBe("3m 12s");
  expect(runTime(run({ status: "interrupted" }))).toBe("unknown");
  expect(runTime(run({ status: "queued", started_at: null }))).toBe("not started");
});

test("times have a date unless they are today", () => {
  const now = new Date(2026, 11, 3, 15, 0);
  const at = (year: number, day: number) => formatTime(new Date(year, 11, day, 14, 2).toISOString(), now, "en-GB");
  expect(at(2026, 3)).toBe("14:02");
  expect(at(2026, 2)).toBe("2 Dec, 14:02");
  expect(at(2025, 3)).toBe("3 Dec 2025, 14:02");
});
