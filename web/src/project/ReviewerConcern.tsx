import type { Project } from "../api/types";
import { currentBatch } from "../status";

/** Why the reviewer left the approval of a delegated design to the owner. */
export function ReviewerConcern({ project }: { project: Project }) {
  const { escalation } = currentBatch(project);
  if (!escalation) return null;
  return (
    <section>
      <h3>Why the reviewer did not approve it</h3>
      <p className="text">{escalation}</p>
    </section>
  );
}
