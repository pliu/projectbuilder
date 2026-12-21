import { fireEvent, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { Failure, fakeProject, renderApp } from "../../testing";

test("completed projects show field and combined improvement validation errors", async () => {
  const server = fakeProject({ phase: "completed", run_state: "finished", allowed_actions: [], allowed_improvements: ["start"] });
  server.after("improve", new Failure(400, "Check these fields", {
    "improvement.mission": "Enter a mission",
    improvement: "Use at most 16000 bytes for the mission, scope and check together",
  }));
  renderApp("/projects/p1");
  fireEvent.click(await screen.findByRole("button", { name: "Improve this project" }));
  fireEvent.change(screen.getByLabelText("Mission"), { target: { value: "   " } });
  fireEvent.change(screen.getByLabelText("Allowed scope"), { target: { value: "x".repeat(16001) } });
  fireEvent.click(screen.getByRole("button", { name: "Assess project" }));
  expect(await screen.findByText("Enter a mission")).toBeInTheDocument();
  expect(screen.getByText(/Use at most 16000 bytes/)).toBeInTheDocument();
});

test("an invalid budget cannot silently start an unlimited session", async () => {
  const server = fakeProject({ phase: "completed", run_state: "finished", allowed_actions: [], allowed_improvements: ["start"] });
  renderApp("/projects/p1");
  fireEvent.click(await screen.findByRole("button", { name: "Improve this project" }));
  fireEvent.change(screen.getByLabelText("Mission"), { target: { value: "Faster search" } });
  fireEvent.change(screen.getByLabelText("Allowed scope"), { target: { value: "Search" } });
  const budget = screen.getByLabelText("Budget in USD");
  fireEvent.change(budget, { target: { value: "1e999" } });
  fireEvent.click(screen.getByText("Assess project"));
  expect(screen.getByText(/nonnegative dollar amount/)).toBeInTheDocument();
  expect(server.sent()).toEqual([]);
  fireEvent.change(budget, { target: { value: "0.10" } });
  expect(screen.queryByText(/nonnegative dollar amount/)).toBeNull();
});
