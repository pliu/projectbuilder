import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import type { Event, HistoryEntry, Iteration, Project, TaskDetails } from "../api/types";
import { comment, Failure, FakeEventSource, fakeServer, finding, later, project, renderApp, revision, run, task, usage } from "../testing";

async function open(address: string, p: Partial<Project> = {}, handlers: Parameters<typeof fakeServer>[0] = {}) {
  const server = fakeServer({
    "GET /projects/p1": () => project(p),
    "GET /projects/p1/runs": () => [],
    "GET /projects/p1/history": () => [],
    ...handlers,
  });
  renderApp(`/projects/p1/${address}`);
  await screen.findByRole("heading", { name: "Todo app" });
  return server;
}

const ended = { status: "succeeded", finished_at: "2026-12-03T10:03:12Z", duration_ms: 192_000 } as const;

const iteration = (change: Partial<Iteration> = {}): Iteration => ({
  task: 1,
  task_title: "Storage",
  after_task: 0,
  stage: "correctness",
  iteration: 1,
  implementer: run({ id: "i1", kind: "implement", summary: "Wrote it", cost_usd: 0.5, cost_source: "reported", ...ended }),
  review_complete: true,
  additional_reviewers: [],
  reviewer: run({ id: "r1", kind: "review", summary: "Two problems", agent: "codex", ...ended }),
  findings: [
    finding({ title: "Loses data", body: "On a crash", file: "a.go", line: 12, response_action: "fixed", response_note: "Syncs now" }),
    finding({ title: "Slow", file: "b.go", response_action: "disputed", response_note: "It is fast" }),
  ],
  ...change,
});

const cleanup = iteration({
  stage: "cleanup", task: 0, after_task: 1, task_title: "build 1",
  implementer: null,
  findings: [finding({ kind: "cleanup", title: "Repeats itself" })],
});

const entry = (at: string, change: Partial<HistoryEntry>): HistoryEntry => ({
  at,
  round: null,
  planner: null,
  revision: null,
  iteration: null,
  event: null,
  ...change,
});

const event = (id: number, change: Partial<Event> = {}): Event => ({
  id,
  type: "task_started",
  message: `Event ${id}`,
  actor: "system",
  created_at: "2026-12-03T10:00:00Z",
  task: 0,
  ...change,
});

/** The items of the open tab, without those of the phases above it. */
const items = () => within(screen.getAllByRole("list").at(-1)!).getAllByRole("listitem");

// Tasks

test("lists tasks with status, time and cost", async () => {
  await open("tasks", {
    tasks: [
      task({ status: "done", iteration: 3, usage: usage() }),
      task({ number: 2, title: "Interface", status: "reviewing", iteration: 2, usage: usage({ unknown_cost: 1 }) }),
      task({ number: 3, title: "Rest" }),
    ],
  });
  expect(items().map((i) => i.textContent)).toEqual([
    expect.stringMatching(/^1\. StorageDone: correctness, iteration 3 of 33m 12s.*\$1\.84/),
    expect.stringMatching(/^2\. InterfaceIn review: correctness, iteration 2 of 3.*at least \$1\.84/),
    "3. RestNot started",
  ]);
});

test("open cleanup suggestions belong to the build review", async () => {
  await open("tasks", {
    tasks: [task({ status: "done", iteration: 1 })],
    build_reviews: [task({ number: 0, after_task: 1, stage: "cleanup", iteration: 3, status: "done", open_cleanups: 1 })],
  });
  expect(screen.getByText("Done: cleanup, round 3 of 3, 1 optional suggestion open")).toBeInTheDocument();
});

test("without tasks", async () => {
  await open("tasks");
  expect(screen.getByText("Tasks are written after you approve the design.")).toBeInTheDocument();
});

