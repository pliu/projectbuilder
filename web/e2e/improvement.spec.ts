import { join } from "node:path";
import type { Project } from "../src/api/types";
import { completed, createApprovedProject, expect, test } from "./app";

test("assisted improvement keeps the baseline until accepted", async ({ page, app }) => {
  test.setTimeout(180000);
  const id = await createApprovedProject(page, app, "Tasks");
  await completed(page);
  const initial = await app.get<Project>(`/projects/${id}`);
  const head = () => app.git(join(initial.folder, "repo"), "rev-parse", "HEAD");
  await page.getByRole("button", { name: "Improve this project" }).click();
  await page.getByLabel("Mission", { exact: true }).fill("Simplify entry");
  await page.getByLabel("Allowed scope").fill("Input");
  await page.getByLabel("Max cycles").fill("3");
  await page.getByLabel("Time limit").selectOption("none");
  await page.getByLabel("Verification command").fill("git rev-parse HEAD");
  await page.getByRole("button", { name: "Assess project" }).click();
  // Wait for a stable version before sending an owner command. Ranking
  // can otherwise commit between rendering the form and submitting it.
  await expect(page.getByRole("heading", { name: "Choose an improvement" })).toBeVisible();
  await expect(page.getByText(/No time limit/)).toBeVisible();
  expect((await app.get<Project>(`/projects/${id}`)).improvement?.deadline).toBeNull();
  await page.getByText("Steer the next cycle").click();
  await page.getByLabel("Next mission").fill("Improve reliability");
  await page.getByRole("button", { name: "Save mission" }).click();
  await expect(page.getByText("Next mission · Improve reliability")).toBeVisible();
  await page.getByRole("button", { name: "Stop after cycle" }).click();
  await expect(page.getByText("Stopping after this cycle")).toBeVisible();
  await expect(page.getByText("Steer the next cycle")).toHaveCount(0);
  await expect(page.getByText("Next mission · Improve reliability")).toHaveCount(0);
  await page.getByRole("button", { name: "Build this improvement" }).click();
  await page.getByRole("button", { name: "Approve" }).click();
  await expect(page.getByRole("heading", { name: "Compare the results" })).toBeVisible({ timeout: 60000 });
  expect(head()).toBe(initial.builds[0]!.end_sha);
  await page.reload();
  await page.getByRole("button", { name: "Accept improvement" }).click();
  await completed(page);
  expect(head()).not.toBe(initial.builds[0]!.end_sha);
  await expect(page.getByText(/Stopped after this cycle/)).toBeVisible();
});

test("automatic rejection preserves the last accepted build for continuation", async ({ page, app }) => {
  test.setTimeout(180000);
  const id = await createApprovedProject(page, app, "Tasks");
  await completed(page);
  await page.getByRole("button", { name: "Improve this project" }).click();
  await page.getByLabel("Mission", { exact: true }).fill("Simplify [sim:reject-second]");
  await page.getByLabel("Allowed scope").fill("Input");
  await page.getByLabel("Max cycles").fill("2");
  await page.getByLabel("Verification command").fill("git rev-parse HEAD");
  await page.getByLabel("Delegate proposal").check();
  await page.getByRole("button", { name: "Assess project" }).click();
  await expect(page.getByText(/Cycle limit reached/)).toBeVisible({ timeout: 110_000 });
  const p = await app.get<Project>(`/projects/${id}`);
  expect(p.improvement?.cycles.map(c => c.decision)).toEqual(["accepted", "rejected"]);
  expect(p.accepted).toBe(2);
  const [initial, accepted] = p.builds;
  expect(p.improvement?.cycles.map(c => c.base)).toEqual([initial!.end_sha, accepted!.end_sha]);
  expect(p.improvement?.cycles[0]?.candidate).toBe(accepted!.end_sha);
  expect(app.git(join(p.folder, "repo"), "rev-parse", "HEAD")).toBe(accepted!.end_sha);
  await page.getByRole("button", { name: "Continue building" }).click();
  await page.getByLabel("What should change next?").fill("Add filters");
  await page.getByRole("button", { name: "Start next build" }).click();
  await expect(page.getByText("Build 4", { exact: true })).toBeVisible();
  expect((await app.get<Project>(`/projects/${id}`)).builds[3]?.start_sha).toBe(accepted!.end_sha);
});
