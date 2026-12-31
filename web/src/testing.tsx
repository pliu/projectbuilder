import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { vi } from "vitest";
import type { Batch, Comment, Finding, LiveEvent, Meta, Project, ProjectSummary, Revision, Run, Task, Usage, Work, WorkSettings } from "./api/types";
import { App } from "./App";

interface Request {
  method: string;
  path: string;
  body: unknown;
}

type Handler = (request: Request) => unknown;

/** What a handler returns to answer with an error. */
export class Failure {
  constructor(
    readonly status: number,
    readonly message: string,
    readonly fields: Record<string, string> = {},
  ) {}
}

/** Replaces the server. Handlers are named like "GET /projects" and can be changed. */
export function fakeServer(handlers: Record<string, Handler>) {
  const requests: Request[] = [];
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    const request = {
      method: init?.method ?? "GET",
      path: url.replace(/^\/api/, ""),
      body: init?.body ? JSON.parse(init.body as string) : undefined,
    };
    requests.push(request);
    const handler = handlers[`${request.method} ${request.path}`];
    const aborted = new Promise<never>((_, reject) =>
      init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError"))),
    );
    const answer = handler
      ? await Promise.race([handler(request), aborted])
      : new Failure(404, "There is nothing at this address.");
    if (answer instanceof Failure) {
      const { status, message, fields } = answer;
      return new Response(JSON.stringify({ error: { code: "", message, fields } }), { status });
    }
    if (answer instanceof Response) return answer;
    return new Response(typeof answer === "string" ? answer : JSON.stringify(answer));
  });
  return { handlers, requests };
}

/** Replaces the server with one that has a project, p1. */
export function fakeProject(first: Partial<Project>, handlers: Record<string, Handler> = {}) {
  let current = project(first);
  const server = fakeServer({ "GET /projects/p1": () => current, ...handlers });
  return {
    handlers: server.handlers,
    sent: () => server.requests.filter((r) => r.method !== "GET").map((r) => [r.path, r.body]),
    /** Says what the project is after an action. */
    after: (action: string, next: Partial<Project> | Failure) => {
      server.handlers[`POST /projects/p1/${action}`] = () => (next instanceof Failure ? next : (current = project(next)));
    },
    /** Changes the project as the engine or another tab would. */
    change: (next: Partial<Project>) => {
      current = project(next);
      FakeEventSource.latest.send({ project_id: "p1", type: "run_changed" });
    },
  };
}

/** An answer that a handler returns before the test knows it. */
export function later() {
  let resolve: (value: unknown) => void;
  const promise = new Promise((r) => (resolve = r));
  return { promise, answer: (value: unknown) => act(async () => resolve(value)) };
}

/** The connection for live updates, controlled by the test. */
export class FakeEventSource {
  static readonly CLOSED = 2;
  static latest: FakeEventSource;
  readyState = 0;
  onopen?: () => void;
  onmessage?: (message: { data: string }) => void;
  onerror?: () => void;

  constructor() {
    FakeEventSource.latest = this;
  }

  close() {
    this.readyState = FakeEventSource.CLOSED;
  }

  open() {
    act(() => this.onopen?.());
  }

  send(event: LiveEvent) {
    act(() => this.onmessage?.({ data: JSON.stringify(event) }));
  }

  fail(readyState = 0) {
    this.readyState = readyState;
    act(() => this.onerror?.());
  }
}

/** Starts with the light theme, and returns a function that changes it. */
export function fakeTheme() {
  const query = Object.assign(new EventTarget(), { matches: false });
  vi.stubGlobal("matchMedia", () => query);
  return (theme: "light" | "dark") =>
    act(() => {
      query.matches = theme === "dark";
      query.dispatchEvent(new Event("change"));
    });
}