test("a task shows its document, iterations, findings and responses", async () => {
  const details: TaskDetails = {
    ...task({ status: "done", iteration: 2, commit: "0123456789abcdef", finished_at: "2026-12-03T11:00:00Z", usage: usage() }),
    document: "# Storage document",
    iterations: [iteration(), iteration({ iteration: 2, findings: [] })],
  };
  await open("tasks/1", { tasks: [details] }, { "GET /projects/p1/tasks/1": () => details });
  expect(await screen.findByRole("heading", { name: "Task 1: Storage" })).toBeInTheDocument();
  expect(screen.getByText(/Done: correctness, iteration 2 of 3/)).toHaveTextContent("commit 0123456789");
  expect(screen.getByText("Storage document")).toBeInTheDocument();

  const correctness = within(screen.getByRole("heading", { name: "Correctness" }).parentElement!);
  expect(correctness.getByText("Loses data").parentElement).toHaveTextContent("Defect in a.go:12On a crashFixed: Syncs now");
  expect(correctness.getByText("Slow").parentElement).toHaveTextContent("Defect in b.goDisputed: It is fast");
  expect(correctness.getByText(/^Responses in iteration 2/)).toHaveTextContent("Turn");
  expect(correctness.getByText("Reviewer: nothing found")).toBeInTheDocument();
  expect(correctness.getAllByRole("link", { name: "Turn" })[0]).toHaveAttribute("href", "/projects/p1/turns/i1");
  expect(screen.queryByRole("heading", { name: "Cleanup" })).not.toBeInTheDocument();
});

test("a parallel build review shows each report and links to each turn", async () => {
  const second = run({ id: "r2", agent: "agy", kind: "review", summary: "Extra evidence", ...ended });
  const review = { ...cleanup, additional_reviewers: [second] };
  await open("history", {}, { "GET /projects/p1/history": () => [entry(ended.finished_at, { iteration: review })] });
  expect(await screen.findByText("Two problems")).toBeInTheDocument();
  expect(screen.getByText("Extra evidence")).toBeInTheDocument();
  expect(screen.getByText("Repeats itself").parentElement).toHaveTextContent("Cleanup, optional");
  for (const id of ["r1", "r2"]) {
    expect(screen.getAllByRole("link", { name: "Turn" }).map(link => link.getAttribute("href"))).toContain(`/projects/p1/turns/${id}`);
  }
});

test("partial review reports cannot imply a clean review", async () => {
  const partial = iteration({ after_task: 1, task: 0, review_complete: false, findings: [] });
  await open("history", {}, { "GET /projects/p1/history": () => [entry(ended.finished_at, { iteration: partial })] });
  expect(await screen.findByText("Review incomplete · 1 report received")).toBeInTheDocument();
  expect(screen.queryByText("Reviewer: nothing found")).not.toBeInTheDocument();
});

test("a finding can wait for a response", async () => {
  await open("history", {}, { "GET /projects/p1/history": () => [entry(ended.finished_at, { iteration: cleanup })] });
  expect(await screen.findByText("No response yet")).toBeInTheDocument();
});

test("a task's document stays open when the first iteration arrives", async () => {
  let details: TaskDetails = { ...task({ status: "implementing" }), document: "Read me", iterations: [] };
  await open("tasks/1", { tasks: [details] }, { "GET /projects/p1/tasks/1": () => details });
  const document = (await screen.findByText("Read me")).closest("details");
  expect(document).toHaveAttribute("open");
  details = { ...details, iterations: [iteration()] };
  FakeEventSource.latest.send({ project_id: "p1", type: "task_implemented" });
  await screen.findByRole("heading", { name: "Correctness" });
  expect(document).toHaveAttribute("open");
});

test("an unknown task", async () => {
  await open("tasks/9");
  expect(await screen.findByRole("alert")).toHaveTextContent("There is nothing at this address.");
});

// History

const history: HistoryEntry[] = [
  entry("2026-12-03T10:00:00Z", {
    planner: run({ id: "first", cost_usd: 0.1, cost_source: "reported", ...ended }),
    round: {
      number: 1,
      questions: [
        { id: "a", text: "Who uses it?", why: "", options: [], answer: "Me" },
        { id: "b", text: "How fast?", why: "", options: [], answer: "" },
      ],
      created_at: "2026-12-03T10:00:00Z",
      answered_at: "2026-12-03T10:01:00Z",
      answered_by: "local",
    },
  }),
  entry("2026-12-03T10:10:00Z", {
    planner: run({ id: "second", summary: "", cost_usd: 0.2, cost_source: "calculated", ...ended }),
    revision: revision({
      comments: [comment({ document: "overview.md", body: "Use SQLite", response_action: "changed", response_note: "Done so", response_revision: 2 })],
      decision: "changes_requested",
      decided_at: "2026-12-03T10:11:00Z",
      decided_by: "local",
    }),
  }),
  entry("2026-12-03T10:15:00Z", { planner: run({ id: "third", ...ended }), revision: revision({ number: 2, decision: "approved" }) }),
  entry("2026-12-03T10:20:00Z", { iteration: iteration() }),
  entry("2026-12-03T10:25:00Z", { event: event(8, { type: "failed", message: "The agent is blocked", task: 2 }) }),
  entry("2026-12-03T10:26:00Z", { event: event(9, { type: "retried", message: "Retried with guidance: use port 80", actor: "local", task: 2 }) }),
  entry("2026-12-03T10:30:00Z", { iteration: iteration({ task: 2, task_title: "Interface", findings: [] }) }),
];

