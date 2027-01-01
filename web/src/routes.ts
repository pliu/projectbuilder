import type { Project } from "./api/types";

/** The address of a document. A link to the latest revision leads to the next one once
 * there is one. */
export function designPath({ id, revisions }: Project, document: string, revision: number, original = false): string {
  const older = revision !== revisions.at(-1)?.number;
  const query = new URLSearchParams({ ...(older && { revision: String(revision) }), ...(document && { document }), ...(original && { view: "original" }) });
  return `/projects/${id}/design?${query}`;
}

/** The address of the turns, with one of them open if it is given. */
export function turnsPath(projectId: string, runId?: string): string {
  return `/projects/${projectId}/turns${runId ? `/${runId}` : ""}`;
}
