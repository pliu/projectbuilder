import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";
import type { Project, Run } from "../api/types";
import { formatTime } from "../format";
import { Failure, fakeProject, fakeServer, finding, project, renderApp, revision, run, task } from "../testing";
import { ActionPanel } from "./ActionPanel";

function show(change: Partial<Project>, ok = true) {
  const actions = { pending: false, error: null, dismiss: vi.fn(), run: vi.fn(async () => ok) };
  const view = render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter>
        <ActionPanel project={project(change)} actions={actions} />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return { ...view, actions };
}

const title = () => screen.getAllByRole("heading")[0]!.textContent;

const turn = (change: Partial<Run>): Partial<Project> => ({ phase: "implementation", current_run: run({ task: 2, ...change }) });

test.each<[string, Partial<Project>]>([
  ["Preparing the repo", { phase: "setup" }],
  ["Planner is working on the design", { current_run: run() }],
  ["Waiting until claude is free: batch 1 · inspecting the product", { current_run: run({ kind: "inspect", status: "queued", batch: 1, build: 0 }) }],
  ["Evaluating the candidate", { current_run: run({ kind: "evaluate" }) }],
  ["Reviewing the finished product", { current_run: run({ kind: "product" }) }],
  ["Reviewing your feedback", { current_run: run({ kind: "feedback" }) }],
  ["Adding the approved design to the build", { phase: "breakdown" }],
  ["Planner is splitting the design into tasks", { phase: "breakdown", current_run: run({ kind: "breakdown" }) }],
  ["Starting the next step", { phase: "implementation" }],
  ["Implementer is working on task 2, iteration 1 of 3", turn({ kind: "implement", stage: "correctness", iteration: 1 })],
  ["Implementer is working on task 2, final fixes", turn({ kind: "implement", stage: "correctness", iteration: 4 })],
  ["Reviewer is checking task 2, iteration 3 of 3", turn({ kind: "review", stage: "correctness", iteration: 3 })],
  ["Running the correctness review of build 2, round 3 of 3", turn({ task: 0, build: 2, kind: "review", stage: "correctness", iteration: 3 })],
  ["Addressing findings from the cleanup review of build 2, round 2 of 3", turn({ task: 0, build: 2, kind: "implement", stage: "cleanup", iteration: 2 })],
  ["Running the cleanup review of build 2, round 1 of 3", turn({ task: 0, build: 2, kind: "review", stage: "cleanup", iteration: 1 })],
  ["Waiting until claude is free: build 2 · cleanup review, round 1", turn({ task: 0, build: 2, kind: "review", stage: "cleanup", iteration: 1, status: "queued" })],
  ["Delivering the result", { phase: "delivery" }],
])("an active project: %s", (text, change) => {
  show(change);
  expect(title()).toBe(text);
});

test("parallel reviewers each have a live log", () => {
  const primary = run({ kind: "review", agent: "claude", task: 0, build: 2, stage: "cleanup", iteration: 1, id: "first" });
  const second = run({ ...primary, agent: "agy", id: "second", status: "queued" });
  const third = run({ ...primary, agent: "codex", id: "third" });
  show({ current_run: primary, current_runs: [primary, second, third] });
  expect(title()).toBe("Parallel cleanup review of build 2, round 1 of 3");
  expect(screen.getByRole("link", { name: "codex log" })).toHaveAttribute("href", "/projects/p1/turns/third");
  expect(screen.getByRole("link", { name: "claude log" })).toHaveAttribute("href", "/projects/p1/turns/first");
  expect(screen.getByRole("link", { name: "agy log" })).toHaveAttribute("href", "/projects/p1/turns/second");
});

test("counts the time of a running turn", () => {
  vi.useFakeTimers({ now: new Date("2026-12-03T10:03:12Z") });
  show({ current_run: run() });
  expect(screen.getByRole("link", { name: "Log" })).toHaveAttribute("href", "/projects/p1/turns/run");
  expect(screen.getByText("3m 12s")).toBeInTheDocument();
  act(() => vi.advanceTimersByTime(2000));
  expect(screen.getByText("3m 14s")).toBeInTheDocument();
});

test("held by a limit", () => {
  const until = "2026-12-03T14:02:00Z";
  show({ current_run: run({ status: "queued", not_before: until }) });
  expect(title()).toBe("claude has reached its usage limit");
  expect(screen.getByText(`Work continues at ${formatTime(until)}.`)).toBeInTheDocument();
});

test("a hold can be lifted, and a failure to do so is shown", async () => {
  const until = "2026-12-03T14:02:00Z";
  let answer: unknown = new Failure(500, "Something went wrong.");
  const server = fakeServer({ "POST /agents/claude/lift-hold": () => answer });
  show({ current_run: run({ status: "queued", not_before: until }) });
  const button = screen.getByRole("button", { name: "Continue claude now" });
  fireEvent.click(button);
  expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong.");
  answer = {};
  fireEvent.click(button);
  await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
  expect(server.requests).toHaveLength(2);
  expect(server.requests[1]).toMatchObject({ method: "POST", body: {} });
});

