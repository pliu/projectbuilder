import type { Project, Run } from "./api/types";
import { isHeld, reviewIteration } from "./status";

/** Says what a turn is about, such as "Review, task 2, iteration 3". */
export function runTitle(run: Run): string {
  if (run.task === 0 && run.stage) {
    const review = run.stage === "cleanup" ? "Cleanup review" : "Correctness review";
    const action = run.kind === "implement" ? `Response to ${review.toLowerCase()}` : review;
    return `${action}, round ${run.iteration}`;
  }
  const where = `, task ${run.task}, iteration ${run.iteration}`;
  switch (run.kind) {
    case "inspect":
      return "Inspecting the product";
    case "rank":
      return "Ranking improvement proposals";
    case "scope":
      return "Checking the proposed scope";
    case "evaluate":
      return run.session ? "Evaluating the candidate" : "Reviewing the finished product";
    case "plan":
      return "Planning";
    case "breakdown":
      return "Breakdown into tasks";
    case "implement":
      return (run.stage === "cleanup" ? "Cleanup" : "Implementation") + where;
    case "review":
      return (run.stage === "cleanup" ? "Cleanup review" : "Review") + where;
  }
}

function running(run: Run): string {
  const iteration = run.stage && reviewIteration(run.stage, run.iteration, run.task === 0);
  if (run.task === 0 && run.stage) {
    const action = run.kind === "implement" ? "Addressing findings from" : "Running";
    return `${action} the full ${run.stage} review of build ${run.build}, ${iteration}`;
  }
  switch (run.kind) {
    case "inspect":
    case "rank":
    case "scope":
    case "evaluate":
      return runTitle(run);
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
    const build = run.task === 0 && run.stage ? `build ${run.build} · ` : "";
    return `Waiting until ${run.agent} is free: ${build}${runTitle(run).toLowerCase()}`;
  }
  if (run) return running(run);
  switch (project.improvement?.stage) {
    case "prepare": return "Checking the baseline";
    case "measure": return "Checking the candidate";
    case "promote": return "Applying the accepted change";
    case "publish": return "Publishing accepted improvements";
  }
  switch (project.phase) {
    case "setup":
      return "Preparing the repo";
    case "breakdown":
      return "Adding the approved design to the repo";
    case "delivery":
      return "Delivering the result";
    default:
      return "Starting the next step";
  }
}