const withHistory = {
  "GET /projects/p1/history": () => history,
};

test("the history has every exchange with its turn", async () => {
  await open("history", {}, withHistory);
  const text = (name: string | RegExp) => screen.getByRole("heading", { name }).parentElement!;
  await screen.findByRole("heading", { name: "Questions, round 1" });
  await waitFor(() => expect(text("Questions, round 1")).toHaveTextContent("$0.10"));
  expect(text("Questions, round 1")).toHaveTextContent(/Who uses it\?Me.*How fast\?Left to the planner/);
  expect(within(text("Questions, round 1")).getByRole("link", { name: "Turn" })).toHaveAttribute("href", "/projects/p1/turns/first");
  expect(within(text("Design revision 1")).getAllByRole("link", { name: "Turn" })[0]).toHaveAttribute("href", "/projects/p1/turns/second");
  expect(text("Design revision 1")).toHaveTextContent(/Use SQLiteChanged: Done so.*Changes requested by local/);
  const responses = within(screen.getByText(/^Responses in/));
  expect(responses.getByRole("link", { name: "revision 2" })).toHaveAttribute("href", "/projects/p1/design?revision=2");
  expect(responses.getByRole("link", { name: "Turn" })).toHaveAttribute("href", "/projects/p1/turns/third");
  expect(text("Task 1, Storage: correctness, iteration 1")).toHaveTextContent(/Loses data.*Fixed: Syncs now/);
  expect(text("Stopped by a problem (task 2)")).toHaveTextContent("The agent is blocked");
  expect(text("Retried (task 2)")).toHaveTextContent("use port 80");
  expect(screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent)).toEqual(
    expect.arrayContaining(["Planning", "Design review", "Implementation", "Retries"]),
  );
});

test("the history can be filtered by kind and by task", async () => {
  await open("history", { tasks: [task(), task({ number: 2, title: "Interface" })] }, withHistory);
  const filter = await screen.findByLabelText("Show");
  const entries = () => screen.getAllByRole("heading", { level: 3 }).map((h) => h.textContent);
  expect(entries()).toHaveLength(7);
  const planning = screen.getByRole("heading", { name: "Planning" }).closest("details")!;
  planning.open = false;
  fireEvent.change(filter, { target: { value: "review" } });
  expect(entries()).toEqual(["Design revision 1", "Design revision 2"]);
  expect(screen.getByRole("heading", { name: "Design review" }).closest("details")).toHaveAttribute("open");
  fireEvent.change(filter, { target: { value: "task-2" } });
  expect(entries()).toEqual(["Stopped by a problem (task 2)", "Retried (task 2)", "Task 2, Interface: correctness, iteration 1"]);
});

test("the history does not depend on a second request for turns", async () => {
  const runs = vi.fn(() => new Failure(500, "Unavailable"));
  await open("history", {}, { ...withHistory, "GET /projects/p1/runs": runs });
  expect(await screen.findByRole("heading", { name: "Questions, round 1" })).toBeInTheDocument();
  expect(runs).not.toHaveBeenCalled();
});

test("without history", async () => {
  await open("history");
  expect(await screen.findByText("Questions, reviews and their answers appear here.")).toBeInTheDocument();
});

// Turns

const rows = (table: HTMLElement) =>
  within(table)
    .getAllByRole("row")
    .slice(1)
    .map((r) => [...r.children].map((c) => c.textContent));