test("only held reviewers of a parallel review can continue early", () => {
  const review = { kind: "review", stage: "cleanup", iteration: 1 } as const;
  const primary = run({ ...review, id: "1", agent: "claude" });
  const held = run({ ...review, id: "2", agent: "codex", status: "queued", not_before: "2026-12-03T14:02:00Z" });
  const queued = run({ ...review, id: "3", agent: "agy", status: "queued" });
  show({ current_run: primary, current_runs: [primary, held, queued] });
  expect(screen.getAllByRole("button").map((b) => b.textContent)).toEqual(["Continue codex now"]);
});

test("a paused turn can be discarded after a question", () => {
  const { actions } = show({ run_state: "paused", allowed_actions: ["resume", "discard_work", "cancel"] });
  expect(screen.getByText(/continues where it stopped/)).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Discard unfinished work" }));
  expect(actions.run).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Discard it" }));
  expect(actions.run).toHaveBeenCalledWith("discard_work", { version: 1 });
});

test("paused and cancelled", () => {
  const paused = show({ run_state: "paused" });
  expect(screen.queryByRole("button")).toBeNull(); // there is nothing to discard
  paused.unmount();
  show({ phase: "cancelled", run_state: "finished" });
  expect(title()).toBe("Cancelled");
  expect(screen.getByText("/home/me/projectbuilder/projects/todo-app-1")).toBeInTheDocument();
});

test("waiting for review", async () => {
  const draft = { revision: 2, comments: [{ document: "", body: "Simplify" }] };
  localStorage.setItem("draft:comments:p1:1", JSON.stringify(draft));
  const { actions } = show({
    phase: "approval",
    run_state: "waiting",
    allowed_actions: ["approve", "feedback"],
    revisions: [revision({ decision: "changes_requested" }), revision({ number: 2 })],
  });
  expect(title()).toBe("Review revision 2");
  expect(screen.getByRole("link", { name: "Open the design" })).toHaveAttribute("href", "/projects/p1/design");
  fireEvent.click(screen.getByRole("button", { name: "Approve" }));
  expect(screen.getByText(/Approve without sending 1 comment/)).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Request changes" }));
  expect(actions.run).toHaveBeenCalledWith("feedback", draft);
  await waitFor(() => expect(localStorage).toHaveLength(0));
});

test("failed, with guidance for the retry", () => {
  const { actions } = show({ run_state: "failed", error: "The repo is gone.", allowed_actions: ["retry", "cancel"] });
  expect(screen.getByText("The repo is gone.")).toBeInTheDocument();
  fireEvent.change(screen.getByLabelText("Guidance (optional)"), { target: { value: "Look again" } });
  fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  expect(actions.run).toHaveBeenCalledWith("retry", { guidance: "Look again" });
});

test("failed, without a retry if that isn't allowed", () => {
  show({ run_state: "failed", allowed_actions: ["cancel"] });
  expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
});

const finished = { phase: "completed", run_state: "finished", allowed_actions: [] } satisfies Partial<Project>;

test("completed in a local repo", () => {
  show({
    ...finished,
    build_reviews: [task({ number: 0, after_task: 1, status: "done" })],
  });
  expect(title()).toBe("Completed");
  expect(screen.getByText("main")).toBeInTheDocument();
  expect(screen.getByText("/home/me/projectbuilder/projects/todo-app-1/repo")).toBeInTheDocument();
});

test("completed with a pull request and open issues", async () => {
  const review = task({
    number: 0, after_task: 2, title: "build 1", status: "done_with_issues",
    defects: [finding({ title: "Finds nothing", file: "search.go", line: 7 }), finding({ title: "Broke sorting" })],
  });
  const url = "https://github.com/me/todo/pull/1";
  show({
    ...finished,
    delivery: { kind: "pull_request", pr_url: url, pr_title: "", pr_body: "" },
    build_reviews: [task({ number: 0, after_task: 1, status: "done" }), review, task({ build: 2, number: 0, after_task: 3, status: "done" })],
  });
  expect(title()).toBe("Completed with open issues");
  expect(screen.getByRole("link", { name: "Open the pull request" })).toHaveAttribute("href", url);
  expect(screen.getByText(/Build 1: 2 open defects/)).toBeInTheDocument();
  expect(await screen.findByText(/Finds nothing/)).toHaveTextContent("Finds nothing in search.go:7");
  const issues = within(screen.getByRole("list", { name: "Build 1" })).getAllByRole("listitem");
  expect(issues.map((i) => i.textContent)).toEqual(["Finds nothing in search.go:7", "Broke sorting"]);
});

test("completed as a dry run", () => {
  show({ ...finished, delivery: { kind: "dry_run", pr_url: "", pr_title: "Todo app", pr_body: "The body" } });
  expect(screen.getByText(/Nothing was pushed/)).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Todo app", hidden: true })).toBeInTheDocument();
  expect(screen.getByText("The body")).toBeInTheDocument();
});

