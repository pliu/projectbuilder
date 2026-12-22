import { maxIterations, type Project, type Run } from "./api/types";
import { isHeld } from "./status";

/** Says what a turn is about, such as "Review, task 2, iteration 3". */
export function runTitle(run: Run): string {
  const where = run.task > 0 ? `, task ${run.task}, iteration ${run.iteration}` :
    run.stage ? `, build ${run.build}, iteration ${run.iteration}` : "";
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
  const iteration = run.stage && `iteration ${run.iteration} of ${maxIterations[run.stage]}`;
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
      return `Implementer is ${run.stage === "cleanup" ? "cleaning up" : "working on"} task ${run.task}, ${iteration}`;
    case "review":
      if (run.stage === "cleanup") return `Cleanup review of task ${run.task}, ${iteration}`;
      return `Reviewer is checking task ${run.task}, ${iteration}`;
  }
}

/** Says what is happening in an active project. */
export function activity(project: Project): string {
  const run = project.current_run;
  if (isHeld(run)) return `${run.agent} has reached its usage limit`;
  if (run?.status === "queued") return `Waiting until ${run.agent} is free: ${runTitle(run).toLowerCase()}`;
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
