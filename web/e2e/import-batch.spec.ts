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
  await page.getByLabel("Agents suggest it").check();
  await page.getByLabel("Improvement direction", {exact: true}).fill(mission);
  await page.getByLabel("Allowed scope").fill("Input only");
  await page.getByRole("button", {name: "Create project"}).click();
  await expect(page.getByRole("heading", {level: 1, name: "Imported"})).toBeVisible();
  const id = new URL(page.url()).pathname.split("/")[2]!;
  return {repo, base, refs, get: () => app.get<Project>(`/projects/${id}`)};
}

test("assesses an imported branch before creating the first design", async ({ page, app }) => {
  const {repo, base, refs, get} = await importProject(page, app, "Simplify input");
  await expect(page.getByRole("heading", {name: "Choose improvements"})).toBeVisible();

  const start = await get();
  expect(start.builds).toEqual([]);
  expect(start.revisions).toEqual([]);
  expect(start.work.batches[0]?.base).toBe(base);
  await page.getByRole("checkbox",{name:"Simplify workflow 1"}).check();
  await page.getByRole("button",{name:"Start batch"}).click();
  await expect(page.getByRole("heading", {name:"Review revision 1"})).toBeVisible();
  await page.getByRole("button", {name:"Approve"}).click();
  await page.getByRole("button",{name:"End assessment"}).click({timeout:60000});
  await completed(page);
  const done = await get();
  expect(done.accepted).toBe(1);
  expect(done.builds).toHaveLength(1);
  expect(done.work.batches[0]?.base).toBe(base);
  expect(app.git(repo, "show-ref")).toBe(refs);
});

test("an import without suggestions can start with the owner's own build", async ({page,app}) => {
  const {get,base} = await importProject(page,app,"Inspect [sim:no-op]");
  await completed(page);
  await page.reload();
  await expect(page.getByText(/Imported baseline/)).toBeVisible();
  await page.getByRole("button",{name:"Start new work"}).click();
  await page.getByLabel("I describe it").check();
  await page.getByLabel("What should change next?").fill("Add search");
  await page.getByRole("button",{name:"Start build"}).click();
  await expect(page.getByRole("heading",{name:"3 questions for you"})).toBeVisible();
  const p = await get();
  expect(p.builds).toMatchObject([{number:1,brief:"Add search"}]);
  expect(p.work.batches.at(-1)?.base).toBe(base);
});
