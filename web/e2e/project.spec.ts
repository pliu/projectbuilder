import { once } from "node:events";
import { appendFileSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { join } from "node:path";
import type { Comment, Finding, HistoryEntry, Project } from "../src/api/types";
import { type App, completed, createApprovedProject, createBlockedProject, createProject, expect, skipQuestions, test } from "./app";

const commits = [
  "Task 3: Finishing touches",
  "Task 2: Interface",
  "Task 1: Storage",
  "Add the architecture of Todo app",
];

const commitSubjects = (app: App, folder: string, branch: string) =>
  app.git(join(folder, "repo"), "log", "--format=%s", branch).split("\n");

const decisions = { changed: "Changed", not_changed: "Not changed", fixed: "Fixed", disputed: "Disputed" };

/** How the page shows a response to a comment or a finding. */
const response = ({ response_action: action, response_note: note }: Comment | Finding) =>
  action === "" ? "" : `${decisions[action]}: ${note}`;

test("from an idea to finished work", async ({ page, app }) => {
  const id = await createProject(page, app, "A todo list for my family");

  // Questions
  await expect(page.getByRole("heading", { name: "3 questions for you" })).toBeVisible();
  const boxes = page.getByPlaceholder("Let the planner decide");
  await boxes.nth(0).fill("My family");
  await page.reload();
  await expect(boxes.nth(0)).toHaveValue("My family");
  await page.getByRole("button", { name: "Send answers" }).click();
  await expect(page.getByRole("heading", { name: "1 question for you" })).toBeVisible();
  await boxes.fill("A thousand tasks");
  await page.getByRole("button", { name: "Send answers" }).click();

  // The first revision: diagrams, one of them broken, links between documents, and comments
  await expect(page.getByRole("link", { name: "Open the design" })).toBeVisible();
  const { folder } = await app.get<Project>(`/projects/${id}`);
  appendFileSync(join(folder, "design/rev-001/overview.md"), "\n```mermaid\nflowchart LR\n  A -->\n```\n");
  await page.getByRole("link", { name: "Open the design" }).click();
  await expect(page.locator(".diagram-area svg")).toHaveCount(2);
  await expect(page.locator(".diagram-area").first()).toContainText("User");
  await page.getByRole("button", { name: "Full screen" }).first().click();
  await expect(page.getByRole("dialog").locator("svg")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByText("This diagram can't be drawn.")).toBeVisible();
  await expect(page.locator(".diagram code")).toContainText("A -->");
  await page.getByRole("button", { name: "Comment on this" }).click();
  const comment = page.getByLabel("Comment on this document");
  await expect(comment).toHaveValue(/can't be drawn/);
  await comment.fill(`${await comment.inputValue()}\nUse a single file`);
  await page.locator(".markdown").getByRole("link", { name: "Storage" }).click();
  await expect(page.getByRole("navigation", { name: "Design" }).getByRole("link", { name: "Storage" })).toHaveAttribute(
    "aria-current",
    "page",
  );
  await page.getByLabel("Comment on the whole design").fill("Keep it small");
  await expect(page.getByText("2 unsent comments")).toBeVisible();
  await page.getByRole("button", { name: "Request changes" }).click();

  // The second revision responds
  await expect(page.getByRole("heading", { name: "Review revision 2" })).toBeVisible();
  const responses = page.getByRole("heading", { name: "Responses to your comments on revision 1" }).locator("..");
  await expect(responses.getByRole("listitem")).toHaveText([/can't be drawn.*Use a single file.*Changed:/s, /Keep it small.*Not changed:/s]);
  await page.getByRole("button", { name: "Approve" }).click();
  await completed(page);

  // The result
  expect(commitSubjects(app, folder, "main")).toEqual([...commits, "Initial commit"]);

  // Tasks
  await page.getByRole("link", { name: "Tasks", exact: true }).click();
  await expect(page.locator(".tasks li")).toHaveText([/1\. Storage.*Done/, /2\. Interface.*Done/, /3\. Finishing touches.*Done/]);
  await page.getByRole("link", { name: "Build review after task 3" }).click();
  await expect(page.locator(".history .entry")).toHaveCount(2);
  await expect(page.locator(".history")).toContainText("Correctness review of build 1");
  await page.getByRole("link", { name: "Tasks", exact: true }).click();
  await page.getByRole("link", { name: "3. Finishing touches" }).click();
  await expect(page.getByRole("heading", { name: "Cleanup" })).toHaveCount(0);
  await expect(page.getByText("Disputed:")).toBeVisible();

  // History has every exchange
  await page.getByRole("link", { name: "History" }).click();
  const history = page.locator(".history");
  for (const text of ["My family", "A thousand tasks", "Use a single file", "Keep it small", "Approved by local"]) {
    await expect(history).toContainText(text);
  }
  await expect(history).toContainText("Correctness review of build 1");
  await expect(history).toContainText("Cleanup review of build 1");
  const entries = await app.get<HistoryEntry[]>(`/projects/${id}/history`);
  await expect(history.locator(".entry")).toHaveCount(entries.length);
  const answered = { comments: 0, findings: 0 };
  for (const [i, { round, revision, iteration }] of entries.entries()) {
    const comments = revision?.comments ?? [];
    const findings = iteration?.findings ?? [];
    answered.comments += comments.filter((c) => c.response_note).length;
    answered.findings += findings.filter((f) => f.response_note).length;
    const row = history.locator(".entry").nth(i);
    const texts = [
      ...(round?.questions ?? []).flatMap((q) => [q.text, q.answer || "Left to the planner"]),
      ...comments.flatMap((c) => [c.body, response(c)]),
      ...findings.flatMap((f) => [f.title, f.body, response(f)]),
      revision?.summary,
      iteration?.implementer?.summary,
      ...(iteration?.reviewers ?? []).map((r) => r.summary),
    ];
    for (const text of texts) if (text) await expect(row).toContainText(text);
  }
  expect(answered.comments).toBe(2);
  expect(answered.findings).toBeGreaterThan(3);

  // The costs of the turns add up to the total, which is the same everywhere
  await page.getByRole("link", { name: "Turns" }).click();
  const costs = page.locator(".turns tbody tr td:last-child");
  await expect(costs).toHaveCount((await app.runs(id)).length);
  const sum = (await costs.allTextContents()).reduce((total, text) => total + Number(/^\$([\d.]+) \(simulated\)$/.exec(text)![1]), 0);
  const total = `$${sum.toFixed(2)}, simulated`;
  await page.getByText("Usage breakdown").click();
  await expect(page.getByRole("table", { name: "Totals" }).getByRole("row", { name: /^Project/ })).toContainText(total);
  await expect(page.locator(".page-head")).toContainText(total);
  await page.goto(app.url);
  await expect(page.getByRole("listitem").filter({ hasText: "Todo app" })).toContainText(total);
});

test("diagrams of every kind are drawn, and load nothing from elsewhere", async ({ page, app }) => {
  const id = await createProject(page, app, "x");
  await skipQuestions(page);
  await expect(page.getByRole("link", { name: "Open the design" })).toBeVisible();
  const { folder } = await app.get<Project>(`/projects/${id}`);
  const diagrams = [
    "flowchart LR\n  A[One] --> B[Two]",
    "sequenceDiagram\n  A->>B: Hello",
    "classDiagram\n  List --> Item",
    "stateDiagram-v2\n  [*] --> Open\n  Open --> Done",
    "erDiagram\n  LIST ||--o{ ITEM : contains",
  ];
  const received: string[] = [];
  const elsewhere = createServer((request, response) => {
    received.push(request.url!);
    response.end();
  }).listen(0, "127.0.0.1");
  await once(elsewhere, "listening");
  const address = `http://127.0.0.1:${(elsewhere.address() as AddressInfo).port}`;
  await fetch(`${address}/control`);
  const remote = `flowchart LR\n  X["<img src='${address}/a.png'>Remote"] --> Y[End]`;
  const document = [...diagrams, remote].map((d) => `\`\`\`mermaid\n${d}\n\`\`\`\n`).join("\n");
  writeFileSync(join(folder, "design/rev-001/overview.md"), `# Overview\n\n${document}`);
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    await page.goto(`${app.url}/projects/${id}/design`);
    await expect(page.locator(".diagram-area svg")).toHaveCount(diagrams.length + 1);
    await expect(page.getByText("This diagram can't be drawn.")).toHaveCount(0);
  }
  elsewhere.close();
  expect(received).toEqual(["/control"]);

  // After an update, the server no longer has the files that an open page loads when needed.
  const reload = page.getByRole("button", { name: "Reload" });
  for (const [file, count] of [["sequenceDiagram-", 1], ["mermaid.core-", diagrams.length + 1]] as const) {
    const missing = `**/assets/${file}*`;
    await page.route(missing, (route) => route.fulfill({ status: 404 }));
    await page.reload();
    await expect(reload).toHaveCount(count);
    await expect(page.locator(".diagram-area svg")).toHaveCount(diagrams.length + 1 - count);
    await expect(page.getByText("This diagram can't be drawn.")).toHaveCount(0);
    await page.unroute(missing);
    await reload.first().click();
    await expect(page.locator(".diagram-area svg")).toHaveCount(diagrams.length + 1);
  }
});

test("an existing repo gets a branch and is left alone", async ({ page, app }) => {
  const repo = join(app.dir, "theirs");
  mkdirSync(repo);
  writeFileSync(join(repo, "README.md"), "Theirs\n");
  app.git(repo, "init", "-q", "-b", "trunk");
  app.git(repo, "add", "-A");
  app.git(repo, "commit", "-q", "-m", "Theirs");
  const before = app.git(repo, "show-ref");

  const id = await createApprovedProject(page, app, "Improve it", repo);
  await completed(page);
  const p = await app.get<Project>(`/projects/${id}`);
  expect(p.source.base_branch).toBe("trunk");
  await expect(page.getByRole("region", { name: "Completed" }).getByText(p.source.work_branch)).toBeVisible();
  const details = page.getByRole("complementary", { name: "Project details" });
  await expect(details.getByText(p.source.work_branch)).toBeHidden();
  await details.getByText("Repository and agents").click();
  await expect(details.getByText(p.source.work_branch)).toBeVisible();
  expect(commitSubjects(app, p.folder, p.source.work_branch)).toEqual([...commits, "Theirs"]);
  expect(app.git(repo, "show-ref")).toBe(before);
});

test("GitHub without a token uses Git configuration and keeps the build local", async ({ page, app }) => {
  // Exercise normal delivery with simulated agents and a local stand-in for GitHub.
  await app.stop();
  const url = "https://github.com/example/todo.git";
  const repo = join(app.dir, "upstream");
  app.git(app.dir, "init", "-q", "-b", "main", repo);
  app.git(repo, "commit", "-q", "--allow-empty", "-m", "Original");
  app.git(repo, "config", "--global", `url.${repo}.insteadOf`, url);
  const before = app.git(repo, "show-ref");
  await app.start("10ms", true);

  const id = await createApprovedProject(page, app, "Improve it", url);
  await completed(page);
  const p = await app.get<Project>(`/projects/${id}`);
  expect(p.delivery.kind).toBe("local_branch");
  expect(p.source.url).toBe(url);
  expect(commitSubjects(app, p.folder, p.source.work_branch)).toEqual([...commits, "Original"]);
  expect(app.git(repo, "show-ref")).toBe(before);
});

test("a project can be paused and resumed", async ({ page, app }) => {
  const id = await createApprovedProject(page, app, "x");
  await page.getByRole("button", { name: "Pause" }).click();
  await expect(page.getByRole("heading", { name: "Paused" })).toBeVisible();
  const turns = async () => (await app.runs(id)).length;
  await expect.poll(async () => (await app.runs(id)).every((r) => r.finished_at || r.status === "interrupted")).toBe(true);
  const before = await turns();
  await page.waitForTimeout(1000);
  expect(await turns()).toBe(before);
  await page.getByRole("button", { name: "Resume" }).click();
  await completed(page);
});

test("a stopped turn continues or is discarded", async ({ page, app }) => {
  const id = await createBlockedProject(page, app);
  await app.stop();
  await app.start("1h");
  await page.reload();
  await page.getByLabel("Guidance (optional)").fill("Use port 80");
  await page.getByRole("button", { name: "Retry" }).click();
  const running = () => expect.poll(async () => (await app.runs(id))[0]).toMatchObject({ kind: "implement", status: "running" });
  const prompt = async () => (await app.get<{ prompt: string }>(`/runs/${(await app.runs(id))[0]!.id}`)).prompt;
  await running();
  await page.getByRole("button", { name: "Pause" }).click();
  const discard = page.getByRole("button", { name: "Discard unfinished work" });
  await expect(discard).toBeVisible();
  await page.getByRole("button", { name: "Resume" }).click();
  await running();
  // The session is that of the blocked turn, which didn't have these instructions.
  expect(await prompt()).toMatch(/You were interrupted, and any commands you had running were stopped\. If you have not seen the instructions for this turn, read them in `.+`\. Continue\./);

  await page.getByRole("button", { name: "Pause" }).click();
  await discard.click();
  await page.getByRole("button", { name: "Discard it" }).click();
  await expect(discard).toBeHidden();
  await expect(page.getByRole("heading", { name: "Paused" })).toBeVisible();
  await app.stop();
  await app.start();
  await page.reload();
  await page.getByRole("button", { name: "Resume" }).click();
  await completed(page);
  expect((await app.runs(id)).filter((r) => r.status === "interrupted")).toHaveLength(2);
});

test("a blocked task continues with guidance", async ({ page, app }) => {
  await createBlockedProject(page, app);
  await page.getByLabel("Guidance (optional)").fill("Use port 80");
  await page.getByRole("link", { name: "Turns" }).click();
  await expect(page.getByLabel("Guidance (optional)")).toBeHidden();
  await page.getByLabel("Filter by result").selectOption("failed");
  await expect(page.locator(".turn-row")).toHaveCount(1);
  await page.getByRole("link", { name: "View error and retry" }).click();
  await expect(page.getByLabel("Guidance (optional)")).toHaveValue("Use port 80");
  await page.getByRole("button", { name: "Retry" }).click();
  await completed(page);
  await page.getByRole("link", { name: "History" }).click();
  await expect(page.locator(".history")).toContainText("Use port 80");
});

test("work continues after the server is killed", async ({ page, app }) => {
  // The retried turn lasts until the server is killed.
  const id = await createBlockedProject(page, app);
  await app.stop();
  await app.start("1h");
  await page.reload();
  await page.getByLabel("Guidance (optional)").fill("Use port 80");
  await page.getByRole("button", { name: "Retry" }).click();
  await expect.poll(async () => (await app.runs(id))[0]).toMatchObject({ kind: "implement", status: "running" });

  await app.stop("SIGKILL");
  await expect(page.getByText(/reconnect/i)).toBeVisible();
  await app.start();
  await completed(page); // without reloading the page
  const runs = await app.runs(id);
  expect(runs.filter((r) => r.status === "interrupted").map((r) => r.kind)).toEqual(["implement"]);
  const { folder } = await app.get<Project>(`/projects/${id}`);
  expect(commitSubjects(app, folder, "main")).toEqual([...commits, "Initial commit"]);
});

test("unknown costs are not counted as nothing", async ({ page, app }) => {
  await createApprovedProject(page, app, "x [sim:no-cost]");
  await completed(page);
  await page.getByRole("link", { name: "Turns" }).click();
  await page.getByText("Usage breakdown").click();
  const total = page.getByRole("table", { name: "Totals" }).getByRole("row", { name: /^Project/ });
  await expect(total).toContainText(/at least \$[\d.]+ \(8 turns unknown\), simulated/);
  await expect(page.getByRole("table", { name: "Totals" })).not.toContainText("$0.00");
});

test("an edit made during review needs a new decision and approval freezes the text", async ({ page, app }) => {
  const id = await createProject(page, app, "x");
  await skipQuestions(page);
  await page.getByRole("link", { name: "Open the design" }).click();
  await expect(page.locator(".diagram-area svg").first()).toBeVisible();
  const { folder } = await app.get<Project>(`/projects/${id}`);
  const file = join(folder, "design/rev-001/overview.md");
  writeFileSync(file, "# Revised text");
  const approve = page.getByRole("button", { name: "Approve", exact: true });
  await approve.click();
  await expect(page.getByRole("heading", { name: "Revised text" })).toBeVisible();
  await expect(approve).toBeDisabled();
  await page.getByRole("button", { name: "I’ve reviewed the changes" }).click();
  await approve.click();
  await expect(approve).toHaveCount(0);
  writeFileSync(file, "# Later edit");
  await completed(page);
  expect(readFileSync(join(folder, "design/approved-001/overview.md"), "utf8")).toBe("# Revised text");
  await page.reload();
  await expect(page.getByRole("heading", { name: "Revised text" })).toBeVisible();
});

test("continue an existing repo on the same branch across a restart", async ({ page, app }) => {
  test.setTimeout(180_000);
  const repo = join(app.dir, "original");
  mkdirSync(repo);
  app.git(repo, "init", "-q", "-b", "trunk");
  app.git(repo, "commit", "-q", "--allow-empty", "-m", "Start");
  const original = app.git(repo, "show-ref");
  const id = await createApprovedProject(page, app, "Add a todo list", repo);
  await completed(page);
  const path = `/projects/${id}`;
  const first = await app.get<Project>(path);
  const checkout = join(first.folder, "repo");
  const end = app.git(checkout, "rev-parse", "HEAD");
  await page.getByRole("button", { name: "Start new work" }).click();
  await page.getByLabel("What should change next?").fill("Add email reminders");
  await page.getByRole("button", { name: "Start build" }).click();
  await skipQuestions(page);
  await expect(page.getByRole("heading", { name: "Review revision 2" })).toBeVisible();
  expect(app.git(checkout, "rev-parse", "HEAD")).toBe(end);
  await app.stop();
  await app.start();
  await page.goto(app.url + path);
  await expect(page.getByText("Add email reminders", { exact: true })).toBeVisible();
  await page.getByRole("link", { name: "Open the design" }).click();
  await page.getByRole("button", { name: "Approve" }).click();
  await completed(page);
  const second = await app.get<Project>(path);
  expect(second.folder).toBe(first.folder);
  expect(second.builds).toHaveLength(2);
  expect(second.build_reviews.map(r => [r.build, r.after_task])).toEqual([[1, 3], [2, 6]]);
  expect(second.builds[0]).toEqual(first.builds[0]);
  expect(second.builds[1]?.start_sha).toBe(end);
  expect(second.builds[1]?.end_sha).toBe(app.git(checkout, "rev-parse", "HEAD"));
  expect(app.git(checkout, "branch", "--show-current")).toBe(first.source.work_branch);
  expect(app.git(checkout, "rev-list", "--count", `${end}..HEAD`)).toBe("4");
  expect(app.git(repo, "show-ref")).toBe(original);
  await page.getByRole("link", { name: "Overview", exact: true }).first().click();
  await page.getByText(/^Build 1 ·/).click();
  await expect(page.getByText("Add a todo list", { exact: true })).toBeVisible();
  await page.getByRole("link", { name: "Tasks 1–3" }).click();
  await expect(page.getByRole("link", { name: "1. Storage" })).toBeVisible();
  await expect(page.getByRole("link", { name: "4. Storage" })).toBeVisible();
});

test("a delegated build is repaired, changed and accepted", async ({ page, app }) => {
  test.setTimeout(150_000);
  const id = await createProject(page, app, "Save items [sim:one-task] [sim:fail-once]", undefined, true);
  const accept = page.getByRole("button", { name: "Accept build" });
  await expect(accept).toBeVisible({ timeout: 75_000 });
  const waiting = await app.get<Project>("/projects/" + id);
  expect(waiting.revisions[0]?.decision).toBe("approved");
  expect(waiting.tasks.map((t) => t.title)).toEqual(["Storage", "Address the final check"]);
  expect(waiting.accepted).toBe(0);
  await page.getByLabel("Feedback or guidance").fill("Check persistence after reload");
  await expect(accept).toBeDisabled();
  await page.getByRole("button", { name: "Request changes" }).click();
  await expect(page.getByText("Revision 1 · Check persistence after reload").first()).toBeVisible();
  await accept.click({ timeout: 60_000 });
  await completed(page);
  const project = await app.get<Project>("/projects/" + id);
  expect(project.tasks).toHaveLength(3);
  expect(project.builds[0]?.end_sha).toBe(app.git(join(project.folder, "repo"), "rev-parse", "HEAD"));
  expect((await app.runs(id)).filter((r) => r.kind === "evaluate")).toHaveLength(3);
});

test("a first build that fails can be rejected and started over", async ({ page, app }) => {
  test.setTimeout(180_000);
  const id = await createApprovedProject(page, app, "First idea [sim:one-task] [sim:reject]");
  await expect(page.getByRole("button", { name: "Accept with known defects" })).toBeVisible({ timeout: 90_000 });
  await page.getByRole("button", { name: "Reject build" }).click();
  await page.getByRole("button", { name: "Reject it" }).click();
  await expect(page.locator(".project-title").getByText("Nothing built yet")).toBeVisible();
  await expect(page.getByLabel("Agents suggest it")).toHaveCount(0);
  await page.getByLabel("What should be built?").fill("Second idea [sim:one-task]");
  await page.getByRole("button", { name: "Start build" }).click();
  await skipQuestions(page);
  await page.getByRole("button", { name: "Approve" }).click();
  await completed(page);
  const project = await app.get<Project>("/projects/" + id);
  expect(project.accepted).toBe(2);
  expect(commitSubjects(app, project.folder, "main")).toHaveLength(3);
});
