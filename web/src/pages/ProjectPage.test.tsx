import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import type { Project } from "../api/types";
import { Failure, fakeProject, fakeServer, later, project, renderApp, revision, summary, task } from "../testing";

const click = (name: string) => fireEvent.click(screen.getByRole("button", { name }));

async function open(first: Partial<Project>, actions: Record<string, Partial<Project> | Failure> = {}) {
  const server = fakeProject(first);
  for (const [name, next] of Object.entries(actions)) server.after(name, next);
  renderApp("/projects/p1");
  await screen.findByRole("heading", { name: "Todo app" });
  return server;
}

test("shows how far the project is", async () => {
  const done = task({ status: "done" });
  await open({ phase: "implementation", tasks: [done, task({ number: 2 }), task({ number: 3 })] });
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
  await open({ phase: "completed", run_state: "finished", build_reviews: [task({ number: 0, after_task: 1, status: "done_with_issues" })] });
  expect(screen.getByText("Completed with open issues", { selector: ".status" })).toBeInTheDocument();
  expect(screen.getByText("Delivery")).toHaveTextContent("Delivery (done)");
  expect(document.querySelector("[aria-current=step]")).toBeNull();
});

test("a cancelled project has no phases", async () => {
  await open({ phase: "cancelled", run_state: "finished" });
  expect(screen.getByText("Cancelled", { selector: ".status" })).toBeInTheDocument();
  expect(screen.queryByRole("list", { name: "Phases" })).not.toBeInTheDocument();
});

test("an unknown project", async () => {
  fakeServer({});
  renderApp("/projects/x");
  expect(await screen.findByRole("alert")).toHaveTextContent("There is nothing at this address.");
});