test("turns show batch, build and task in order whenever assigned", async () => {
  await open("turns", {}, {
    "GET /projects/p1/runs": () => [
      run({ id: "inspect", kind: "inspect", batch: 1, build: 0 }),
      run({ id: "rank", kind: "rank", batch: 1, build: 0 }),
      run({ id: "plan", kind: "plan", batch: 1, build: 1 }),
      run({ id: "task", kind: "implement", batch: 1, build: 1, task: 2, stage: "correctness", iteration: 1 }),
      run({ id: "later", kind: "plan", batch: 1, build: 4 }),
      run({ id: "manual", kind: "plan", batch: 0, build: 1 }),
    ],
  });
  await screen.findByRole("link", { name: "Batch 1 · Inspecting the product" });
  expect(rows(screen.getByRole("table", { name: "Agent turns" })).map(([title]) => title)).toEqual([
    "Batch 1 · Inspecting the product",
    "Batch 1 · Ranking improvement proposals",
    "Batch 1 · Build 1 · Planning",
    "Batch 1 · Build 1 · Task 2 · Implementation, iteration 1",
    "Batch 1 · Build 4 · Planning",
    "Build 1 · Planning",
  ]);
});

test("filters combine and clear without changing the project usage", async () => {
  await open("turns", { usage: usage({ turns: 3 }) }, {
    "GET /projects/p1/runs": () => [
      run({ id: "one", agent: "codex", status: "failed" }),
      run({ id: "two", agent: "codex", ...ended }),
      run({ id: "three", agent: "claude", ...ended }),
    ],
  });
  const agent = await screen.findByLabelText("Filter by agent");
  const result = screen.getByLabelText("Filter by result");
  expect(screen.getByText("Usage breakdown").parentElement).not.toHaveAttribute("open");
  fireEvent.change(agent, { target: { value: "codex" } });
  expect(screen.getByText("2 turns")).toBeVisible();
  fireEvent.change(result, { target: { value: "failed" } });
  expect(screen.getByText("1 turn")).toBeVisible();
  expect(screen.getByText("Failed", { selector: ".result" })).toBeVisible();
  fireEvent.click(screen.getByText("Usage breakdown"));
  expect(rows(screen.getByRole("table", { name: "Totals" }))[0]?.[1]).toBe("3");
  fireEvent.change(agent, { target: { value: "claude" } });
  fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
  expect(screen.getByText("3 turns")).toBeVisible();
  expect(agent).toHaveValue("");
  expect(result).toHaveValue("");
});

test("build turns match each response to the parallel review in the same round", async () => {
  const round = { task: 0, build: 3, batch: 3, iteration: 1, stage: "correctness" } as const;
  await open("turns", {}, {
    "GET /projects/p1/runs": () => [
      run({ ...round, id: "fix", kind: "implement", agent: "codex" }),
      run({ ...round, id: "review", kind: "review" }),
    ],
  });
  await screen.findByRole("link", { name: "Batch 3 · Build 3 · Response to correctness review, round 1" });
  expect(screen.getByRole("link", { name: "Batch 3 · Build 3 · Correctness review, round 1" })).toBeInTheDocument();
});

test("the last build round can still receive a response after review", async () => {
  const first = iteration({ after_task: 3, task: 0, task_title: "build 1" });
  const last = { ...first, iteration: 3, implementer: null, findings: [finding({ response_action: "" })] };
  await open("history", {}, {
    "GET /projects/p1/history": () => [first, last].map(it => entry(ended.finished_at, { iteration: it })),
  });
  await screen.findByText("No response yet");
  expect(screen.getByText(/Full correctness review .*round 1/).parentElement).toHaveTextContent(/Two problems.*Implementer response.*Wrote it/);
  expect(screen.queryByText(/Responses in iteration/)).toBeNull();
});

test("has a row for each turn, whatever came of it", async () => {
  vi.useFakeTimers({ now: new Date("2026-12-03T10:00:05Z"), toFake: ["Date", "setInterval", "clearInterval"] });
  await open("turns", {}, {
    "GET /projects/p1/runs": () => [
      run({ id: "5", kind: "review", stage: "cleanup", task: 0, iteration: 2 }),
      run({ id: "4", status: "failed", duration_ms: 1000, model: "opus" }),
      run({ id: "3", status: "interrupted" }),
      run({ id: "2", status: "queued", started_at: null }),
      run({ id: "1", cost_usd: 0.21, cost_source: "calculated", ...ended }),
    ],
  });
  await screen.findByRole("link", { name: "Build 1 · Cleanup review, round 2" });
  const table = () => rows(screen.getByRole("table", { name: "Agent turns" })).map(([, agent, result, , time, cost]) => [agent, result, time, cost]);
  expect(table()).toEqual([
    ["claude", "Running", "5s", ""],
    ["claude, opus", "Failed", "1s", "unknown"],
    ["claude", "Interrupted", "unknown", "unknown"],
    ["claude", "Waiting for a free slot", "not started", ""],
    ["claude", "Succeeded", "3m 12s", "$0.21 (estimated)"],
  ]);
  act(() => void vi.advanceTimersByTime(2000));
  expect(table()[0]).toEqual(["claude", "Running", "7s", ""]);
});

