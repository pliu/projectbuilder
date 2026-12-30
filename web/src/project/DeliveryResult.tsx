import type { Project } from "../api/types";
import { Markdown } from "../components/Markdown";

/** Where the accepted work is, and its pull request if there is one. */
export function DeliveryResult({ project: p }: { project: Project }) {
  const { delivery, source } = p;
  const place = (
    <p>
      The work is on the branch <code>{source.work_branch}</code> in <code>{p.folder}/repo</code>.
    </p>
  );
  if (p.improvement && !delivery.pr_body && !delivery.pr_url) return place;
  switch (delivery.kind) {
    case "pull_request":
      return (
        <p>
          <a href={delivery.pr_url} target="_blank" rel="noreferrer">
            Open the pull request
          </a>
        </p>
      );
    case "dry_run":
      return (
        <>
          <p>This was a dry run with simulated agents. Nothing was pushed.</p>
          {place}
          <details>
            <summary>The pull request that would have been opened</summary>
            <h3>{delivery.pr_title}</h3>
            <Markdown text={delivery.pr_body} />
          </details>
        </>
      );
    default:
      return place;
  }
}
