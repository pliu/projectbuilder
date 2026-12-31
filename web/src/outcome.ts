import type { DeliveryPreview } from "./api/types";

export function outcome({ kind, repository }: DeliveryPreview): string {
  switch (kind) {
    case "none":
      return "The result stays in a local repo.";
    case "local_branch":
      return "The result stays on a new branch in a local copy of the repo.";
    case "dry_run":
      return "Simulated agents: nothing will be pushed.";
    case "pull_request":
      return `Accepted work stays local until you publish it. That pushes a branch and opens a pull request on ${repository}.`;
  }
}
