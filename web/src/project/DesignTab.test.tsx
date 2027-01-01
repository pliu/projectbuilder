import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, expect, test, vi } from "vitest";
import type { Correction, Project, Revision } from "../api/types";
import { batch, comment, Failure, fakeProject, fakeTheme, later, project, renderApp, revision } from "../testing";

vi.mock("mermaid", () => ({
  default: { initialize: () => {}, render: () => Promise.reject(new Error("Parse error")) },
}));
beforeEach(() => void fakeTheme());

const reviewing = (...revisions: Revision[]): Partial<Project> => ({
  phase: "approval",
  run_state: "waiting",
  allowed_actions: ["approve", "feedback", "cancel"],
  revisions,
});

async function open(first: Partial<Project>, address = "/projects/p1/design") {
  const server = fakeProject(first, {
    "GET /projects/p1/designs/1/overview.md": () => "# Text 1\n\n[storage](modules/a%20b.md#x) [gone](gone.md) [up](../x.md) [bad](a%zz.md)",
    "GET /projects/p1/designs/1/modules/a%20b.md": () => "# Storage 1\n\n[back](../overview.md)",
    "GET /projects/p1/designs/2/overview.md": () => "# Text 2",
    "GET /projects/p1/designs/1/broken.md": () => "```mermaid\ngraph LR\n```",
  });
  const { unmount } = renderApp(address);
  await screen.findByRole("heading", { name: "Todo app" });
  return { ...server, unmount };
}

const write = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const click = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const nav = () => within(screen.getByRole("navigation", { name: "Design" }));
const own = "Comment on this document";
const whole = "Comment on the whole design";
const stored = () => localStorage.getItem("draft:comments:p1:1");

test("opens documents from the list and from links", async () => {
  await open(reviewing(revision()));
  expect(await screen.findByRole("heading", { name: "Text 1" })).toBeInTheDocument();
  expect(nav().getByRole("link", { name: "Overview page" })).toHaveAttribute("aria-current", "page");
  expect(screen.getByRole("link", { name: "gone" })).toHaveAttribute("target", "_blank");
  expect(screen.getByRole("link", { name: "bad" })).toHaveAttribute("target", "_blank");
  fireEvent.click(screen.getByRole("link", { name: "storage" }));
  expect(await screen.findByRole("heading", { name: "Storage 1" })).toBeInTheDocument();
  fireEvent.click(screen.getByRole("link", { name: "back" }));
  expect(await screen.findByRole("heading", { name: "Text 1" })).toBeInTheDocument();
});

test("adds, edits, removes and sends comments", async () => {
  const { sent, after } = await open(reviewing(revision()));
  expect(screen.getByRole("button", { name: "Request changes" })).toBeDisabled();
  write(own, "One");
  click("Add another comment");
  const second = screen.getByLabelText(`${own} (2)`);
  expect(second).toHaveFocus();
  fireEvent.change(second, { target: { value: "Two" } });
  click("Add another comment");
  write(`${own} (3)`, "Three");
  fireEvent.click(screen.getAllByRole("button", { name: "Remove" })[0]!);
  write(`${own} (1)`, "Two, changed");
  write(whole, "Simplify");
  expect(nav().getByText("2 comments")).toBeInTheDocument();
  expect(screen.getByText("3 unsent comments")).toBeInTheDocument();

  after("feedback", { revisions: [revision({ decision: "changes_requested" })] });
  click("Request changes");
  await waitFor(() => expect(screen.queryByLabelText(whole)).not.toBeInTheDocument());
  expect(sent()).toEqual([
    [
      "/projects/p1/feedback",
      {
        revision: 1,
        comments: [
          { document: "overview.md", body: "Two, changed" },
          { document: "overview.md", body: "Three" },
          { document: "", body: "Simplify" },
        ],
      },
    ],
  ]);
  expect(stored()).toBeNull();
});