test("pauses and resumes", async () => {
  const paused: Partial<Project> = { run_state: "paused", allowed_actions: ["resume", "cancel"] };
  const { sent } = await open({}, { pause: paused, resume: {} });
  click("Pause");
  expect(await screen.findByRole("heading", { name: "Paused" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Pause" })).not.toBeInTheDocument();
  click("Resume");
  expect(await screen.findByRole("button", { name: "Pause" })).toBeInTheDocument();
  expect(sent()).toEqual([
    ["/projects/p1/pause", {}],
    ["/projects/p1/resume", {}],
  ]);
});

test("asks within the page before it cancels", async () => {
  const { sent } = await open({}, { cancel: { phase: "cancelled", run_state: "finished", allowed_actions: [] } });
  click("Cancel");
  expect(screen.getByRole("button", { name: "Keep it" })).toHaveFocus();
  click("Keep it");
  expect(screen.getByRole("button", { name: "Cancel" })).toHaveFocus();
  click("Cancel");
  fireEvent.keyDown(screen.getByRole("group", { name: "Cancel" }), { key: "Escape" });
  expect(sent()).toEqual([]);
  click("Cancel");
  click("Cancel the project");
  expect(await screen.findByRole("heading", { name: "Cancelled" })).toBeInTheDocument();
  expect(sent()).toEqual([["/projects/p1/cancel", { build: 1 }]]);
  expect(screen.queryByRole("button", { name: /Cancel|Pause|Resume/ })).not.toBeInTheDocument();
});

test("a conflict shows what changed", async () => {
  const { handlers } = await open({}, { pause: new Failure(409, "The project can't be paused now.") });
  handlers["GET /projects/p1"] = () => project({ run_state: "waiting", phase: "approval", allowed_actions: ["approve"], revisions: [revision()] });
  click("Pause");
  const alert = await screen.findByRole("alert");
  await waitFor(() =>
    expect(alert).toHaveTextContent("The project can't be paused now. The project is now shown as it is: needs your review."),
  );
  expect(screen.queryByRole("button", { name: "Pause" })).not.toBeInTheDocument();
  click("Dismiss");
  await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
});

test("says so if the project can't be loaded after a conflict", async () => {
  const { handlers } = await open({}, { pause: new Failure(409, "The project can't be paused now.") });
  handlers["GET /projects/p1"] = () => new Failure(500, "Something went wrong.");
  click("Pause");
  expect(await screen.findByText(/could not be loaded again/)).toBeInTheDocument();
  expect(screen.getByText(/can't be paused now/)).not.toHaveTextContent("shown as it is");
});

test("shows what a change returned if the project can't be loaded again", async () => {
  const { handlers } = await open({ updated_at: "2026-12-03T10:00:00Z" });
  handlers["GET /projects/p1"] = () => new Failure(500, "Something went wrong.");
  handlers["POST /projects/p1/cancel"] = () =>
    project({ phase: "cancelled", run_state: "finished", allowed_actions: [], updated_at: "2026-12-03T10:00:01Z" });
  click("Cancel");
  click("Cancel the project");
  expect(await screen.findByRole("heading", { name: "Cancelled" })).toBeInTheDocument();
  expect(await screen.findByText(/could not be loaded again/)).toBeInTheDocument();
});

test("notes can't be saved twice at once by switching tabs", async () => {
  const { handlers, change, sent } = await open({});
  const { promise, answer } = later();
  handlers["PATCH /projects/p1"] = () => promise;
  fireEvent.change(screen.getByLabelText("Notes"), { target: { value: "first" } });
  click("Save");
  await waitFor(() => expect(sent()).toHaveLength(1));
  fireEvent.click(screen.getByRole("link", { name: "Design" }));
  fireEvent.click(screen.getByRole("link", { name: "Overview" }));
  expect(screen.getByLabelText("Notes")).toBeDisabled();
  await answer(project({ notes: "first" }));
  change({ notes: "first" });
  await waitFor(() => expect(screen.getByLabelText("Notes")).toBeEnabled());
  expect(localStorage).toHaveLength(0);
  change({ notes: "from elsewhere" });
  await waitFor(() => expect(screen.getByLabelText("Notes")).toHaveValue("from elsewhere"));
});

test("drafts that were accepted before a reload are dropped", async () => {
  localStorage.setItem("draft:answers:p1:1", '{"q":"One"}');
  localStorage.setItem("draft:notes:p1", '{"from":"old","to":"saved"}');
  const round = { number: 1, answered_at: "2026-12-03T10:00:00Z", questions: [] };
  await open({ notes: "saved", rounds: [round] });
  await waitFor(() => expect(localStorage).toHaveLength(0));
});

test("a late answer does not undo a live update", async () => {
  const { change, handlers } = await open({});
  const { promise, answer } = later();
  handlers["PATCH /projects/p1"] = () => promise;
  fireEvent.change(screen.getByLabelText("Notes"), { target: { value: "mine" } });
  click("Save");
  await waitFor(() => expect(screen.getByLabelText("Notes")).toBeDisabled()); // an edit would be lost
  const review: Partial<Project> = { run_state: "waiting", phase: "approval", allowed_actions: ["approve"], revisions: [revision()], notes: "mine" };
  change(review);
  expect(await screen.findByText("Needs your review")).toBeInTheDocument();
  await answer(project({ notes: "mine" })); // read before the planner was done
  expect(await screen.findByText("Saved")).toBeInTheDocument();
  expect(screen.getByText("Needs your review")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Pause" })).not.toBeInTheDocument();
});

test("a late answer does not undo a live update even if the project can't be loaded again", async () => {
  const { change, handlers } = await open({});
  const { promise, answer } = later();
  handlers["POST /projects/p1/pause"] = () => promise;
  click("Pause");
  change({ phase: "cancelled", run_state: "finished", allowed_actions: [], updated_at: "2026-12-03T10:00:02Z" });
  expect(await screen.findByRole("heading", { name: "Cancelled" })).toBeInTheDocument();
  handlers["GET /projects/p1"] = () => new Failure(500, "Something went wrong.");
  await answer(project({ run_state: "paused", allowed_actions: ["resume"], updated_at: "2026-12-03T10:00:01Z" }));
  expect(await screen.findByText(/could not be loaded again/)).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Cancelled" })).toBeInTheDocument();
});

test("a late answer is compared to the microsecond", async () => {
  const { handlers } = await open({ notes: "old", updated_at: "2026-12-03T10:00:00.0001Z" });
  handlers["GET /projects/p1"] = () => new Failure(500, "Something went wrong.");
  handlers["PATCH /projects/p1"] = () => project({ notes: "mine", updated_at: "2026-12-03T10:00:00.00085Z" });
  fireEvent.change(screen.getByLabelText("Notes"), { target: { value: "mine" } });
  click("Save");
  expect(await screen.findByText("Saved")).toBeInTheDocument();
  expect(screen.getByLabelText("Notes")).toHaveValue("mine");
});

test("the list has the new name after a project was renamed", async () => {
  let name = "Todo app";
  const { handlers } = await open({});
  handlers["GET /projects"] = () => [summary({ name })];
  fireEvent.click(screen.getByRole("link", { name: "projectbuilder" }));
  fireEvent.click(await screen.findByRole("link", { name: /Todo app/ }));
  fireEvent.change(await screen.findByLabelText("Name"), { target: { value: "Groceries" } });
  handlers["PATCH /projects/p1"] = () => {
    name = "Groceries";
    return project({ name, updated_at: "2026-12-04T10:00:00Z" });
  };
  click("Save");
  await screen.findByText("Saved");
  fireEvent.click(screen.getByRole("link", { name: "projectbuilder" }));
  expect(await screen.findByRole("link", { name: /Groceries/ })).toBeInTheDocument();
});

test("a conflict is explained even after leaving the page and coming back", async () => {
  const { handlers } = await open({});
  const { promise, answer } = later();
  handlers["GET /projects"] = () => [summary()];
  handlers["POST /projects/p1/pause"] = () => promise;
  click("Pause");
  await waitFor(() => expect(screen.getByRole("button", { name: "Pause" })).toBeDisabled());
  fireEvent.click(screen.getByRole("link", { name: "projectbuilder" }));
  fireEvent.click(await screen.findByRole("link", { name: /Todo app/ }));
  expect(await screen.findByRole("button", { name: "Pause" })).toBeDisabled();
  await answer(new Failure(409, "The project can't be paused now."));
  expect(await screen.findByText(/can't be paused now/)).toBeInTheDocument();
});

test("a live update does not replace a field the user is in, even if it was the same for a while", async () => {
  const { change } = await open({ notes: "" });
  const notes = screen.getByLabelText("Notes");
  fireEvent.change(notes, { target: { value: "Done" } });
  change({ notes: "Done" });
  await waitFor(() => expect(screen.getByRole("button", { name: "Save" })).toBeDisabled());
  change({ notes: "from elsewhere" });
  await waitFor(() => expect(screen.getByRole("button", { name: "Save" })).toBeEnabled());
  expect(notes).toHaveValue("Done");
});

test("a live update leaves the drafts of other tabs alone", async () => {
  localStorage.setItem("draft:name:p1", '{"from":"Todo app","to":"New"}');
  localStorage.setItem("draft:notes:p1", '{"from":"","to":"older"}');
  const { change } = await open({});
  const newer = '{"from":"","to":"newer"}';
  localStorage.setItem("draft:notes:p1", newer); // by another tab
  change({ name: "New" });
  await screen.findByRole("heading", { name: "New" });
  fireEvent.blur(screen.getByLabelText("Name"));
  expect(localStorage.getItem("draft:notes:p1")).toBe(newer);
});

test("a field that was changed back is not sent even if the server's changed before the user left it", async () => {
  const view = await open({ notes: "old" });
  const notes = screen.getByLabelText("Notes");
  fireEvent.change(notes, { target: { value: "temporary" } });
  fireEvent.change(notes, { target: { value: "old" } });
  view.change({ name: "Renamed", notes: "from elsewhere" });
  await screen.findByRole("heading", { name: "Renamed" });
  expect(notes).toHaveValue("old"); // the user is still there
  expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  fireEvent.blur(notes);
  expect(notes).toHaveValue("from elsewhere");
  fireEvent.change(screen.getByLabelText("Name"), { target: { value: "New" } });
  view.handlers["PATCH /projects/p1"] = () => project({ name: "New", notes: "from elsewhere" });
  click("Save");
  await waitFor(() => expect(view.sent()).toEqual([["/projects/p1", { name: "New" }]]));
});

test("a field that was changed back is not sent", async () => {
  const view = await open({ notes: "old" });
  fireEvent.change(screen.getByLabelText("Notes"), { target: { value: "mine" } });
  fireEvent.change(screen.getByLabelText("Notes"), { target: { value: "old" } });
  fireEvent.blur(screen.getByLabelText("Notes"));
  expect(localStorage).toHaveLength(0);
  view.change({ notes: "from elsewhere" });
  await waitFor(() => expect(screen.getByLabelText("Notes")).toHaveValue("from elsewhere"));
  fireEvent.change(screen.getByLabelText("Name"), { target: { value: "New" } });
  view.handlers["PATCH /projects/p1"] = () => project({ name: "New", notes: "from elsewhere" });
  click("Save");
  await waitFor(() => expect(view.sent()).toEqual([["/projects/p1", { name: "New" }]]));
});

test("sent answers are cleared even if the next questions are already there", async () => {
  const round = (number: number) => ({
    number, answered_at: null,
    questions: [{ id: `q${number}`, text: `Question ${number}`, why: "", options: ["Yes"], answer: "" }],
  });
  const asking = (...rounds: number[]): Partial<Project> => ({ run_state: "waiting", allowed_actions: ["answers"], rounds: rounds.map(round) });
  const { change, handlers } = await open(asking(1));
  const { promise, answer } = later();
  handlers["POST /projects/p1/answers"] = () => promise;
  fireEvent.change(screen.getByLabelText("Question 1"), { target: { value: "One" } });
  click("Send answers");
  await waitFor(() => expect(screen.getByLabelText("Question 1")).toBeDisabled());
  expect(screen.getByRole("button", { name: "Yes" })).toBeDisabled();
  change(asking(1, 2));
  expect(await screen.findByLabelText("Question 2")).toHaveValue("");
  await answer(project(asking(1)));
  await waitFor(() => expect(screen.getByLabelText("Question 2")).toBeEnabled());
  expect(localStorage).toHaveLength(0);
});

test("edits the name and notes without losing text to live updates", async () => {
  const view = await open({ notes: "old" });
  const notes = screen.getByLabelText("Notes");
  expect(notes).toHaveValue("old");
  expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  fireEvent.change(notes, { target: { value: "mine" } });
  view.change({ name: "Renamed", notes: "from elsewhere" });
  expect(await screen.findByRole("heading", { name: "Renamed" })).toBeInTheDocument();
  expect(screen.getByLabelText("Name")).toHaveValue("Renamed");
  expect(notes).toHaveValue("mine");
  view.handlers["PATCH /projects/p1"] = () => project({ name: "Renamed", notes: "mine" });
  click("Save");
  expect(await screen.findByText("Saved")).toBeInTheDocument();
  expect(view.sent()).toEqual([["/projects/p1", { notes: "mine" }]]);
  expect(localStorage).toHaveLength(0);
});

test("an invalid name is marked", async () => {
  const { handlers } = await open({});
  handlers["PATCH /projects/p1"] = () => new Failure(400, "Some of the input is not valid.", { name: "is required" });
  fireEvent.change(screen.getByLabelText("Name"), { target: { value: " " } });
  click("Save");
  await waitFor(() => expect(screen.getByLabelText("Name")).toHaveAccessibleDescription("is required"));
});

test("the tabs are in the address", async () => {
  fakeServer({ "GET /projects/p1": () => project() });
  renderApp("/projects/p1/design");
  expect(await screen.findByRole("link", { name: "Design" })).toHaveAttribute("aria-current", "page");
  expect(screen.getByText("There is no design yet.")).toBeInTheDocument();
  fireEvent.click(screen.getByRole("link", { name: "Overview" }));
  expect(screen.getByRole("heading", { name: "Brief" })).toBeInTheDocument();
});

test("rechecks a step that is still stopping even without another workflow event", async () => {
  const stopped = { phase: "cancelled", run_state: "finished", allowed_actions: [] } satisfies Partial<Project>;
  const server = await open({ ...stopped, stopping: true });
  expect(screen.getByText(/still stopping/)).toBeInTheDocument();
  server.handlers["GET /projects/p1"] = () => project(stopped);
  await waitFor(() => expect(screen.queryByText(/still stopping/)).toBeNull(), { timeout: 3000 });
});

test("a build that is in the repo can finish without its pull request", async () => {
  const { sent } = await open({ phase: "delivery", run_state: "failed", allowed_actions: ["retry", "finish_local"] },
    { finish_local: { phase: "completed", run_state: "finished", allowed_actions: ["continue"] } });
  expect(screen.queryByRole("button", { name: "Cancel" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Finish without publishing" }));
  expect(sent()).toEqual([]);
  fireEvent.click(screen.getByRole("button", { name: "Finish the build" }));
  await waitFor(() => expect(sent()).toEqual([["/projects/p1/finish_local", { build: 1 }]]));
});

const emptyBatch = { session: "s", number: 0, build: 0, settings: { mission: "x", scope: "x", check: "" }, items: [], proposals: [], feedback: [], evidence: [], checks: [],
  before: null, after: null, base: "", candidate: "", verify: "", critique: "", diff: "", verdict: "", evaluation: "", decision: "", reason: "" };

test("shows commits only for builds that are in the repo", async () => {
  const build = (number: number) => ({ number, brief: "x", start_sha: "a".repeat(40), end_sha: String(number).repeat(40), revision: number, last_task: number,
    pr_url: "", finished_at: "2026-12-03T10:00:00Z" });
  const batch = (number: number, decision: string) => ({ ...emptyBatch, number, build: number, decision });
  await open({
    phase: "completed", run_state: "finished", accepted: 1, builds: [build(1), build(2), build(3)] as unknown as Project["builds"],
    improvement: { stage: "finished", unpublished: [], batches: [batch(1, "accepted"), batch(2, "rejected"), batch(3, "discarded")] } as unknown as Project["improvement"],
  });
  expect(screen.getByText(`${"a".repeat(10)}..${"1".repeat(10)}`)).toBeInTheDocument();
  expect(screen.queryByText(/\.\.[23]/)).toBeNull();
});

test("an import has no batch yet", async () => {
  await open({ phase: "setup", improvement: { stage: "setup", batches: [emptyBatch], unpublished: [] } as unknown as Project["improvement"] });
  expect(screen.queryByText(/^Batch/)).toBeNull();
});
