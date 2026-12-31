import { screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import type { ProjectSummary } from "../api/types";
import { formatTime } from "../format";
import { Failure, fakeServer, noUsage, renderApp, run, summary, usage } from "../testing";

const until = "2026-12-03T14:02:00Z";
const held = run({ status: "queued", not_before: until });

// In the order in which they should be shown.
const statuses: [string, Partial<ProjectSummary>][] = [
  ["Needs your answers", { phase: "planning", run_state: "waiting" }],
  ["Needs your review", { phase: "approval", run_state: "waiting" }],
  ["Needs attention", { phase: "implementation", run_state: "failed" }],
  ["Working", { phase: "implementation", run_state: "active", tasks_total: 5, tasks_finished: 2, current_run: run() }],
  [`Waiting for claude until ${formatTime(until)}`, { run_state: "active", current_run: held }],
  ["Paused", { run_state: "paused" }],
  ["Completed", { phase: "completed", run_state: "finished", tasks_total: 1, tasks_finished: 1 }],
  ["Completed with open issues", { phase: "completed", run_state: "finished", has_issues: true }],
  ["Cancelled", { phase: "cancelled", run_state: "finished" }],
  ["Nothing built yet", { phase: "completed", run_state: "finished", blank: true }],
];

test("shows every status, with the projects that need the user first", async () => {
  const projects = statuses.map(([text, change]) => summary({ id: text, name: `Project: ${text}`, ...change }));
  // The server's order differs, but keeps the order within each group.
  fakeServer({ "GET /projects": () => [...projects.slice(6), ...projects.slice(3, 6), ...projects.slice(0, 3)] });
  renderApp("/");
  const rows = await screen.findAllByRole("listitem");
  expect(rows.map((r) => within(r).getByRole("link").textContent)).toEqual(projects.map((p) => p.name));
  rows.forEach((row, i) => expect(within(row).getByText(statuses[i]![0])).toBeInTheDocument());
  expect(rows[3]).toHaveTextContent("Implementation2 of 5 tasks");
  expect(rows[6]).toHaveTextContent("1 of 1 task");
});

test("shows total time and cost", async () => {
  fakeServer({
    "GET /projects": () => [
      summary({ id: "1", usage: usage({ turns: 4, unknown_cost: 1, simulated: true }) }),
      summary({ id: "2", usage: usage({ simulated: true }) }),
      summary({ id: "3", usage: noUsage }),
    ],
  });
  renderApp("/");
  const rows = await screen.findAllByRole("listitem");
  expect(rows[0]).toHaveTextContent("3m 12s at least $1.84 (1 turn unknown), simulated");
  expect(rows[1]).toHaveTextContent("$1.84, simulated");
  expect(rows[2]).toHaveTextContent("No agent time yet");
  expect(rows[2]).not.toHaveTextContent("$");
});

test("explains the process when there are no projects", async () => {
  fakeServer({ "GET /projects": () => [] });
  renderApp("/");
  expect(await screen.findByRole("heading", { name: "No projects yet" })).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "New project" })).toHaveAttribute("href", "/projects/new");
});

test("says why the list can't be shown", async () => {
  fakeServer({ "GET /projects": () => new Failure(500, "Something went wrong on the server.") });
  renderApp("/");
  expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong on the server.");
});

test("an unknown address", () => {
  fakeServer({});
  renderApp("/nowhere");
  expect(screen.getByRole("heading", { name: /nothing at this address/ })).toBeInTheDocument();
});
