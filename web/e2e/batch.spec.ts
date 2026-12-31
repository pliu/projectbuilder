import { join } from "node:path";
import type { Project } from "../src/api/types";
import { completed, createApprovedProject, expect, test } from "./app";

for (const mode of ["delegated", "assisted"]) {
  test(`${mode} batch respects order and acceptance authority`, async ({ page, app }) => {
    test.setTimeout(180000);
    const id = await createApprovedProject(page, app, "Tasks");
    await completed(page);
    const snapshot = () => app.get<Project>(`/projects/${id}`);
    const initial = await snapshot();
    const head = () => app.git(join(initial.folder, "repo"), "rev-parse", "HEAD");
    await page.getByRole("button", { name: "Start new work" }).click();
    await page.getByLabel("Agents suggest it").check();
    await page.getByLabel("Improvement direction").fill("Simplify entry [sim:backlog]");
    await expect(page.getByLabel("Allowed scope")).not.toHaveAttribute("required");
    await page.getByLabel(mode === "delegated" ? "The result (delegated)" : "The design (assisted)").check();
    await page.getByRole("button", { name: "Inspect the project" }).click();
    await page.getByRole("checkbox", {name:"Simplify workflow 1"}).check();
    await page.getByRole("checkbox", {name:"Improve keyboard navigation"}).check();
    await page.getByRole("button",{name:"Move Improve keyboard navigation up"}).click();
    await page.getByLabel("Brief for Improve keyboard navigation").fill("Focus on shortcuts");
    await page.getByRole("button", {name:"Start batch"}).click();
    if (mode === "assisted") {
      await page.getByRole("button", {name:"Approve",exact:true}).click();
    } else {
      const accept = page.getByRole("button", {name:"Accept batch"});
      await expect(accept).toBeVisible({timeout:90000});
      expect(head()).toBe(initial.builds[0]!.end_sha);
      await page.getByLabel("Feedback on Simplify workflow 1").fill("Improve contrast");
      await expect(accept).toBeDisabled();
      await expect(page.getByRole("button", { name: "Rerun the final check" })).toBeDisabled();
      await page.getByRole("button", {name:"Request changes",exact:true}).click();
      await expect(page.getByText(/Revision 1 · Item 2/).first()).toBeVisible({timeout:60000});
      await accept.click({timeout:60000});
    }
    await expect(page.getByRole("button",{name:"End assessment"})).toBeVisible({timeout:90000});
    const p = await snapshot();
    const [, first, next] = p.work.batches;
    expect(first!.items[0]!.brief).toBe("Focus on shortcuts");
    expect(first!.decision).toBe("accepted");
    expect(next!.base).toBe(first!.candidate);
    expect(head()).toBe(first!.candidate);
    expect(p.accepted).toBe(2);
    await page.getByRole("button",{name:"End assessment"}).click();
    await completed(page);
  });
}
