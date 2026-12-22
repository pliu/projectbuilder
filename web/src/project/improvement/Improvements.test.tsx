import { act, fireEvent, render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { Failure, fakeProject, fakeServer, project, renderApp } from "../../testing";
import type { Project } from "../../api/types";
import { Improvements } from "./Improvements";

async function openAssessment() {
  const server = fakeProject({ phase: "completed", run_state: "finished", allowed_actions: [], allowed_improvements: ["start"] });
  renderApp("/projects/p1");
  fireEvent.click(await screen.findByRole("button", { name: "Improve this project" }));
  return server;
}

test("completed projects show field and combined improvement validation errors", async () => {
  const server = await openAssessment();
  server.after("improve", new Failure(400, "Check these fields", {
    "improvement.mission": "Enter a mission",
    improvement: "Use at most 16000 bytes for the mission, scope and check together",
  }));
  fireEvent.change(screen.getByLabelText("Mission"), { target: { value: "   " } });
  fireEvent.change(screen.getByLabelText("Allowed scope"), { target: { value: "x".repeat(16001) } });
  fireEvent.click(screen.getByRole("button", { name: "Assess project" }));
  expect(await screen.findByText("Enter a mission")).toBeInTheDocument();
  expect(screen.getByText(/Use at most 16000 bytes/)).toBeInTheDocument();
});

function active(session = "a", number = 1, version = 41) {
  return project({
    version, allowed_improvements: ["discard", "steer"], run_state: "active",
    improvement: {
      stage: number === 1 ? "evaluate" : "inspect",
      deadline: new Date(Date.now() + 60_000).toISOString(), next_mission: "",
      cycles: [{ session, number, base: "abc", settings: { max_cycles: 3, automatic: true } }],
    } as Project["improvement"],
  });
}

test("extension adds time in the chosen units and respects the 30-day total", async () => {
  const p = active();
  p.allowed_improvements.push("extend");
  p.improvement!.cycles[0]!.settings.minutes = 1440;
  const actions = { run: vi.fn().mockResolvedValue(true), pending: false, error: null, dismiss: vi.fn() };
  render(<Improvements project={p} actions={actions} />);
  fireEvent.click(screen.getByText("Extend deadline"));
  const submit = screen.getByRole("button", { name: "Apply extension" });
  fireEvent.change(screen.getByLabelText("Extra time unit"), { target: { value: "days" } });
  const amount = screen.getByLabelText("Extra time");
  fireEvent.change(amount, { target: { value: "30" } });
  expect(submit).toBeDisabled();
  fireEvent.change(amount, { target: { value: "2" } });
  await act(async () => { fireEvent.click(submit); });
  expect(actions.run).toHaveBeenCalledWith("improve", { operation: "extend", version: 41, minutes: 2880 });
});

test.each([
  ["same cycle", "a", 1, "Focus on latency"],
  ["next cycle", "a", 2, ""],
  ["new session", "b", 1, ""],
] as const)("discard expires on version change and drafts follow the cycle · %s", (_, session, number, expected) => {
  const actions = { run: vi.fn().mockResolvedValue(true), pending: false, error: null, dismiss: vi.fn() };
  const view = render(<Improvements project={active()} actions={actions} />);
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
    const p = active();
    p.run_state = "waiting";
    p.improvement!.stage = "decision";
    const read = vi.fn(() => ({
      ...p, allowed_improvements: Date.now() < Date.parse(p.improvement!.deadline!)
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

test("a session without a deadline shows no time limit and schedules no deadline refresh", async () => {
  vi.useFakeTimers();
  try {
    const p = active();
    p.improvement!.deadline = null;
    const read = vi.fn(() => p);
    fakeServer({ "GET /projects/p1": read });
    renderApp("/projects/p1");
    await act(() => vi.advanceTimersByTimeAsync(100));
    expect(screen.getByText(/No time limit/)).toBeInTheDocument();
    expect(screen.queryByText("Extend deadline")).toBeNull();
    await act(() => vi.advanceTimersByTimeAsync(120_000));
    expect(read).toHaveBeenCalledTimes(1);
  } finally {
    vi.useRealTimers();
  }
});

test("the session shows a rejected steering command", async () => {
  const server = fakeProject(active());
  server.after("improve", new Failure(400, "Check these fields", { improvement: "Enter the next mission" }));
  renderApp("/projects/p1");
  fireEvent.click(await screen.findByText("Steer the next cycle"));
  fireEvent.change(screen.getByLabelText("Next mission"), { target: { value: "   " } });
  fireEvent.click(screen.getByText("Save mission"));
  expect(await screen.findByText("Enter the next mission")).toBeInTheDocument();
});

test("the backlog shows remaining choices and keeps their original IDs on selection", async () => {
  const p = active("a", 2);
  const i = p.improvement!;
  i.stage = "build";
  const cycle = i.cycles[0]!;
  cycle.backlog_age = 1;
  const idea = { priority: "medium", effort: "small", benefit: "Fewer steps", evidence: "Extra click", criteria: ["Remove a step"], reason: "" };
  cycle.proposals = [
    { ...idea, id: "a", title: "Current change", status: "selected" },
    { ...idea, id: "b", title: "Shortcuts", status: "open" },
    { ...idea, id: "c", title: "Quick menu", status: "deferred" },
    { ...idea, id: "d", title: "Already dismissed", status: "dismissed" },
  ];
  cycle.selected = "a";
  const actions = { run: vi.fn().mockResolvedValue(true), pending: false, error: null, dismiss: vi.fn() };
  const view = render(<Improvements project={p} actions={actions} />);
  expect(screen.getByText(/backlog ranked 1 cycle ago/)).toBeVisible();
  fireEvent.click(screen.getByText("Improvement backlog · 2 remaining"));
  expect(screen.getByText("Shortcuts")).toBeVisible();
  expect(screen.getByText("Quick menu").parentElement).toHaveTextContent("medium priority · deferred");
  expect(screen.queryByText(/Already dismissed/)).toBeNull();
  i.stage = "select";
  p.run_state = "waiting";
  p.allowed_improvements = ["select", "defer", "dismiss"];
  cycle.selected = "";
  cycle.proposals = cycle.proposals.slice(1);
  view.rerender(<Improvements project={p} actions={actions} />);
  expect(screen.getByRole("heading", { name: /Shortcuts · medium priority/ })).toBeVisible();
  await act(async () => { fireEvent.click(screen.getAllByText("Build this improvement")[0]!); });
  expect(actions.run).toHaveBeenCalledWith("improve", { version: 41, operation: "select", proposal: "b", text: "Shortcuts\nFewer steps" });
});
