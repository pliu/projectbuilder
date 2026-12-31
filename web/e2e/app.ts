import { test as base, expect, type Page, type Request } from "@playwright/test";
import { execFileSync, spawn, type ChildProcess } from "node:child_process";
import { once } from "node:events";
import { accessSync, constants, mkdtempSync, realpathSync, rmSync } from "node:fs";
import { createServer, type AddressInfo } from "node:net";
import { tmpdir } from "node:os";
import { isAbsolute, join, resolve } from "node:path";
import { createInterface } from "node:readline";
import type { Run } from "../src/api/types";

const binary = resolve(import.meta.dirname, "../../bin/projectbuilder");

// As in internal/testgit, resolve Apple's Git launcher once per test worker.
function testPath() {
  const path = process.env["PATH"];
  if (process.platform !== "darwin" || !path || process.env["GIT_EXEC_PATH"]) return path;
  try {
    if (execFileSync("/usr/bin/which", ["git"], { encoding: "utf8" }).trim() !== "/usr/bin/git") return path;
    const dir = execFileSync("/usr/bin/git", ["--exec-path"], { encoding: "utf8" }).trim();
    if (!isAbsolute(dir)) return path;
    accessSync(join(dir, "git"), constants.X_OK);
    return `${dir}:${path}`;
  } catch {
    return path;
  }
}
const testGitPath = testPath();

/** A server of its own for each test, with nothing of the user's. */
export class App {
  readonly dir = realpathSync(mkdtempSync(join(tmpdir(), "projectbuilder-e2e-")));
  private port = 0;
  private process?: ChildProcess;
  private output = "";

  private env = { PATH: testGitPath, HOME: this.dir, GIT_CONFIG_NOSYSTEM: "1" };

  get url() {
    return this.port ? `http://127.0.0.1:${this.port}` : "";
  }

  /** Starts the server, with the time that each turn takes. */
  async start(delay = "150ms", allowSimulatedDelivery = false) {
    this.port ||= await freePort();
    const env = {
      ...this.env, PORT: String(this.port), DATA_DIR: join(this.dir, "data"),
      ENABLE_SIMULATED_AGENT: "true", SIMULATED_DELAY: delay, ALLOW_SIMULATED_DELIVERY: String(allowSimulatedDelivery),
      DEFAULT_PLANNER: "simulated", DEFAULT_IMPLEMENTER: "simulated", DEFAULT_REVIEWER: "simulated",
    };
    const child = spawn(binary, { env, stdio: ["ignore", "ignore", "pipe"] });
    this.process = child;
    await new Promise<void>((started, failed) => {
      child.once("error", failed);
      child.once("exit", (code) => failed(new Error(`the server ended with ${code}:\n${this.output}`)));
      createInterface({ input: child.stderr }).on("line", (line) => {
        this.output += line + "\n";
        if (line.includes("listening on")) started();
      });
    });
  }

  /** Ends the server. */
  async stop(signal: NodeJS.Signals = "SIGTERM") {
    const child = this.process;
    if (!child || child.exitCode !== null || child.signalCode !== null) return;
    const ended = once(child, "exit");
    child.kill(signal);
    await ended;
  }

  remove() {
    rmSync(this.dir, { recursive: true, force: true, maxRetries: 5 });
  }

  git(dir: string, ...args: string[]): string {
    const identity = ["-c", "user.name=T", "-c", "user.email=t@example.com"];
    return execFileSync("git", [...identity, ...args], { cwd: dir, env: this.env, encoding: "utf8" }).trim();
  }

  /** Reads from the API what a page doesn't show in one place. */
  async get<T>(path: string): Promise<T> {
    const response = await fetch(`${this.url}/api${path}`, { redirect: "error" });
    if (!response.ok) throw new Error(`${path}: ${response.status}`);
    return (await response.json()) as T;
  }

  /** A project's turns, newest first. */
  runs(id: string) {
    return this.get<Run[]>(`/projects/${id}/runs`);
  }
}

async function freePort(): Promise<number> {
  const server = createServer().listen(0, "127.0.0.1");
  await once(server, "listening");
  const { port } = server.address() as AddressInfo;
  server.close();
  await once(server, "close");
  return port;
}

export const test = base.extend<{ app: App }>({
  app: async ({ context }, use) => {
    const app = new App();
    const problems: string[] = [];
    context.on("weberror", (e) => problems.push(String(e.error())));
    const check = (r: Request) => {
      const local = r.url().startsWith(app.url) || /^(data|blob):/.test(r.url());
      // The page's content security policy stops a request before it is sent.
      if (!local && r.failure()?.errorText !== "csp") problems.push(`request to ${r.url()}`);
    };
    context.on("requestfinished", check);
    context.on("requestfailed", check);
    try {
      await app.start();
      await use(app);
      expect(problems).toEqual([]);
    } finally {
      await app.stop();
      app.remove();
    }
  },
});

/** Fills in the form for a new project and returns the project's id. */
export async function createProject(page: Page, app: App, brief: string, repo?: string, delegated = false): Promise<string> {
  await page.goto(app.url);
  await page.getByRole("link", { name: "New project" }).click();
  await page.getByLabel("Name", { exact: true }).fill("Todo app");
  await page.getByLabel("What should be built?").fill(brief);
  if (repo) {
    await page.getByLabel("Existing git repo").check();
    await page.getByLabel("Address").fill(repo);
  }
  if (delegated) await page.getByLabel("The result (delegated)").check();
  await page.getByRole("button", { name: "Create project" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Todo app" })).toBeVisible();
  return new URL(page.url()).pathname.split("/")[2]!;
}

/** Leaves every question to the planner. */
export async function skipQuestions(page: Page) {
  await expect(page.getByRole("heading", { name: "3 questions for you" })).toBeVisible();
  await page.getByRole("button", { name: "Send answers" }).click();
  await expect(page.getByRole("heading", { name: "1 question for you" })).toBeVisible();
  await page.getByRole("button", { name: "Send answers" }).click();
}

/** Creates a project and approves its first design. */
export async function createApprovedProject(page: Page, app: App, brief: string, repo?: string): Promise<string> {
  const id = await createProject(page, app, brief, repo);
  await skipQuestions(page);
  await page.getByRole("link", { name: "Open the design" }).click();
  await page.getByRole("button", { name: "Approve" }).click();
  await page.getByRole("navigation", { name: "Project", exact: true }).getByRole("link", { name: "Overview" }).click();
  return id;
}

/** Creates a project whose first implementer turn is blocked until a retry. */
export async function createBlockedProject(page: Page, app: App): Promise<string> {
  const id = await createApprovedProject(page, app, "x [sim:blocked]");
  await expect(page.getByRole("heading", { name: "Stopped by a problem" })).toBeVisible();
  return id;
}

export const completed = (page: Page) =>
  expect(page.locator(".project-title").getByText("Completed", { exact: true })).toBeVisible({ timeout: 60_000 });

export { expect };
