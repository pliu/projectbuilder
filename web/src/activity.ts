import type { ImprovementStage, Project, Run } from "./api/types";
import { isHeld, iterationName, reviewIteration } from "./status";

/** A batch can start before it has a build. Manual builds have no batch. */
export function turnContext(run: Run): string {
  const parts = [];
  if (run.batch > 0) parts.push(`Batch ${run.batch}`);
  if (run.build > 0) parts.push(`Build ${run.build}`);
  if (run.task > 0) parts.push(`Task ${run.task}`);
  return parts.join(" · ");
}

export function turnAction(run: Run, stage?: ImprovementStage): string {
  if (run.task === 0 && run.stage) {
    const review = run.stage === "cleanup" ? "Cleanup review" : "Correctness review";
    const action = run.kind === "implement" ? `Response to ${review.toLowerCase()}` : review;
    return `${action}, round ${run.iteration}`;
  }
  const iteration = run.stage ? `, ${iterationName(run.stage, run.iteration)}` : "";
  switch (run.kind) {
    case "inspect":
      return "Inspecting the product";
    case "rank": // Historical turns only.
      return "Ranking improvement proposals";
    case "scope":
      return "Checking the proposed scope";
    case "evaluate":
      if (stage === "evaluate_item") return "Testing the current improvement";
      if (stage === "feedback") return "Reviewing your feedback";
      return run.session ? "Evaluating the candidate" : "Reviewing the finished product";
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

function running(run: Run, stage?: ImprovementStage): string {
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
      return turnAction(run, stage);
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
  const stage = project.improvement?.stage;
  if (isHeld(run)) return `${run.agent} has reached its usage limit`;
  if (run?.status === "queued") {
    const title = [turnContext(run), turnAction(run, stage)].filter(Boolean).join(" · ");
    return `Waiting until ${run.agent} is free: ${title.toLowerCase()}`;
  }
  if (run) return running(run, stage);
  switch (stage) {
    case "evaluate_item": return "Testing the current improvement";
    case "rollback": return "Restoring the previous checkpoint";
    case "sync": return "Syncing with upstream";
    case "feedback": return "Reviewing your feedback";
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