test("a calculated cost is marked in its row and counted in the total", async () => {
  const total = usage({ turns: 1, cost_usd: 0.21 });
  await open(
    "turns",
    { usage: total, usage_by_role: { planner: total }, usage_by_agent: { codex: total } },
    { "GET /projects/p1/runs": () => [run({ agent: "codex", cost_usd: 0.21, cost_source: "calculated", ...ended })] },
  );
  expect(await screen.findByRole("cell", { name: "$0.21 (estimated)" })).toBeInTheDocument();
  fireEvent.click(screen.getByText("Usage breakdown"));
  const table = rows(screen.getByRole("table", { name: "Totals" }));
  expect(table.map((r) => r[3])).toEqual(["$0.21", "$0.21", "$0.21"]);
});

test("totals match the header and never hide what is unknown", async () => {
  const total = usage({ turns: 7, unknown_cost: 2 });
  await open(
    "turns",
    {
      usage: total,
      usage_by_role: { planner: usage({ simulated: true }), reviewer: usage({ cost_usd: 0, unknown_cost: 2 }) },
      usage_by_agent: { codex: usage({ simulated: true }), claude: usage() },
    },
    { "GET /projects/p1/runs": () => [run(ended)] },
  );
  fireEvent.click(await screen.findByText("Usage breakdown"));
  const table = rows(screen.getByRole("table", { name: "Totals" }));
  expect(table.map(([name]) => name)).toEqual(["Project", "Planner", "Reviewer", "Agent: claude", "Agent: codex"]);
  const costs = Object.fromEntries(table.map((r) => [r[0], r[3]]));
  expect(costs["Project"]).toMatch(/at least \$1\.84.*2 turns/);
  expect(screen.getAllByText((_, e) => e?.textContent === costs["Project"]).length).toBeGreaterThan(1);
  expect(costs["Planner"]).toMatch(/simulated/);
  expect(costs["Reviewer"]).not.toMatch(/^\$0/);
  expect(costs["Agent: codex"]).toMatch(/simulated/);
});

const logChunk = (text: string, next: number) => new Response(text, { headers: { "X-Next-Offset": String(next) } });

test("a turn opens with its tokens, prompt, error and log", async () => {
  const failed = run({ id: "x", status: "failed", error: "It crashed", input_tokens: 15000, duration_ms: 1 });
  await open("turns", {}, {
    "GET /projects/p1/runs": () => [failed],
    "GET /runs/x": () => ({ ...failed, prompt: "Do it" }),
    "GET /runs/x/log?offset=0": () => logChunk("one\n", 4),
    "GET /runs/x/log?offset=4": () => logChunk("two\n", 8),
    "GET /runs/x/log?offset=8": () => logChunk("", 8),
  });
  fireEvent.click(await screen.findByRole("link", { name: "Build 1 · Planning" }));
  expect(screen.getByText("It crashed")).toBeInTheDocument();
  expect(screen.getByText("15,000")).toBeInTheDocument();
  expect(screen.getByText("Output tokens").nextSibling).toHaveTextContent("unknown");
  expect(await screen.findByText("Do it")).toBeInTheDocument();
  await waitFor(() => expect(screen.getByLabelText("Log").textContent).toBe("one\ntwo\n"));
  fireEvent.click(screen.getByRole("link", { name: "Build 1 · Planning" }));
  expect(screen.queryByLabelText("Log")).not.toBeInTheDocument();
});

