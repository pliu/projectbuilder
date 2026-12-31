import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";
import { batch, Failure, fakeProject, project, renderApp, settings } from "../../testing";
import type { Project } from "../../api/types";
import { WorkPanel } from "./WorkPanel";

async function openAssessment() {
  const server = fakeProject({ phase: "completed", run_state: "finished", allowed_actions: [], allowed_operations: ["start"] });
  renderApp("/projects/p1");
  fireEvent.click(await screen.findByRole("button", { name: "Start new work" }));
  fireEvent.click(screen.getByLabelText("Agents suggest it"));
  return server;
}

test("completed projects show field and combined validation errors", async () => {
  const server = await openAssessment();
  server.after("work", new Failure(400, "Check these fields", {
    "work.mission": "Enter a mission",
    work: "Use at most 16000 bytes for the mission, scope and check together",
  }));
  fireEvent.change(screen.getByLabelText("Improvement direction"), { target: { value: "x" } });
  fireEvent.change(screen.getByLabelText("Allowed scope (optional)"), { target: { value: "x".repeat(16001) } });
  fireEvent.click(screen.getByRole("button", { name: "Inspect the project" }));
  expect(await screen.findByText("Enter a mission")).toBeInTheDocument();
  expect(screen.getByText(/Use at most 16000 bytes/)).toBeInTheDocument();
});

function selection() {
  return project({
    version: 41, allowed_operations: ["select", "discard"], run_state: "waiting",
    work: { stage: "select", batches: [{
      session: "s", number: 1, items: [], base: "abc", settings: { discover: true, delegated: true },
      proposals: ["One","Two"].map(id => ({id, title: id, status: "open", rationale: "Reason for " + id, criteria: [], dependencies: [], suggested_by: ["claude", "codex"]})),
    }] } as unknown as Project["work"],
  });
}

test("a selection and its briefs survive a publication or a reload, and go once sent", async () => {
  const actions = { pending:false,error:null,dismiss:vi.fn(),run: vi.fn().mockResolvedValue(true) };
  const p = selection();
  const view = render(<WorkPanel project={p} actions={actions} />);
  expect(screen.getAllByText(/suggested by claude and codex/)).toHaveLength(2);
  fireEvent.click(screen.getByLabelText("Two"));
  fireEvent.change(screen.getByLabelText("Brief for Two"), { target: { value: "Changed" } });
  const publishing = { ...p, allowed_operations: [], work: { ...p.work, operation: "publish" as const } };
  view.rerender(<WorkPanel project={publishing} actions={actions} />);
  expect(screen.queryByLabelText("Brief for Two")).toBeNull();
  view.unmount();
  const again = render(<WorkPanel project={p} actions={actions} />);
  expect(screen.getByLabelText("Brief for Two")).toHaveValue("Changed");
  await act(async () => fireEvent.click(screen.getByText("Start batch")));
  expect(actions.run).toHaveBeenCalledWith("work", { version: 41, operation: "select", items: [{ proposal: "Two", text: "Changed" }] });
  again.unmount();
  render(<WorkPanel project={p} actions={actions} />);
  expect(screen.queryByLabelText("Brief for Two")).toBeNull();
});

test("settings for a new session survive a reload", async () => {
  const first = await openAssessment();
  fireEvent.change(screen.getByLabelText("Improvement direction"), { target: { value: "Faster search" } });
  cleanup();
  renderApp("/projects/p1");
  expect(await screen.findByLabelText("Improvement direction")).toHaveValue("Faster search");
  first.after("work", {});
  fireEvent.click(screen.getByRole("button", { name: "Inspect the project" }));
  await waitFor(() => expect(localStorage).toHaveLength(0));
});

