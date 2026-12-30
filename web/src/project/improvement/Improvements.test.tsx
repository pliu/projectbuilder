import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";
import { Failure, fakeProject, project, renderApp } from "../../testing";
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
  fireEvent.change(screen.getByLabelText("Improvement direction"), { target: { value: "   " } });
  fireEvent.change(screen.getByLabelText("Allowed scope (optional)"), { target: { value: "x".repeat(16001) } });
  fireEvent.click(screen.getByRole("button", { name: "Assess project" }));
  expect(await screen.findByText("Enter a mission")).toBeInTheDocument();
  expect(screen.getByText(/Use at most 16000 bytes/)).toBeInTheDocument();
});

function selection() {
  return project({
    version: 41, allowed_improvements: ["select", "discard"], run_state: "waiting",
    improvement: { stage: "select", batches: [{
      session: "s", number: 1, items: [], base: "abc", settings: { delegated: true },
      proposals: ["One","Two"].map(id => ({id, title: id, status: "open", rationale: "Reason for " + id, criteria: [], dependencies: [], suggested_by: ["claude", "codex"]})),
    }] } as unknown as Project["improvement"],
  });
}

test("a selection and its briefs survive a publication or a reload, and go once sent", async () => {
  const actions = { pending:false,error:null,dismiss:vi.fn(),run: vi.fn().mockResolvedValue(true) };
  const p = selection();
  const view = render(<Improvements project={p} actions={actions} />);
  expect(screen.getAllByText(/suggested by claude and codex/)).toHaveLength(2);
  fireEvent.click(screen.getByLabelText("Two"));
  fireEvent.change(screen.getByLabelText("Brief for Two"), { target: { value: "Changed" } });
  const publishing = { ...p, allowed_improvements: [], improvement: { ...p.improvement!, operation: "publish" as const } };
  view.rerender(<Improvements project={publishing} actions={actions} />);
  expect(screen.queryByLabelText("Brief for Two")).toBeNull();
  view.unmount();
  const again = render(<Improvements project={p} actions={actions} />);
  expect(screen.getByLabelText("Brief for Two")).toHaveValue("Changed");
  await act(async () => fireEvent.click(screen.getByText("Start batch")));
  expect(actions.run).toHaveBeenCalledWith("improve", { version: 41, operation: "select", items: [{ proposal: "Two", text: "Changed" }] });
  again.unmount();
  render(<Improvements project={p} actions={actions} />);
  expect(screen.queryByLabelText("Brief for Two")).toBeNull();
});

test("settings for a new session survive a reload", async () => {
  const first = await openAssessment();
  fireEvent.change(screen.getByLabelText("Improvement direction"), { target: { value: "Faster search" } });
  cleanup();
  renderApp("/projects/p1");
  expect(await screen.findByLabelText("Improvement direction")).toHaveValue("Faster search");
  first.after("improve", {});
  fireEvent.click(screen.getByRole("button", { name: "Assess project" }));
  await waitFor(() => expect(localStorage).toHaveLength(0));
});

test("selections in two tabs are merged", () => {
  const actions = { pending:false,error:null,dismiss:vi.fn(),run: vi.fn().mockResolvedValue(true) };
  const p = selection();
  const open = () => within(render(<Improvements project={p} actions={actions} />, { container: document.body.appendChild(document.createElement("div")) }).container);
  const first = open();
  const second = open();
  fireEvent.click(first.getByLabelText("One"));
  fireEvent.change(first.getByLabelText("Brief for One"), { target: { value: "First" } });
  fireEvent.click(second.getByLabelText("Two"));
  fireEvent.change(second.getByLabelText("Brief for Two"), { target: { value: "Second" } });
  fireEvent.click(second.getByText("Start batch"));
  expect(actions.run).toHaveBeenCalledWith("improve", { version: 41, operation: "select", items: [
    { proposal: "One", text: "First" }, { proposal: "Two", text: "Second" },
  ] });
});

test("selection submits the edited briefs in owner order and resets for another batch", () => {
  const actions = { pending:false,error:null,dismiss:vi.fn(),run: vi.fn().mockResolvedValue(true) };
  const p = selection();
  const view = render(<Improvements project={p} actions={actions} />);
  expect(screen.getByText("Start batch")).toBeDisabled();
  expect(screen.getByText(/Reason for One/)).toBeVisible();
  expect(screen.getByText(/Reason for Two/)).toBeVisible();
  fireEvent.click(screen.getByLabelText("One"));
  fireEvent.click(screen.getByLabelText("Two"));
  fireEvent.change(screen.getByLabelText("Brief for Two"), {target:{value:"Changed"}});
  fireEvent.click(screen.getByLabelText("Move Two up"));
  fireEvent.click(screen.getByText("Start batch"));
  expect(actions.run).toHaveBeenCalledWith("improve", {version:41,operation:"select",items:[
    { proposal:"Two", text:"Changed" },{proposal:"One", text:""},
  ]});
  const next=selection();
  next.improvement!.batches[0]!.number=2;
  view.rerender(<Improvements project={next} actions={actions}/>);
  expect(screen.getByText("Start batch")).toBeDisabled();
});

test("a question about rejecting a batch closes when the batch changes", () => {
  const actions = { pending: false, error: null, dismiss: vi.fn(), run: vi.fn().mockResolvedValue(true) };
  const p = project({
    version: 41, allowed_improvements: ["reject"], run_state: "waiting",
    improvement: { stage: "decision", unpublished: [], batches: [{
      session: "s", number: 1, base: "abc", candidate: "def", feedback: [], evidence: [], settings: { mission: "Faster", check: "" }, proposals: [], items: [],
    }] } as unknown as Project["improvement"],
  });
  const view = render(<Improvements project={p} actions={actions} />);
  fireEvent.click(screen.getByRole("button", { name: "Reject batch" }));
  expect(screen.getByRole("button", { name: "Reject all" })).toBeInTheDocument();
  view.rerender(<Improvements project={{ ...p, version: 54 }} actions={actions} />);
  expect(screen.queryByRole("button", { name: "Reject all" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Reject batch" }));
  fireEvent.click(screen.getByRole("button", { name: "Reject all" }));
  expect(actions.run).toHaveBeenCalledWith("improve", { version: 54, operation: "reject" });
});

test("a publication during a selection shows its result", () => {
  const actions = { pending: false, error: null, dismiss: vi.fn(), run: vi.fn() };
  const p = selection();
  const view = render(<Improvements project={p} actions={actions} />, { wrapper: MemoryRouter });
  expect(screen.queryByText(/The work is on the branch/)).toBeNull();
  const url = "https://github.com/o/r/pull/7";
  view.rerender(<Improvements project={{ ...p, delivery: { kind: "pull_request", pr_url: url, pr_title: "T", pr_body: "B" } }} actions={actions} />);
  expect(screen.getByRole("link", { name: "Open the pull request" })).toHaveAttribute("href", url);
  view.rerender(<Improvements project={{ ...p, delivery: { kind: "dry_run", pr_url: "", pr_title: "Preview", pr_body: "B" } }} actions={actions} />);
  expect(screen.getByText("Preview")).toBeInTheDocument();
  expect(screen.getByLabelText("Two")).toBeInTheDocument();
});
