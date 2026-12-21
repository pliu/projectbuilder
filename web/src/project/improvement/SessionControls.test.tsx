import { act, fireEvent, render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { Failure, fakeProject, fakeServer, project, renderApp } from "../../testing";
import type { Project } from "../../api/types";
import { Improvements } from "./Improvements";

function active(session: string, number: number, version: number) {
  return project({
    version, allowed_improvements: ["discard", "steer"], run_state: "active",
    improvement: {
      stage: number === 1 ? "evaluate" : "inspect",
      deadline: new Date(Date.now() + 60_000).toISOString(), next_mission: "",
      cycles: [{ session, number, base: "abc", settings: { max_cycles: 3, automatic: true } }],
    } as Project["improvement"],
  });
}

test.each([
  ["same cycle", "a", 1, "Focus on latency"],
  ["next cycle", "a", 2, ""],
  ["new session", "b", 1, ""],
] as const)("discard expires on version change and drafts follow the cycle · %s", (_, session, number, expected) => {
  const actions = { run: vi.fn().mockResolvedValue(true), pending: false, error: null, dismiss: vi.fn() };
  const view = render(<Improvements project={active("a", 1, 41)} actions={actions} />);
  fireEvent.change(screen.getByLabelText("Next mission"), { target: { value: "Focus on latency" } });
  fireEvent.click(screen.getByText("Discard and stop"));
  expect(screen.getByText("Discard attempt")).toBeInTheDocument();
  view.rerender(<Improvements project={active(session, number, 42)} actions={actions} />);
  expect(screen.queryByText("Discard attempt")).toBeNull();
  expect(screen.getByLabelText("Next mission")).toHaveValue(expected);
  expect(actions.run).not.toHaveBeenCalled();
});

test("a quiet decision tab refreshes once at the deadline and keeps the owner's decision", async () => {
  vi.useFakeTimers();
  try {
    const p = active("a", 1, 41);
    p.run_state = "waiting";
    p.improvement!.stage = "decision";
    const read = vi.fn(() => ({
      ...p, allowed_improvements: Date.now() < Date.parse(p.improvement!.deadline)
        ? ["rerun", "accept", "reject"] : ["accept", "reject"],
    }));
    fakeServer({ "GET /projects/p1": read });
    renderApp("/projects/p1");
    await act(() => vi.advanceTimersByTimeAsync(100));
    expect(screen.getByText("Rerun evaluation")).toBeInTheDocument();
    expect(screen.getByText(/automatically accept or reject/)).toBeInTheDocument();
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(screen.queryByText("Rerun evaluation")).toBeNull();
    expect(screen.getByText("Accept improvement")).toBeInTheDocument();
    expect(screen.getByText("Reject improvement")).toBeInTheDocument();
    await act(() => vi.advanceTimersByTimeAsync(120_000));
    expect(read).toHaveBeenCalledTimes(2);
  } finally {
    vi.useRealTimers();
  }
});

test("the session shows a rejected steering command", async () => {
  const server = fakeProject(active("a", 1, 41));
  server.after("improve", new Failure(400, "Check these fields", { improvement: "Enter the next mission" }));
  renderApp("/projects/p1");
  fireEvent.click(await screen.findByText("Steer the next cycle"));
  fireEvent.change(screen.getByLabelText("Next mission"), { target: { value: "   " } });
  fireEvent.click(screen.getByText("Save mission"));
  expect(await screen.findByText("Enter the next mission")).toBeInTheDocument();
});