test("selections in two tabs are merged", () => {
  const actions = { pending:false,error:null,dismiss:vi.fn(),run: vi.fn().mockResolvedValue(true) };
  const p = selection();
  const open = () => within(render(<WorkPanel project={p} actions={actions} />, { container: document.body.appendChild(document.createElement("div")) }).container);
  const first = open();
  const second = open();
  fireEvent.click(first.getByLabelText("One"));
  fireEvent.change(first.getByLabelText("Brief for One"), { target: { value: "First" } });
  fireEvent.click(second.getByLabelText("Two"));
  fireEvent.change(second.getByLabelText("Brief for Two"), { target: { value: "Second" } });
  fireEvent.click(second.getByText("Start batch"));
  expect(actions.run).toHaveBeenCalledWith("work", { version: 41, operation: "select", items: [
    { proposal: "One", text: "First" }, { proposal: "Two", text: "Second" },
  ] });
});

test("selection submits the edited briefs in owner order and resets for another batch", () => {
  const actions = { pending:false,error:null,dismiss:vi.fn(),run: vi.fn().mockResolvedValue(true) };
  const p = selection();
  const view = render(<WorkPanel project={p} actions={actions} />);
  expect(screen.getByText("Start batch")).toBeDisabled();
  expect(screen.getByText(/Reason for One/)).toBeVisible();
  expect(screen.getByText(/Reason for Two/)).toBeVisible();
  fireEvent.click(screen.getByLabelText("One"));
  fireEvent.click(screen.getByLabelText("Two"));
  fireEvent.change(screen.getByLabelText("Brief for Two"), {target:{value:"Changed"}});
  fireEvent.click(screen.getByLabelText("Move Two up"));
  fireEvent.click(screen.getByText("Start batch"));
  expect(actions.run).toHaveBeenCalledWith("work", {version:41,operation:"select",items:[
    { proposal:"Two", text:"Changed" },{proposal:"One", text:""},
  ]});
  const next=selection();
  next.work.batches[0]!.number=2;
  view.rerender(<WorkPanel project={next} actions={actions}/>);
  expect(screen.getByText("Start batch")).toBeDisabled();
});

