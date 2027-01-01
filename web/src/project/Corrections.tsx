import { useState } from "react";
import { Link } from "react-router";
import type { Correction, Project } from "../api/types";
import type { ProjectActions } from "../api/queries";
import { count, formatTime } from "../format";
import { designPath } from "../routes";
import { iterationName } from "../status";

const states = {
  pending: "Awaiting reviewer", owner: "Needs your decision", approved: "Approved",
  rejected: "Rejected", discarded: "Discarded",
};

export function corrections(p: Project) {
  return p.work.batches.flatMap(b => b.corrections);
}

export function CorrectionLink({ project: p, items }: { project: Project; items: Correction[] }) {
  const last = items.at(-1);
  if (!last) return null;
  return <Link to={designPath(p, last.files[0]!.file, last.revision) + "&correction=" + last.checkpoint}>
    {count(items.length, "design correction")}
  </Link>;
}

// Only the latest approved change per document contributes to the current view.
export function currentEdits(items: Correction[]) {
  const latest = new Map<string, { checkpoint: string; diff: string }>();
  for (const c of items) {
    if (c.state !== "approved") continue;
    for (const e of c.files) {
      if (e.cumulative) latest.set(e.file, { checkpoint: c.checkpoint, diff: e.cumulative });
      else latest.delete(e.file); // restored the original
    }
  }
  return latest;
}

interface Props {
  project: Project;
  items: Correction[];
  actions: ProjectActions;
  selected: string | null;
}

export function Corrections({ project: p, items, actions, selected }: Props) {
  if (!items.length) return null;
  const changes = currentEdits(items);
  return (
    <section className="corrections">
      <h2>Design corrections</h2>
      <p className="quiet">Only approved corrections appear in the current design for this revision.</p>
      {changes.size > 0 && (
        <details>
          <summary>All changes since approval · {count(changes.size, "document")}</summary>
          {[...changes].map(([file, edit]) => <pre key={file}>{edit.diff}</pre>)}
        </details>
      )}
      {items.slice().reverse().map((c, i) => {
        const deciding = c.state === "owner" && p.allowed_operations.includes("approve_correction");
        return (
          <details key={c.checkpoint + c.proposed_at} open={deciding || selected === c.checkpoint || (!selected && i === 0)}>
            <summary>{c.files[0]!.summary} · <strong>{states[c.state]}</strong></summary>
            <p>
              {c.task ? <Link to={`/projects/${p.id}/tasks/${c.task}`}>Task {c.task}</Link> :
                <Link to={`/projects/${p.id}/history?show=build-review-${c.after_task}`}>Build review after task {c.after_task}</Link>}
              {" · "}{c.stage}, {iterationName(c.stage, c.iteration)} · Proposed by {c.proposer} at {formatTime(c.proposed_at)}
            </p>
            {c.files.map(e => (
              <div key={e.file}>
                <Link to={designPath(p, e.file, c.revision)}>{e.file}</Link>
                {c.files.length > 1 && <strong> · {e.summary}</strong>}
                <p className="text">{e.reason}</p>
                <pre>{e.diff}</pre>
              </div>
            ))}
            {c.owner_question && <p className="text"><strong>Question for the owner</strong><br />{c.owner_question}</p>}
            {c.reviewed_at && <p className="text"><strong>Reviewed by {c.reviewer}</strong> · {formatTime(c.reviewed_at)}<br />{c.review}</p>}
            {c.owner && c.decided_at && <p className="text"><strong>{states[c.state]} by {c.owner}</strong> · {formatTime(c.decided_at)}<br />{c.note}</p>}
            <p className="quiet">Checkpoint <code>{c.checkpoint.slice(0, 10)}</code>
              {c.commit && <> · Task commit <code>{c.commit.slice(0, 10)}</code></>}</p>
            {deciding && <OwnerDecision project={p} correction={c} actions={actions} />}
          </details>
        );
      })}
    </section>
  );
}

function OwnerDecision({ project: p, correction: c, actions }: { project: Project; correction: Correction; actions: ProjectActions }) {
  const [text, setText] = useState("");
  const decide = (operation: "approve_correction" | "reject_correction") =>
    actions.run("work", { operation, proposal: c.checkpoint, version: p.version, text });
  return (
    <fieldset className="form" disabled={actions.pending}>
      <legend>Decide on the proposed changes together</legend>
      <label className="field">Decision note (optional)
        <textarea value={text} rows={2} onChange={e => setText(e.target.value)} />
      </label>
      <p>Rejection rolls back this turn and asks the implementer to revise or withdraw the correction.</p>
      <div className="buttons">
        <button className="button button-primary" onClick={() => void decide("approve_correction")}>Approve correction</button>
        <button className="button" onClick={() => void decide("reject_correction")}>Reject correction</button>
      </div>
    </fieldset>
  );
}
