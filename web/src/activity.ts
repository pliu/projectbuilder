import type { Project, Run } from "./api/types";
import { isHeld, iterationName, reviewIteration } from "./status";

/** Discovered work has a batch before it has a build. The owner's own work is named by its build. */
export function turnContext(run: Run): string {
  const parts = [];
  if (run.batch > 0) parts.push(`Batch ${run.batch}`);
  if (run.build > 0) parts.push(`Build ${run.build}`);
  if (run.task > 0) parts.push(`Task ${run.task}`);
  return parts.join(" · ");
}

export function turnAction(run: Run): string {
  if (run.kind === "scope" && run.stage) return "Reviewing a design correction";
  if (run.task === 0 && run.stage) {
    const review = run.stage === "cleanup" ? "Cleanup review" : "Correctness review";
    const action = run.kind === "implement" ? `Response to ${review.toLowerCase()}` : review;
    return `${action}, round ${run.iteration}`;
  }
  const iteration = run.stage ? `, ${iterationName(run.stage, run.iteration)}` : "";
  switch (run.kind) {
    case "inspect":
      return "Inspecting the product";
    case "scope":
      return "Reviewing the design";
    case "feedback":
      return "Reviewing your feedback";
    case "evaluate":
      return "Final check of the result";
    case "plan":
      return "Planning";
    case "breakdown":
      return "Breakdown into tasks";
    case "implement":
      return "Implementation" + iteration;
    case "review":
      return "Review" + iteration;
  }
}

function running(run: Run): string {
  if (run.kind === "scope") return turnAction(run);
  const iteration = run.stage && reviewIteration(run.stage, run.iteration, run.task === 0);
  if (run.task === 0 && run.stage) {
    const action = run.kind === "implement" ? "Addressing findings from" : "Running";
    return `${action} the ${run.stage} review of build ${run.build}, ${iteration}`;
  }
  switch (run.kind) {
    case "inspect":
    case "feedback":
    case "evaluate":
      return turnAction(run);
    case "plan":
      return "Planner is working on the design";
    case "breakdown":
      return "Planner is splitting the design into tasks";
    case "implement":
      return `Implementer is working on task ${run.task}, ${iteration}`;
    case "review":
      return `Reviewer is checking task ${run.task}, ${iteration}`;
  }
}

/** Says what is happening in an active project. */
export function activity(project: Project): string {
  const run = project.current_run;
  if (isHeld(run)) return `${run.agent} has reached its usage limit`;
  if (run?.status === "queued") {
    const title = [turnContext(run), turnAction(run)].filter(Boolean).join(" · ");
    return `Waiting until ${run.agent} is free: ${title.toLowerCase()}`;
  }
  if (run) return running(run);
  switch (project.work.operation) {
    case "sync": return "Syncing with upstream";
    case "publish": return "Publishing accepted changes";
  }
  switch (project.work.stage) {
    case "feedback": return "Reviewing your feedback";
    case "prepare": return "Checking the starting version";
    case "measure": return "Checking the result";
    case "promote": return "Adding the accepted work to your repo";
  }
  switch (project.phase) {
    case "setup":
      return "Preparing the repo";
    case "breakdown":
      return "Adding the approved design to the build";
    default:
      return "Starting the next step";
  }
}