test("a question about rejecting a batch closes when the batch changes", () => {
  const actions = { pending: false, error: null, dismiss: vi.fn(), run: vi.fn().mockResolvedValue(true) };
  const p = project({
    version: 41, allowed_operations: ["reject"], run_state: "waiting",
    work: { stage: "decision", unpublished: [], batches: [{
      session: "s", number: 1, base: "abc", candidate: "def", feedback: [], evidence: [], settings: { discover: true, mission: "Faster", check: "" }, proposals: [], items: [],
    }] } as unknown as Project["work"],
  });
  const view = render(<WorkPanel project={p} actions={actions} />);
  fireEvent.click(screen.getByRole("button", { name: "Reject batch" }));
  expect(screen.getByRole("button", { name: "Reject all" })).toBeInTheDocument();
  view.rerender(<WorkPanel project={{ ...p, version: 54 }} actions={actions} />);
  expect(screen.queryByRole("button", { name: "Reject all" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Reject batch" }));
  fireEvent.click(screen.getByRole("button", { name: "Reject all" }));
  expect(actions.run).toHaveBeenCalledWith("work", { version: 54, operation: "reject" });
});

test("a publication during a selection shows its result", () => {
  const actions = { pending: false, error: null, dismiss: vi.fn(), run: vi.fn() };
  const p = selection();
  const view = render(<WorkPanel project={p} actions={actions} />, { wrapper: MemoryRouter });
  expect(screen.queryByText(/The work is on the branch/)).toBeNull();
  const url = "https://github.com/o/r/pull/7";
  view.rerender(<WorkPanel project={{ ...p, delivery: { kind: "pull_request", pr_url: url, pr_title: "T", pr_body: "B" } }} actions={actions} />);
  expect(screen.getByRole("link", { name: "Open the pull request" })).toHaveAttribute("href", url);
  view.rerender(<WorkPanel project={{ ...p, delivery: { kind: "dry_run", pr_url: "", pr_title: "Preview", pr_body: "B" } }} actions={actions} />);
  expect(screen.getByText("Preview")).toBeInTheDocument();
  expect(screen.getByLabelText("Two")).toBeInTheDocument();
});

// Work that the owner chose

const actions = () => ({ pending: false, error: null, dismiss: vi.fn(), run: vi.fn().mockResolvedValue(true) });

test("the next brief survives a reload and names the version that is shown", async () => {
  const finished = project({ phase: "completed", run_state: "finished", allowed_actions: [], allowed_operations: ["start"],
    work: { operation: "", stage: "finished", unpublished: [], batches: [batch({ decision: "accepted", settings: settings({ delegated: true, check: "make test" }) })] } });
  const first = render(<WorkPanel project={finished} actions={actions()} />);
  fireEvent.click(screen.getByRole("button", { name: "Start new work" }));
  const field = () => screen.getByLabelText("What should change next?");
  expect(field()).toHaveValue(""); // not what is done already
  expect(screen.getByRole("button", { name: "Start build" })).toBeDisabled();
  fireEvent.change(field(), { target: { value: "Add reminders" } });
  first.unmount();
  const second = actions();
  render(<WorkPanel project={{ ...finished, version: 7 }} actions={second} />);
  expect(field()).toHaveValue("Add reminders");
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Start build" })));
  expect(second.run).toHaveBeenCalledWith("work", { version: 7, operation: "start",
    settings: { discover: false, mission: "Add reminders", scope: "", delegated: true, check: "make test" } });
  expect(localStorage).toHaveLength(0);
});

test("a blank project asks for another brief only", () => {
  render(<WorkPanel project={project({ blank: true, allowed_operations: ["start"] })} actions={actions()} />);
  expect(screen.getByLabelText("What should be built?")).toBeInTheDocument();
  expect(screen.queryByLabelText("Agents suggest it")).toBeNull();
  expect(screen.queryByRole("button", { name: "Close" })).toBeNull();
});

const deciding = (operations: Project["allowed_operations"], change = {}) => project({
  version: 42, run_state: "waiting", allowed_operations: operations,
  work: { operation: "", stage: "decision", unpublished: [], batches: [batch({
    build: 3, base: "abc", candidate: "def", evaluation: "Check saving", evidence: ["Reload lost the item"], items: [{ proposal: "", brief: "", status: "passed", removed: false }], ...change,
  })] },
});

test("a failed final check shows its evidence and can be accepted after a question", () => {
  const { run, ...rest } = actions();
  render(<WorkPanel project={deciding(["discard", "accept", "reject", "changes", "rerun"], { verdict: "fail" })} actions={{ run, ...rest }} />);
  expect(screen.getByRole("heading", { name: "Build 3" })).toBeInTheDocument();
  expect(screen.getByText("Reload lost the item")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /Discard/ })).toBeNull(); // the same as rejecting it
  fireEvent.click(screen.getByRole("button", { name: "Accept with known defects" }));
  expect(run).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Accept it" }));
  expect(run).toHaveBeenCalledWith("work", { version: 42, operation: "accept" });
});

test("a result that can't be accepted says so", () => {
  render(<WorkPanel project={deciding(["reject", "changes", "rerun"], { verdict: "fail", reason: "Required check failed" })} actions={actions()} />);
  expect(screen.getByText(/can’t be accepted/)).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /Accept/ })).toBeNull();
});

test("guidance goes with a rerun or a request for changes, and blocks acceptance", async () => {
  const a = actions();
  render(<WorkPanel project={deciding(["accept", "reject", "changes", "rerun"], { verdict: "inconclusive" })} actions={a} />);
  const button = (name: string) => screen.getByRole("button", { name });
  expect(button("Accept build")).toBeEnabled();
  expect(button("Request changes")).toBeDisabled();
  const write = () => fireEvent.change(screen.getByLabelText("Feedback or guidance"), { target: { value: " Use the test account " } });
  write();
  expect(button("Accept build")).toBeDisabled();
  await act(async () => fireEvent.click(button("Rerun the final check")));
  expect(a.run).toHaveBeenLastCalledWith("work", { version: 42, operation: "rerun", text: "Use the test account" });
  write();
  await act(async () => fireEvent.click(button("Request changes")));
  expect(a.run).toHaveBeenLastCalledWith("work", { version: 42, operation: "changes", text: "Use the test account" });
  expect(screen.getByLabelText("Feedback or guidance")).toHaveValue("");
});