const questions: Partial<Project> = {
  run_state: "waiting",
  allowed_actions: ["answers", "cancel"],
  rounds: [
    { number: 1, questions: [], answered_at: "" },
    {
      number: 2,
      answered_at: null,
      questions: [
        { id: "a", text: "Who uses it?", why: "It decides about accounts.", options: ["Me", "My team"], answer: "" },
        { id: "b", text: "Where does it run?", why: "", options: [], answer: "" },
      ],
    },
  ],
};
const send = () => fireEvent.click(screen.getByRole("button", { name: "Send answers" }));

test("answers questions with options, text and blanks", async () => {
  const { actions } = show(questions);
  expect(title()).toBe("2 questions for you");
  expect(screen.getByText("2 questions left to the planner")).toBeInTheDocument();
  const who = screen.getByLabelText("Who uses it?");
  expect(who).toHaveAccessibleDescription("It decides about accounts.");
  expect(who).toHaveAttribute("placeholder", "Let the planner decide");
  fireEvent.click(screen.getByRole("button", { name: "My team" }));
  expect(who).toHaveValue("My team");
  expect(screen.getByRole("button", { name: "My team" })).toHaveAttribute("aria-pressed", "true");
  fireEvent.change(who, { target: { value: "My team of five" } });
  expect(screen.getByRole("button", { name: "My team" })).toHaveAttribute("aria-pressed", "false");
  expect(screen.getByText("1 question left to the planner")).toBeInTheDocument();
  send();
  expect(actions.run).toHaveBeenCalledWith("answers", { round: 2, answers: { a: "My team of five" } });
  await waitFor(() => expect(localStorage).toHaveLength(0));
});

test("answers survive a reload and a failure", async () => {
  const { unmount } = show(questions, false);
  fireEvent.change(screen.getByLabelText("Where does it run?"), { target: { value: "At home" } });
  send();
  await act(async () => {});
  unmount();
  show(questions);
  expect(screen.getByLabelText("Where does it run?")).toHaveValue("At home");
});

test("continuing requires a new brief, survives a reload and names the version that is shown", async () => {
  const props = project({
    ...finished, allowed_actions: ["continue"], revisions: [revision({ number: 3, decision: "approved" })],
    delivery: { kind: "pull_request", pr_url: "https://example.com/pr/1", pr_title: "Example", pr_body: "" },
  });
  const first = show(props);
  fireEvent.click(screen.getByRole("button", { name: "Continue building" }));
  expect(screen.getByText(/update its open pull request/)).toBeInTheDocument();
  const submit = screen.getByRole("button", { name: "Start next build" });
  const field = screen.getByLabelText("What should change next?");
  fireEvent.change(field, { target: { value: "  " } });
  expect(submit).toBeDisabled();
  fireEvent.change(field, { target: { value: "Add reminders" } });
  first.unmount();
  // A discarded batch can add a revision, but the brief is still for the accepted build.
  const second = show({ ...props, revisions: [...props.revisions, revision({ number: 4, decision: "approved" })], version: 7 }, false);
  const next = screen.getByLabelText("What should change next?");
  expect(next).toHaveValue("Add reminders");
  fireEvent.click(screen.getByRole("button", { name: "Start next build" }));
  await waitFor(() => expect(second.actions.run).toHaveBeenCalledWith("continue", { version: 7, brief: "Add reminders" }));
  expect(next).toHaveValue("Add reminders");
});

const held = (verdict: "fail" | "inconclusive"): Partial<Project> => ({
  phase: "implementation", run_state: "waiting", version: 42, allowed_actions: ["product_review", "cancel"],
  builds: [{
    number: 1, brief: "Save", start_sha: "abc", end_sha: "", revision: 1, last_task: 3,
    pr_url: "", finished_at: null,
    product_review: { verdict, commit: "def", summary: "Check saving", evidence: ["Reload lost the item"] },
  }],
});

test("failed product review shows evidence and sends a versioned repair request", () => {
  const { actions } = show(held("fail"));
  expect(screen.getByText("Reload lost the item")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Approve delivery" })).toBeNull();
  fireEvent.change(screen.getByLabelText(/Guidance for fixes/), { target: { value: "Check persistence" } });
  fireEvent.click(screen.getByRole("button", { name: "Request fixes" }));
  expect(actions.run).toHaveBeenCalledWith("product_review", { version: 42, decision: "fix", guidance: "Check persistence" });
});

test("an inconclusive review needs confirmation before delivery", () => {
  const { actions } = show(held("inconclusive"));
  fireEvent.click(screen.getByRole("button", { name: "Approve delivery" }));
  expect(actions.run).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Approve this commit" }));
  expect(actions.run).toHaveBeenCalledWith("product_review", { version: 42, decision: "deliver", guidance: "" });
});

test("a rejected repair request shows the server's guidance limit at the input", async () => {
  const server = fakeProject(held("fail"));
  server.after("product_review", new Failure(400, "Check these fields", { guidance: "Use at most 16000 bytes" }));
  renderApp("/projects/p1");
  fireEvent.click(await screen.findByRole("button", { name: "Request fixes" }));
  expect(await screen.findByText("Use at most 16000 bytes")).toBeInTheDocument();
  expect(screen.getByLabelText(/Guidance for fixes/)).toHaveAttribute("aria-invalid", "true");
});
