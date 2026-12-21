import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import type { Page } from "@playwright/test";
import type { Project } from "../src/api/types";
import { type App, completed, expect, test } from "./app";

async function importProject(page: Page, app: App, mission: string) {
  const repo = join(app.dir, "source");
  mkdirSync(repo);
  app.git(repo, "init", "-q", "-b", "main");
  writeFileSync(join(repo, "README.md"), "Main branch");
  app.git(repo, "add", "-A");
  app.git(repo, "commit", "-qm", "Main");
  app.git(repo, "checkout", "-qb", "release");
  writeFileSync(join(repo, "README.md"), "Release branch");
  app.git(repo, "commit", "-qam", "Release");
  app.git(repo, "checkout", "-q", "main");
  const base = app.git(repo, "rev-parse", "release");
  const refs = app.git(repo, "show-ref");
  await page.goto(app.url);
  await page.getByRole("link", {name: "New project"}).click();
  await page.getByLabel("Name", {exact: true}).fill("Imported");
  await page.getByLabel("Existing git repo").check();
  await page.getByLabel("Address").fill(repo);
  await page.getByLabel("Base branch (optional)").fill("release");
  await page.getByLabel("Improve existing project").check();
  await page.getByLabel("Mission", {exact: true}).fill(mission);
  await page.getByLabel("Allowed scope").fill("Input only");
  await page.getByRole("button", {name: "Create project"}).click();
  await expect(page.getByRole("heading", {level: 1, name: "Imported"})).toBeVisible();
  const id = new URL(page.url()).pathname.split("/")[2]!;
  return {repo, base, refs, get: () => app.get<Project>(`/projects/${id}`)};
}

test("assesses an imported branch before creating the first design", async ({ page, app }) => {
  const {repo, base, refs, get} = await importProject(page, app, "Simplify input");
  await expect(page.getByRole("heading", {name: "Choose an improvement"})).toBeVisible();
  await expect(page.getByRole("button", { name: "Stop after cycle" })).toHaveCount(0);
  const start = await get();
  expect(start.builds).toEqual([]);
  expect(start.revisions).toEqual([]);
  expect(start.improvement?.cycles[0]?.base).toBe(base);
  await page.getByText("Extend deadline", {exact: true}).click();
  await expect(page.getByLabel("Extra time", {exact: true})).toHaveValue("24");
  await expect(page.getByText(/New deadline ·/)).toBeVisible();
  await page.getByRole("button", {name: "Apply extension"}).click();
  await expect(page.getByText(/New deadline ·/)).toBeHidden();
  const extended = await get();
  expect(Date.parse(extended.improvement!.deadline!) - Date.parse(start.improvement!.deadline!)).toBe(86_400_000);
  await page.getByRole("button", {name:"Build this improvement"}).click();
  await expect(page.getByRole("heading", {name:"Review revision 1"})).toBeVisible();
  await page.getByRole("button", {name:"Approve"}).click();
  await expect(page.getByRole("button", {name:"Accept improvement"})).toBeVisible({timeout:60000});
  expect(app.git(join(start.folder, "repo"), "rev-parse", "HEAD")).toBe(base);
  await page.getByRole("button", {name:"Accept improvement"}).click();
  await completed(page);
  const done = await get();
  expect(done.accepted).toBe(1);
  expect(done.builds).toHaveLength(1);
  expect(done.builds[0]?.start_sha).toBe(base);
  expect(app.git(repo, "show-ref")).toBe(refs);
});

test("a no-op import can start a manual first build", async ({page,app}) => {
  const {get,base} = await importProject(page,app,"Inspect [sim:no-op]");
  await completed(page);
  await page.reload();
  await expect(page.getByText(/Imported baseline/)).toBeVisible();
  await page.getByRole("button",{name:"Continue building"}).click();
  await page.getByLabel("What should change next?").fill("Add search");
  await page.getByRole("button",{name:"Start next build"}).click();
  await expect(page.getByRole("heading",{name:"3 questions for you"})).toBeVisible();
  expect((await get()).builds).toMatchObject([{number:1,start_sha:base,brief:"Add search"}]);
});