test("comments survive a reload and a conflict", async () => {
  const { unmount } = await open(reviewing(revision()));
  write(own, "Keep me");
  unmount();
  const { handlers } = await open(reviewing(revision()));
  expect(screen.getByLabelText(own)).toHaveValue("Keep me");
  handlers["POST /projects/p1/feedback"] = () => new Failure(409, "Revision 1 is no longer current.");
  click("Request changes");
  expect(await screen.findByRole("alert")).toHaveTextContent("Revision 1 is no longer current.");
  expect(screen.getByLabelText(own)).toHaveValue("Keep me");
});

test("comments that were accepted before a reload are not offered again", async () => {
  const { unmount } = await open(reviewing(revision()));
  write(own, "Shorter");
  unmount();
  const first = revision({ decision: "changes_requested", comments: [comment({ document: "overview.md", body: "Shorter" })] });
  const view = await open(reviewing(first, revision({ number: 2 })));
  await waitFor(() => expect(stored()).toBeNull());
  expect(screen.getByLabelText(own)).toHaveValue("");
  write(own, "Shorter"); // the same again, about the new revision
  view.change(reviewing(first, revision({ number: 2, summary: "Changed" })));
  await act(async () => {});
  expect(screen.getByLabelText(own)).toHaveValue("Shorter");
  expect(stored()).not.toBeNull();
});

test("approves", async () => {
  const { sent, after } = await open(reviewing(revision()));
  after("approve", { phase: "breakdown", revisions: [revision({ decision: "approved" })] });
  click("Approve");
  await waitFor(() => expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument());
  expect(sent()).toEqual([["/projects/p1/approve", { revision: 1, hashes: ["hash-one", "hash-two"] }]]);
});

test("asks before approving with unsent comments", async () => {
  const { sent, after } = await open(reviewing(revision()));
  after("approve", { phase: "breakdown", revisions: [revision({ decision: "approved" })] });
  write(whole, "Wait");
  click("Approve");
  expect(screen.getByText(/Approve without sending 1 comment/)).toBeInTheDocument();
  expect(sent()).toEqual([]);
  click("Keep reviewing");
  expect(screen.getByLabelText(whole)).toHaveValue("Wait");
  click("Approve");
  click("Approve and discard");
  await waitFor(() => expect(stored()).toBeNull());
  expect(sent()).toHaveLength(1);
});

test("a broken diagram can be added to a comment", async () => {
  await open(reviewing(revision({ documents: [{ path: "broken.md", title: "Broken" }] })));
  fireEvent.click(await screen.findByRole("button", { name: "Comment on this" }));
  expect(screen.getByLabelText(own)).toHaveValue('The diagram that starts with "graph LR" can\'t be drawn:\nParse error');
  expect(screen.getByLabelText(own)).toHaveFocus();
  expect(screen.getByText("1 unsent comment")).toBeInTheDocument();
});

const first = revision({
  decision: "changes_requested",
  decided_at: "2026-12-03T11:00:00Z",
  decided_by: "local",
  comments: [
    comment({ document: "overview.md", body: "Use SQLite", response_action: "changed", response_note: "Done so", response_revision: 2 }),
    comment({ document: "modules/a b.md", body: "Why?", response_action: "not_changed", response_note: "Because", response_revision: 2 }),
    comment({ body: "Simplify", response_action: "changed", response_note: "Less now", response_revision: 2 }),
  ],
});
const second = revision({ number: 2, documents: [{ path: "overview.md", title: "Overview page" }] });

test("a later revision starts with the responses to the comments", async () => {
  await open(reviewing(first, second));
  expect(await screen.findByRole("heading", { name: "Text 2" })).toBeInTheDocument();
  const answered = screen.getByRole("heading", { name: "Responses to your comments on revision 1" }).parentElement!;
  const items = within(answered).getAllByRole("listitem");
  expect(items.map((i) => i.textContent)).toEqual([
    "Overview pageUse SQLiteChanged: Done so",
    "modules/a b.md (no longer part of the design)Why?Not changed: Because",
    "The design as a wholeSimplifyChanged: Less now",
  ]);
  expect(within(items[0]!).getByRole("link")).toHaveAttribute("href", "/projects/p1/design?document=overview.md");
  expect(within(items[1]!).getByRole("link")).toHaveAttribute("href", "/projects/p1/design?revision=1&document=modules%2Fa+b.md");
});

