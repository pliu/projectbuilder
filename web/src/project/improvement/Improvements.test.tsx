import { fireEvent, render, screen } from "@testing-library/react";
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
      proposals: ["One","Two"].map(id => ({id, title: id, status: "open", rationale: "Reason for " + id, criteria: [], dependencies: []})),
    }] } as unknown as Project["improvement"],
  });
}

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
