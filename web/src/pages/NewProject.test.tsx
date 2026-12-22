import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { Failure, fakeServer, later, meta, project, renderApp } from "../testing";
import { initialSettings } from "../project/improvement/ImprovementFields";
import type { CreateProjectRequest } from "../api/types";

const type = (label: string | RegExp, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const submit = () => fireEvent.click(screen.getByRole("button", { name: "Create project" }));

async function open(handlers: Parameters<typeof fakeServer>[0] = {}) {
  const server = fakeServer({
    "GET /meta": () => meta(),
    "POST /projects": () => project(),
    "POST /delivery-preview": ({ body }) => {
      const { source, agents, pull_request } = body as CreateProjectRequest;
      if (!source.url?.includes("github.com")) return { kind: "local_branch", repository: "" };
      return {
        kind: Object.values(agents).includes("simulated") ? "dry_run" : pull_request ? "pull_request" : "local_branch",
        repository: "me/todo",
      };
    },
    "GET /projects/p1": () => project(),
    ...handlers,
  });
  const view = renderApp("/projects/new");
  await screen.findByLabelText("Name");
  return { ...view, sent: () => server.requests.filter((r) => r.method === "POST" && r.path === "/projects").map((r) => r.body) };
}

test("creates a project from scratch and opens it", async () => {
  const { sent } = await open();
  expect(screen.getByText("The result stays in a local repo.")).toBeInTheDocument();
  type("Name", "Todo app");
  type("What should be built?", "A todo list");
  type("Notes (optional)", "mine");
  submit();
  expect(await screen.findByRole("heading", { name: "Todo app" })).toBeInTheDocument();
  expect(sent()).toEqual([
    {
      name: "Todo app",
      brief: "A todo list",
      notes: "mine",
      source: { kind: "new", url: "", base_branch: "" },
      agents: { planner: "simulated", implementer: "simulated", reviewer: "simulated" },
    },
  ]);
  expect(localStorage).toHaveLength(0);
});

test("says what will happen as choices change", async () => {
  const { sent } = await open({ "GET /meta": () => meta({ has_github_token: true }) });
  expect(screen.queryByLabelText("Address")).not.toBeInTheDocument();
  fireEvent.click(screen.getByLabelText("Existing git repo"));
  type("Address", "https://github.com/me/todo");
  type("Base branch (optional)", "dev");
  expect(await screen.findByText("Simulated agents: nothing will be pushed.")).toBeInTheDocument();
  expect(screen.queryByLabelText(/Push a branch/)).toBeNull();
  for (const role of ["Planner", "Implementer", "Reviewer"]) type(role, "claude");
  const publish = await screen.findByLabelText(/Push a branch/);
  expect(publish).not.toBeChecked();
  fireEvent.click(publish);
  expect(await screen.findByText(/Pushes a branch/)).toBeInTheDocument();
  type("Address", "https://github.com/other/todo");
  expect(await screen.findByLabelText(/Push a branch/)).not.toBeChecked();
  type("Address", "https://github.com/me/todo");
  fireEvent.click(await screen.findByLabelText(/Push a branch/));
  expect(await screen.findByText("Pushes a branch and opens a pull request on me/todo.")).toBeInTheDocument();
  submit();
  await waitFor(() =>
    expect(sent()).toMatchObject([
      { pull_request: true, expected_delivery: "pull_request", source: { kind: "git", url: "https://github.com/me/todo", base_branch: "dev" }, agents: { planner: "claude" } },
    ]),
  );
});

test("without a GitHub token an SSH repo can still be built locally", async () => {
  const { sent } = await open({ "GET /meta": () => meta({
    defaults: { planner: "claude", implementer: "claude", reviewer: "claude" },
  }) });
  fireEvent.click(screen.getByLabelText("Existing git repo"));
  type("Address", "git@github.com:me/todo.git");
  expect(await screen.findByLabelText(/Push a branch/)).toBeDisabled();
  expect(screen.getByText(/saved credentials or SSH key/)).toBeInTheDocument();
  expect(screen.getByText(/new branch in a local copy/)).toBeInTheDocument();
  submit();
  await waitFor(() => expect(sent()).toMatchObject([{
    pull_request: false, expected_delivery: "local_branch", source: { url: "git@github.com:me/todo.git" },
  }]));
});

test("unavailable agents can't be chosen", async () => {
  await open({ "GET /meta": () => meta({ defaults: { planner: "gone", implementer: "claude", reviewer: "claude" } }) });
  const planner = within(screen.getByLabelText("Planner"));
  expect(planner.getByRole("option", { name: "codex (not installed or not logged in)" })).toBeDisabled();
  expect(planner.getByRole("option", { name: "claude" })).toBeEnabled();
  expect(planner.getByRole("option", { name: "gone (not on this server)" })).toBeDisabled();
  expect(screen.getByLabelText("Implementer")).toHaveValue("claude");
});

test("a normal server offers only registered agents", async () => {
  await open({ "GET /meta": () => meta({
    agents: meta().agents.filter((a) => !a.test_only),
    defaults: { planner: "claude", implementer: "codex", reviewer: "claude" },
  }) });
  expect(screen.queryByRole("option", { name: /simulated/ })).toBeNull();
  expect(screen.getByText(/Real agents run commands/)).toBeInTheDocument();
});

test("a saved test agent is never silently replaced by a paid agent", async () => {
  localStorage.setItem("draft:create-project", JSON.stringify({
    name: "Saved", brief: "Try it", notes: "", kind: "new", url: "", branch: "", agents: { planner: "simulated" },
    improve: false, pullRequest: false, settings: initialSettings,
  }));
  const { sent } = await open({ "GET /meta": () => meta({
    agents: meta().agents.filter((a) => !a.test_only),
    defaults: { planner: "claude", implementer: "claude", reviewer: "claude" },
  }) });
  expect(screen.getByRole("button", { name: "Create project" })).toBeDisabled();
  expect(screen.getByRole("alert")).toHaveTextContent("Choose a replacement");
  expect(sent()).toEqual([]);
  type("Planner", "claude");
  expect(screen.getByRole("button", { name: "Create project" })).toBeEnabled();
});

test("errors appear at their fields, and nothing is lost", async () => {
  await open({
    "POST /projects": () => new Failure(400, "Some of the input is not valid.", { brief: "is required", "source.url": "does not exist" }),
  });
  type("Name", "Todo app");
  fireEvent.click(screen.getByLabelText("Existing git repo"));
  submit();
  await waitFor(() => expect(screen.getByLabelText("Address")).toHaveFocus());
  expect(screen.getByRole("alert")).toHaveTextContent("Check the marked fields");
  expect(screen.getByLabelText("What should be built?")).toHaveAccessibleDescription(/is required$/);
  expect(screen.getByLabelText("Address")).toBeInvalid();
  expect(screen.getByLabelText("Address")).toHaveAccessibleDescription(/does not exist$/);
  expect(screen.getByLabelText("Name")).toBeValid();
  expect(screen.getByLabelText("Name")).toHaveValue("Todo app");
});

test("errors of the repo go away with it", async () => {
  await open({ "POST /projects": () => new Failure(400, "Some of the input is not valid.", { "source.url": "is required" }) });
  fireEvent.click(screen.getByLabelText("Existing git repo"));
  submit();
  expect(await screen.findByRole("alert")).toHaveTextContent("Check the marked fields");
  fireEvent.click(screen.getByLabelText("Scratch"));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

test("other failures are shown too", async () => {
  await open();
  vi.stubGlobal("fetch", () => Promise.reject(new TypeError("failed")));
  submit();
  expect(await screen.findByRole("alert")).toHaveTextContent("The server can't be reached");
  expect(screen.getByRole("button", { name: "Create project" })).toBeEnabled();
});

test("a draft survives a reload", async () => {
  const { unmount } = await open();
  type("Name", "Todo app");
  type("Planner", "claude");
  unmount();
  await open();
  expect(screen.getByLabelText("Name")).toHaveValue("Todo app");
  expect(screen.getByLabelText("Planner")).toHaveValue("claude");
});

test("can't be submitted twice", async () => {
  const { promise, answer } = later();
  const { sent } = await open({ "POST /projects": () => promise });
  const form = document.querySelector("form")!;
  act(() => {
    fireEvent.submit(form);
    fireEvent.submit(form);
  });
  expect(await screen.findByRole("button", { name: "Creating…" })).toBeDisabled();
  expect(screen.getByLabelText("Name")).toBeDisabled(); // an edit would be lost
  expect(sent()).toHaveLength(1);
  await answer(project());
  expect(await screen.findByRole("heading", { name: "Todo app" })).toBeInTheDocument();
});

test("coming back while the project is being created", async () => {
  const reopenForm = async () => {
    fireEvent.click(screen.getByRole("link", { name: "projectbuilder" }));
    fireEvent.click(await screen.findByRole("link", { name: "New project" }));
  };
  let answer: (project: unknown) => void;
  const { sent } = await open({
    "GET /projects": () => [],
    "POST /projects": () => new Promise((resolve) => (answer = resolve)),
  });
  type("Name", "Todo app");
  submit();
  await waitFor(() => expect(sent()).toHaveLength(1));
  await reopenForm();
  const button = await screen.findByRole("button", { name: "Creating…" });
  expect(button).toBeDisabled();
  expect(screen.getByLabelText("Name")).toHaveValue("Todo app");
  fireEvent.submit(document.querySelector("form")!);
  expect(sent()).toHaveLength(1);
  await act(async () => answer!(new Failure(400, "x", { brief: "is required" })));
  await waitFor(() => expect(screen.getByLabelText("What should be built?")).toHaveAccessibleDescription(/is required$/));

  submit();
  await waitFor(() => expect(sent()).toHaveLength(2));
  await reopenForm();
  await screen.findByRole("button", { name: "Creating…" });
  await act(async () => answer!(project()));
  expect(await screen.findByRole("heading", { name: "Todo app" })).toBeInTheDocument();

  // The next form is empty and stays open.
  await reopenForm();
  expect(await screen.findByLabelText("Name")).toHaveValue("");
  expect(screen.getByRole("button", { name: "Create project" })).toBeEnabled();
});

test("a newer draft from another tab is kept", async () => {
  await open();
  type("Name", "Todo app");
  const other = JSON.stringify({ name: "Other" });
  localStorage.setItem("draft:create-project", other);
  submit();
  expect(await screen.findByRole("heading", { name: "Todo app" })).toBeInTheDocument();
  expect(localStorage.getItem("draft:create-project")).toBe(other);
});

test("a server policy change refreshes the preview before a mixed project can be resubmitted", async () => {
  let push = false;
  const { sent } = await open({
    "POST /delivery-preview": () => ({ kind: push ? "pull_request" : "dry_run", repository: "me/todo" }),
    "POST /projects": () => {
      push = true;
      return new Failure(409, "Delivery changed.");
    },
  });
  type("Planner", "claude");
  fireEvent.click(screen.getByLabelText("Existing git repo"));
  type("Address", "https://github.com/me/todo");
  expect(await screen.findByText(/nothing will be pushed/)).toBeInTheDocument();
  expect(screen.getByText(/Real agents run commands/)).toBeInTheDocument();
  submit();
  expect(await screen.findByRole("alert")).toHaveTextContent("Delivery changed.");
  expect(await screen.findByText(/Simulated delivery is enabled/)).toBeInTheDocument();
  expect(sent()).toMatchObject([{ expected_delivery: "dry_run" }]);
});

test("imports for assessment without sending the hidden brief", async () => {
  const { sent } = await open();
  expect(screen.queryByLabelText("Improve existing project")).toBeNull();
  type("Name", "Review");
  type("What should be built?", "Preserve this draft");
  fireEvent.click(screen.getByLabelText("Existing git repo"));
  expect(screen.getByLabelText("Build from a brief")).toBeChecked();
  type("Address", "/tmp/existing");
  fireEvent.click(screen.getByLabelText("Improve existing project"));
  expect(screen.queryByLabelText("What should be built?")).toBeNull();
  type("Mission", "Faster search");
  type("Allowed scope", "Search");
  type("Max cycles", "2");
  fireEvent.click(screen.getByLabelText(/Delegate proposal/));
  fireEvent.click(screen.getByLabelText("Scratch"));
  expect(screen.getByLabelText("What should be built?")).toHaveValue("Preserve this draft");
  fireEvent.click(screen.getByLabelText("Existing git repo"));
  expect(screen.getByLabelText("Mission")).toHaveValue("Faster search");
  await waitFor(() => expect(screen.getByRole("button", { name: "Create project" })).toBeEnabled());
  submit();
  await waitFor(() => expect(sent()).toHaveLength(1));
  expect(sent()[0]).not.toHaveProperty("brief");
  expect(sent()[0]).toMatchObject({
    source: {kind: "git", url: "/tmp/existing"},
    improvement: {mission: "Faster search", scope: "Search", strategy: "balanced", automatic: true, max_cycles: 2, minutes: 1440},
  });
});

test("warns about missing build reviewers before work starts", async () => {
  await open();
  expect(screen.queryByText(/Required review agents unavailable/)).toBeNull();
  type("Reviewer", "claude");
  expect(screen.getByText(/Required review agents unavailable/)).toHaveTextContent("codex, agy");
  type("Reviewer", "simulated");
  expect(screen.queryByText(/Required review agents unavailable/)).toBeNull();
});

test("invalid limits cannot start an imported assessment", async () => {
  const { sent } = await open();
  fireEvent.click(screen.getByLabelText("Existing git repo"));
  type("Address", "/tmp/existing");
  fireEvent.click(screen.getByLabelText("Improve existing project"));
  await waitFor(() => expect(screen.getByRole("button", { name: "Create project" })).toBeEnabled());
  type("Max cycles", "1.5");
  type("Hours", "2.5");
  submit();
  expect(sent()).toEqual([]);
  expect(screen.getByText(/whole number of cycles/)).toBeInTheDocument();
  expect(screen.getByText(/whole number of hours/)).toBeInTheDocument();
});

test("a saved draft keeps its minutes until the owner changes units", async () => {
  localStorage.setItem("draft:create-project", JSON.stringify({
    name: "Saved", brief: "", notes: "", kind: "git", url: "/tmp/existing", branch: "", agents: {}, improve: true, pullRequest: false,
    settings: { ...initialSettings, mission: "Simplify", scope: "UI", max_cycles: "2", unit: "minutes", duration: "180" },
  }));
  const { sent } = await open();
  expect(screen.getByLabelText("Minutes")).toHaveValue(180);
  type("Time limit", "days");
  expect(screen.getByText(/whole number of days from 1 to 30/)).toBeInTheDocument();
  type("Days", "3");
  await waitFor(() => expect(screen.getByRole("button", { name: "Create project" })).toBeEnabled());
  submit();
  await waitFor(() => expect(sent()).toMatchObject([{ improvement: { minutes: 4320 } }]));
});