test("earlier revisions can be read but not reviewed", async () => {
  await open(reviewing(first, second));
  fireEvent.change(screen.getByLabelText("Revision"), { target: { value: "1" } });
  expect(await screen.findByRole("heading", { name: "Text 1" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
  expect(screen.queryByLabelText(own)).not.toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Comments on this document" }).nextSibling).toHaveTextContent("Use SQLite");
  expect(nav().getByRole("link", { name: "Storage" })).toHaveAttribute("href", "/projects/p1/design?revision=1&document=modules%2Fa+b.md");
});

test("a newer revision is loaded with a notice, and comments are kept", async () => {
  const { change } = await open(reviewing(revision()), "/projects/p1/design?document=modules%2Fa+b.md");
  write(own, "About storage");
  write(whole, "In general");
  change(reviewing(first, second));
  expect(await screen.findByText(/Revision 2 has replaced revision 1/)).toHaveTextContent("Your unsent comments were kept");
  expect(await screen.findByRole("heading", { name: "Text 2" })).toBeInTheDocument();
  expect(screen.getByLabelText(`${whole} (1)`)).toHaveValue("About modules/a b.md: About storage");
  expect(screen.getByLabelText(`${whole} (2)`)).toHaveValue("In general");
  click("Dismiss");
  expect(screen.queryByText(/has replaced/)).not.toBeInTheDocument();
});

test("the question about approving goes away with its revision", async () => {
  const { change, sent } = await open(reviewing(revision()));
  write(whole, "Wait");
  click("Approve");
  change(reviewing(first, second));
  await screen.findByText(/Revision 2 has replaced revision 1/);
  expect(screen.queryByRole("button", { name: "Approve and discard" })).not.toBeInTheDocument();
  expect(sent()).toEqual([]);
});

test("comments can't be edited while they are being sent", async () => {
  const { handlers, change } = await open(reviewing(revision()));
  const { promise, answer } = later();
  handlers["POST /projects/p1/feedback"] = () => promise;
  write(own, "One");
  click("Request changes");
  await waitFor(() => expect(screen.getByLabelText(own)).toBeDisabled());
  expect(screen.getByLabelText(whole)).toBeDisabled();
  expect(screen.getByRole("button", { name: "Add another comment" })).toBeDisabled();
  const asked = revision({ decision: "changes_requested", comments: [comment({ document: "overview.md", body: "One" })] });
  change({ revisions: [asked] });
  await answer(project({ revisions: [asked] }));
  await waitFor(() => expect(stored()).toBeNull());
});

test("coming back to a newer revision says so until it is dismissed", async () => {
  const { unmount } = await open(reviewing(revision()));
  expect(screen.queryByText(/has replaced/)).not.toBeInTheDocument();
  unmount();
  const view = await open(reviewing(first, second));
  expect(screen.getByText(/Revision 2 has replaced revision 1/)).not.toHaveTextContent("comments");
  const newer = '{"revision":2,"comments":[{"document":"","body":"From another tab"}]}';
  localStorage.setItem("draft:comments:p1:1", newer);
  click("Dismiss");
  expect(stored()).toBe(newer);
  view.unmount();
  await open(reviewing(first, second));
  expect(screen.getByLabelText(whole)).toHaveValue("From another tab");
  expect(screen.queryByText(/has replaced/)).not.toBeInTheDocument();
});

test("a newer revision is announced even if it has been approved", async () => {
  const { unmount } = await open(reviewing(revision()));
  unmount();
  await open({ phase: "implementation", revisions: [first, { ...second, decision: "approved" }] });
  expect(screen.getByText(/Revision 2 has replaced revision 1/)).toBeInTheDocument();
});

test("dismissing an old notice does not bring back that of a newer revision", async () => {
  const view = await open(reviewing(revision()));
  view.change(reviewing(first, second));
  await screen.findByText(/Revision 2 has replaced/);
  localStorage.setItem("seen:p1", "3"); // by another tab
  click("Dismiss");
  expect(localStorage.getItem("seen:p1")).toBe("3");
  expect(screen.queryByText(/has replaced/)).not.toBeInTheDocument();
});

test("only what the server got is left out of the draft", async () => {
  const { change } = await open(reviewing(revision()));
  write(own, "Same");
  click("Add another comment");
  write(`${own} (2)`, "Same");
  click("Add another comment");
  write(`${own} (3)`, "Edited since");
  write(whole, "Sent");
  const comments = [comment({ document: "overview.md", body: "Same" }), comment({ body: "Sent" }), comment({ body: "Before the edit" })];
  change(reviewing(revision({ decision: "changes_requested", comments }), second));
  expect(await screen.findByText("2 unsent comments")).toBeInTheDocument();
  expect(screen.getByLabelText(`${own} (1)`)).toHaveValue("Same");
  expect(screen.getByLabelText(`${own} (2)`)).toHaveValue("Edited since");
  expect(screen.getByLabelText(whole)).toHaveValue("");
});

test("a comment that moved stays there when its document comes back, and blank ones are dropped", async () => {
  const { change } = await open(reviewing(revision()), "/projects/p1/design?document=modules%2Fa+b.md");
  write(own, "About storage");
  click("Add another comment");
  change(reviewing(first, second));
  expect(await screen.findByDisplayValue("About modules/a b.md: About storage")).toBeInTheDocument();
  expect(screen.getByText("1 unsent comment")).toBeInTheDocument();
  expect(screen.getAllByLabelText(new RegExp(whole))).toHaveLength(1);
  const asked = { ...second, decision: "changes_requested" } as const;
  change(reviewing(first, { ...asked, comments: [comment({ body: "Other" })] }, revision({ number: 3 })));
  await screen.findByText(/Revision 3 has replaced/);
  expect(screen.getByLabelText(whole)).toHaveValue("About modules/a b.md: About storage");
});

test("without a design", async () => {
  await open({});
  expect(screen.getByText("There is no design yet.")).toBeInTheDocument();
});

test("an older revision says that another one is waiting", async () => {
  const { change } = await open(reviewing(revision()), "/projects/p1/design?revision=1");
  await screen.findByRole("heading", { name: "Text 1" });
  expect(screen.queryByText(/older revision/)).not.toBeInTheDocument();
  change(reviewing(revision({ decision: "changes_requested" }), revision({ number: 2 })));
  expect(await screen.findByText(/older revision/)).toBeInTheDocument();
  fireEvent.click(screen.getByRole("link", { name: "Revision 2" }));
  expect(await screen.findByRole("heading", { name: "Text 2" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Approve" })).toBeInTheDocument();
});

test("a document that was edited on disk is read again", async () => {
  const { handlers } = await open(reviewing(revision()));
  await screen.findByRole("heading", { name: "Text 1" });
  fireEvent.click(screen.getByRole("link", { name: "storage" }));
  await screen.findByRole("heading", { name: "Storage 1" });
  let answer: (text: string) => void;
  handlers["GET /projects/p1/designs/1/overview.md"] = () => new Promise((resolve) => (answer = resolve));
  fireEvent.click(screen.getByRole("link", { name: "back" }));
  await waitFor(() => expect(answer).toBeDefined());
  expect(screen.queryByRole("heading", { name: "Text 1" })).not.toBeInTheDocument();
  await act(async () => answer("# Edited"));
  expect(await screen.findByRole("heading", { name: "Edited" })).toBeInTheDocument();
});

test("approving asks about comments from another tab", async () => {
  const { sent } = await open(reviewing(revision()));
  await screen.findByRole("heading", { name: "Text 1" });
  const key = "draft:comments:p1:1";
  localStorage.setItem(key, JSON.stringify({ revision: 1, comments: [{ document: "", body: "Wait" }] }));
  click("Approve");
  expect(screen.getByText(/Approve without sending 1 comment/)).toBeInTheDocument();
  expect(sent()).toEqual([]);
});

test("a cancelled project's design is not waiting for review", async () => {
  await open({ ...reviewing(revision()), phase: "cancelled", run_state: "finished", allowed_actions: [] });
  expect(await screen.findByRole("option", { name: "1, not decided" })).toBeInTheDocument();
});

test("a live edit replaces open text and requires another review without losing comments", async () => {
  const { handlers, change, sent } = await open(reviewing(revision()));
  await screen.findByRole("heading", { name: "Text 1" });
  write(own, "Keep me");
  click("Approve");
  handlers["GET /projects/p1/designs/1/overview.md"] = () => "# Updated";
  change(reviewing(revision({ hashes: ["updated", "hash-two"] })));
  expect(await screen.findByRole("heading", { name: "Updated" })).toBeInTheDocument();
  expect(screen.getByText(/Review these changed documents/)).toHaveTextContent("overview.md");
  expect(screen.getByLabelText(own)).toHaveValue("Keep me");
  expect(screen.getByRole("button", { name: "Approve" })).toBeDisabled();
  expect(sent()).toEqual([]);
  click("I’ve reviewed the changes");
  expect(screen.getByRole("button", { name: "Approve" })).toBeEnabled();
});

test("abandoned reviews and unanswered comments stay with the earlier design", async () => {
  await open(reviewing(
    revision({ number: 1, comments: [comment({ body: "Previous build" })] }),
    revision({ number: 2 }),
  ));
  expect(screen.getByRole("option", { name: "1, not decided" })).toBeInTheDocument();
  expect(screen.queryByText("Responses to your comments on revision 1")).toBeNull();
});

const correction: Correction = {
  checkpoint: "abc", base: "base", commit: "commit", task: 1, iteration: 4, stage: "correctness",
  after_task: 0, revision: 1, state: "approved", proposer: "claude", reviewer: "codex", owner: "",
  proposed_at: "2026-12-01T14:00:00Z", reviewed_at: "2026-12-01T14:00:15Z", decided_at: "2026-12-01T14:00:15Z",
  review: "Verified in the playtest", note: "", owner_question: "",
  files: [{ file: "overview.md", summary: "Correct the hint", reason: "The portal already works",
    diff: "-portal\n+relay", cumulative: "-original\n+relay" }],
};

test("shows the last approved text, original and cumulative diff independently of rejected edits", async () => {
  fakeProject({
    phase: "implementation", revisions: [revision({ decision: "approved" })],
    work: { operation: "", stage: "build", batches: [batch({ corrections: [correction, { ...correction, state: "rejected", checkpoint: "other" }] })] },
  }, {
    "GET /projects/p1/designs/1/overview.md?checkpoint=abc": () => "# New hint",
    "GET /projects/p1/designs/1/overview.md": () => "# Original hint",
  });
  renderApp("/projects/p1/design");
  await screen.findByRole("heading", { name: "New hint" });
  expect(screen.getByText(/-original/)).toBeInTheDocument();
  fireEvent.click(screen.getByRole("link", { name: "Originally approved" }));
  await screen.findByRole("heading", { name: "Original hint" });
  fireEvent.click(screen.getByRole("link", { name: "Current design" }));
  await screen.findByRole("heading", { name: "New hint" });
});

test("sends a decision bound to the reviewed proposal and version", async () => {
  const server = await open({
    phase: "implementation", run_state: "waiting", allowed_operations: ["approve_correction", "reject_correction"],
    work: { operation: "", stage: "build", batches: [batch({ corrections: [{ ...correction, state: "owner", decided_at: null }] })] },
    revisions: [revision({ decision: "approved" })], version: 10,
  });
  server.after("work", { phase: "implementation" });
  write("Decision note (optional)", "Keep the original");
  click("Reject correction");
  await waitFor(() => expect(server.sent()).toEqual([["/projects/p1/work", {
    operation: "reject_correction", version: 10, proposal: "abc", text: "Keep the original",
  }]]));
});