test("a running log follows new output unless the user has scrolled up", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
  vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(function (this: HTMLElement) {
    return (this.textContent ?? "").length * 100;
  });
  let log = "a";
  const part = (offset: number) => () => logChunk(log.slice(offset), log.length);
  await open("turns/x", {}, {
    "GET /projects/p1/runs": () => [run({ id: "x" })],
    "GET /runs/x": () => ({ ...run({ id: "x" }), prompt: "" }),
    ...Object.fromEntries([0, 1, 2, 3].map((n) => [`GET /runs/x/log?offset=${n}`, part(n)])),
  });
  const area = await screen.findByLabelText("Log");
  expect(area.scrollTop).toBe(100);

  log = "ab";
  await waitFor(() => expect(area.textContent).toBe("ab"), { timeout: 3000 });
  expect(area.scrollTop).toBe(200);

  area.scrollTop = 10;
  fireEvent.scroll(area);
  log = "abc";
  await waitFor(() => expect(area.textContent).toBe("abc"), { timeout: 3000 });
  expect(area.scrollTop).toBe(10);
});

test("a log recovers after a failure, even if the turn has ended", async () => {
  const { handlers } = await open("turns/x", {}, {
    "GET /projects/p1/runs": () => [run({ id: "x", ...ended })],
    "GET /runs/x/log?offset=0": () => new Failure(500, "Try again."),
  });
  await screen.findByText("Try again.");
  handlers["GET /runs/x/log?offset=0"] = () => "All of it";
  await waitFor(() => expect(screen.queryByText("Try again.")).not.toBeInTheDocument(), { timeout: 3000 });
});

test("a log that can't be read", async () => {
  await open("turns/x", {}, {
    "GET /projects/p1/runs": () => [run({ id: "x", ...ended })],
    "GET /runs/x/log?offset=0": () => new Failure(404, "The disk is gone."),
  });
  expect(await screen.findByText("The disk is gone.")).toBeInTheDocument();
});

test("without turns", async () => {
  await open("turns");
  expect(await screen.findByText(/Every turn of an agent appears here/)).toBeInTheDocument();
});

// Activity

test("the timeline loads in pages and has every event", async () => {
  const { handlers } = await open("activity", {}, {
    "GET /projects/p1/events?before=0": () => [event(9, { actor: "local" }), event(8, { type: "run_changed" })],
    "GET /projects/p1/events?before=8": () => new Failure(500, "Something went wrong."),
  });
  const texts = () => items().map((i) => i.lastChild?.textContent);
  const older = () => fireEvent.click(screen.getByRole("button", { name: "Show older" }));
  await screen.findByText("Event 8");
  expect(texts()).toEqual(["Event 9 by local", "Event 8"]);
  older();
  expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong.");
  handlers["GET /projects/p1/events?before=8"] = () => [event(6), event(1, { type: "created" })];
  older();
  await screen.findByText("Event 6");
  expect(texts()).toEqual(["Event 9 by local", "Event 8", "Event 6", "Event 1"]);
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Show older" })).not.toBeInTheDocument();
});

test("older events wait for newer ones", async () => {
  const { handlers } = await open("activity", {}, { "GET /projects/p1/events?before=0": () => [event(5)] });
  await screen.findByText("Event 5");
  const { promise, answer } = later();
  handlers["GET /projects/p1/events?before=0"] = () => promise;
  handlers["GET /projects/p1/events?before=5"] = () => [event(1, { type: "created" })];
  FakeEventSource.latest.send({ project_id: "p1", type: "paused" });
  await waitFor(() => expect(screen.getByRole("button", { name: "Show older" })).toBeDisabled());
  fireEvent.click(screen.getByRole("button", { name: "Show older" }));
  await answer([event(6), event(5)]);
  expect(await screen.findByText("Event 6")).toBeInTheDocument();
  await waitFor(() => expect(screen.getByRole("button", { name: "Show older" })).toBeEnabled());
  fireEvent.click(screen.getByRole("button", { name: "Show older" }));
  expect(await screen.findByText("Event 1")).toBeInTheDocument();
  expect(screen.getByText("Event 6")).toBeInTheDocument();
});

test("without events", async () => {
  await open("activity", {}, { "GET /projects/p1/events?before=0": () => [] });
  expect(await screen.findByText("What happens in the project appears here.")).toBeInTheDocument();
});

test("the open tab follows live updates", async () => {
  let events = [event(1, { type: "created" })];
  await open("activity", {}, { "GET /projects/p1/events?before=0": () => events });
  await screen.findByText("Event 1");
  events = [event(2), ...events];
  FakeEventSource.latest.send({ project_id: "p1", type: "task_started" });
  expect(await screen.findByText("Event 2")).toBeInTheDocument();
});
