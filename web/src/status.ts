import { maxIterations, type Batch, type Phase, type Project, type ProjectSummary, type Run, type RunState, type Stage, type Task } from "./api/types";
import { count, formatTime } from "./format";

export interface Status {
  /** Decides the order in the list and the look. */
  kind: "needs-you" | "active" | "paused" | "finished";
  text: string;
}

type Holdable = Pick<Run, "agent" | "status" | "not_before">;

interface State {
  phase: Phase;
  run_state: RunState;
  current_run: Holdable | null;
  has_issues: boolean;
  blank: boolean;
}

/** A turn that waits for a usage limit to reset. */
export function isHeld<R extends Holdable>(run: R | null): run is R & { not_before: string } {
  return run?.status === "queued" && run.not_before !== null;
}

export function status(p: State): Status {
  switch (p.run_state) {
    case "waiting":
      return { kind: "needs-you", text: p.phase === "planning" ? "Needs your answers" : "Needs your review" };
    case "failed":
      return { kind: "needs-you", text: "Needs attention" };
    case "active":
      if (isHeld(p.current_run)) {
        return { kind: "active", text: `Waiting for ${p.current_run.agent} until ${formatTime(p.current_run.not_before)}` };
      }
      return { kind: "active", text: "Working" };
    case "paused":
      return { kind: "paused", text: "Paused" };
    case "finished":
      if (p.phase === "cancelled") return { kind: "finished", text: "Cancelled" };
      if (p.blank) return { kind: "finished", text: "Nothing built yet" };
      return { kind: "finished", text: p.has_issues ? "Completed with open issues" : "Completed" };
  }
}

/** The last work of a project, which always has some. */
export const currentBatch = (p: Pick<Project, "work">): Batch => p.work.batches.at(-1)!;

/** What a piece of work is called. Only agents' proposals come in numbered batches. */
export function workName(b: Batch): string {
  if (b.settings.discover) return `Batch ${b.number}`;
  return b.build ? `Build ${b.build}` : "Next build";
}

export const tasksOfBuild = (p: Project, build: number) => p.tasks.filter((task) => task.build === build);

const order: Status["kind"][] = ["needs-you", "active", "paused", "finished"];

/** Puts the projects that need the user first and otherwise keeps the order. */
export function byUrgency(projects: ProjectSummary[]): { project: ProjectSummary; status: Status }[] {
  return projects
    .map((project) => ({ project, status: status(project) }))
    .sort((a, b) => order.indexOf(a.status.kind) - order.indexOf(b.status.kind));
}

/** A task's response to its last review comes after the last iteration. */
export function iterationName(stage: Stage, iteration: number): string {
  return iteration > maxIterations[stage] ? "final fixes" : `iteration ${iteration}`;
}

export function reviewIteration(stage: Stage, iteration: number, build = false): string {
  if (!build && iteration > maxIterations[stage]) return iterationName(stage, iteration);
  return `${build ? "round" : "iteration"} ${iteration} of ${maxIterations[stage]}`;
}

/** Says where a task is or ended, such as "In review: correctness, iteration 2 of 3". */
export function taskStatus(t: Task): string {
  const where = `${t.stage}, ${reviewIteration(t.stage, t.iteration, t.after_task > 0)}`;
  switch (t.status) {
    case "pending":
      return "Not started";
    case "implementing":
      if (t.after_task) return `Addressing findings: ${where}`;
      return `In progress: ${where}`;
    case "reviewing":
      return `In review: ${where}`;
    case "finalizing":
      return `Finishing: ${where}`;
    case "done":
      return `Done: ${where}${t.open_cleanups > 0 ? `, ${count(t.open_cleanups, "optional suggestion")} open` : ""}`;
    case "done_with_issues":
      return `Done with ${count(t.defects.length, "open defect")}: ${where}`;
  }
}

export const phases: { phase: Phase; name: string }[] = [
  { phase: "setup", name: "Setup" },
  { phase: "planning", name: "Planning" },
  { phase: "approval", name: "Approval" },
  { phase: "breakdown", name: "Breakdown" },
  { phase: "implementation", name: "Implementation" },
];

/** The name of a phase, which a finished project doesn't have. */
export const phaseName = (phase: Phase) => phases.find((p) => p.phase === phase)?.name;
