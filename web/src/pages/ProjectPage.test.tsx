import { screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { fakeServer, project, renderApp, task } from "../testing";

const show = async (change: Parameters<typeof project>[0]) => {
  fakeServer({ "GET /projects/p1": () => project(change) });
  renderApp("/projects/p1");
  await screen.findByRole("heading", { name: "Todo app" });
};

test("shows how far the project is", async () => {
  const done = task({ status: "done_with_issues", finished_at: "2026-12-03T10:00:00Z" });
  await show({ phase: "implementation", tasks: [done, task({ number: 2 }), task({ number: 3 })] });
  const phases = within(screen.getByRole("list", { name: "Phases" })).getAllByRole("listitem");
  expect(phases.map((p) => p.textContent)).toEqual([
    "Setup (done)",
    "Planning (done)",
    "Approval (done)",
    "Breakdown (done)",
    "Implementation1 of 3 tasks",
    "Delivery",
  ]);
  expect(phases[4]).toHaveAttribute("aria-current", "step");
});

test("a completed project has no current phase", async () => {
  await show({ phase: "completed", run_state: "finished", tasks: [task({ status: "done_with_issues" })] });
  expect(screen.getByText("Completed with open issues")).toBeInTheDocument();
  expect(screen.getByText("Delivery")).toHaveTextContent("Delivery (done)");
  expect(document.querySelector("[aria-current=step]")).toBeNull();
});

test("a cancelled project has no phases", async () => {
  await show({ phase: "cancelled", run_state: "finished" });
  expect(screen.getByText("Cancelled")).toBeInTheDocument();
  expect(screen.queryByRole("list", { name: "Phases" })).not.toBeInTheDocument();
});

test("an unknown project", async () => {
  fakeServer({});
  renderApp("/projects/x");
  expect(await screen.findByRole("alert")).toHaveTextContent("There is nothing at this address.");
});