export function renderApp(path: string) {
  vi.stubGlobal("EventSource", FakeEventSource);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

export const usage = (change: Partial<Usage> = {}): Usage => ({
  turns: 2,
  duration_ms: 192_000,
  cost_usd: 1.84,
  unknown_duration: 0,
  unknown_cost: 0,
  simulated: false,
  estimated: false,
  ...change,
});

export const noUsage = usage({ turns: 0, duration_ms: 0, cost_usd: 0 });

export const run = (change: Partial<Run> = {}): Run => ({
  batch: 0, build: 1,
  id: "run",
  kind: "plan",
  agent: "claude",
  status: "running",
  task: 0,
  stage: "",
  iteration: 0,
  not_before: null,
  summary: "",
  error: "",
  started_at: "2026-12-03T10:00:00Z",
  finished_at: null,
  duration_ms: null,
  model: "",
  input_tokens: null,
  cached_input_tokens: null,
  cache_write_tokens: null,
  output_tokens: null,
  cost_usd: null,
  cost_source: "",
  ...change,
});

export const revision = (change: Partial<Revision> = {}): Revision => ({
  number: 1,
  summary: "A small design",
  hashes: ["hash-one", "hash-two"],
  documents: [
    { path: "overview.md", title: "Overview page" },
    { path: "modules/a b.md", title: "Storage" },
  ],
  comments: [],
  created_at: "2026-12-03T10:00:00Z",
  decision: "pending",
  decided_at: null,
  decided_by: "",
  ...change,
});

export const task = (change: Partial<Task> = {}): Task => ({
  after_task: 0,
  number: 1,
  title: "Storage",
  status: "pending",
  stage: "correctness",
  iteration: 0,
  build: 1,
  defects: [],
  open_cleanups: 0,
  commit: "",
  usage: noUsage,
  ...change,
});

export const comment = (change: Partial<Comment>): Comment => ({
  id: String(change.body),
  document: "",
  body: "",
  response_action: "",
  response_note: "",
  response_revision: 0,
  ...change,
});

export const finding = (change: Partial<Finding>): Finding => ({
  id: String(change.title),
  kind: "defect",
  title: "",
  body: "",
  file: "",
  line: 0,
  response_action: "",
  response_note: "",
  ...change,
});

const common = () => ({
  id: "p1",
  name: "Todo app",
  phase: "planning" as const,
  run_state: "active" as const,
  current_run: null,
  current_runs: [],
  usage: usage(),
  updated_at: "2026-12-03T10:00:00Z",
});

export const summary = (change: Partial<ProjectSummary> = {}): ProjectSummary => ({
  ...common(),
  tasks_total: 0,
  tasks_finished: 0,
  has_issues: false,
  blank: false,
  ...change,
});

const simulated = { planner: "simulated", implementer: "simulated", reviewer: "simulated" };

export const settings = (change: Partial<WorkSettings> = {}): WorkSettings =>
  ({ discover: false, mission: "A todo list", scope: "", delegated: false, check: "", ...change });

export const batch = (change: Partial<Batch> = {}): Batch => ({
  session: "s", number: 0, settings: settings(), base: "abc", build: 1, candidate: "", critique: "", proposals: [], before: null, after: null,
  diff: "", verdict: "", evaluation: "", evidence: [], verify: "", feedback: [], items: [], decision: "", reason: "", ...change,
});

const noWork: Work = { operation: "", stage: "setup", batches: [], unpublished: [] };

export const project = (change: Partial<Project> = {}): Project => ({
  work: noWork, allowed_operations: [], spent: 0, unknown: false, accepted: 1, version: 1,
  ...common(),
  error: "",
  builds: [],
  stopping: false,
  tasks_total: change.tasks?.length ?? 0,
  tasks_finished: change.tasks?.filter((t) => t.status.startsWith("done")).length ?? 0,
  has_issues: change.build_reviews?.some((t) => t.status === "done_with_issues") ?? false,
  blank: false,
  notes: "",
  folder: "/home/me/projectbuilder/projects/todo-app-1",
  source: { kind: "new", url: "", base_branch: "", work_branch: "main" },
  agents: simulated,
  build_reviewers: ["simulated"],
  allowed_actions: ["pause", "cancel"],
  rounds: [],
  revisions: [],
  tasks: [],
  build_reviews: [],
  usage_by_role: {},
  usage_by_agent: {},
  delivery: { kind: "none", pr_url: "", pr_title: "", pr_body: "" },
  ...change,
});

export const meta = (change: Partial<Meta> = {}): Meta => ({
  agents: [
    { name: "claude", test_only: false, available: true },
    { name: "codex", test_only: false, available: false },
    { name: "simulated", test_only: true, available: true },
  ],
  defaults: simulated,
  build_reviewers: ["claude", "codex", "agy"],
  has_github_token: false,
  ...change,
});
