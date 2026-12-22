import { useState } from "react";
import type { ImproveFields } from "../../api/queries";
import type { Cycle, ImprovementOperation, Project, Proposal } from "../../api/types";
import { Evidence } from "./ImprovementHistory";

export type Send = (operation: ImprovementOperation, fields?: ImproveFields) => void;

type Props = { cycle: Cycle; send: Send };

export function Comparison({ project, cycle, send }: Props & { project: Project }) {
  const canRerun = project.allowed_improvements.includes("rerun");
  return (
    <div>
      <h3>Compare the results</h3>
      <Evidence id={project.id} cycle={cycle} />
      {!canRerun && <p>{project.improvement?.stop_reason || "Deadline reached"}. You can still decide on the existing evaluation.</p>}
      {canRerun && cycle.settings.automatic && <p>A delegated rerun can automatically accept or reject this improvement.</p>}
      <div className="buttons">
        {project.allowed_improvements.includes("accept") && <button className="button button-primary" onClick={() => send("accept")}>Accept improvement</button>}
        {canRerun && <button className="button" onClick={() => send("rerun")}>Rerun evaluation</button>}
        <button className="button" onClick={() => send("reject", { text: "Rejected by owner" })}>Reject improvement</button>
      </div>
    </div>
  );
}

export function ProposalSelection({ cycle, send }: Props) {
  const first = cycle.proposals.find(v => v.status === "open") ?? cycle.proposals.find(v => v.status === "deferred");
  return (
    <div>
      <h3>Choose an improvement</h3>
      {cycle.critique && <p className="text">{cycle.critique}</p>}
      {cycle.ranking && <p>{cycle.ranking}</p>}
      {cycle.proposals.map(v => <Choice key={v.id} item={v} send={send} first={v === first} />)}
    </div>
  );
}

function Choice({ item: v, send, first }: { item: Proposal; send: Send; first: boolean }) {
  const [text, setText] = useState(v.title + "\n" + v.benefit);
  if (v.status === "dismissed") return <p className="quiet">{v.title} · dismissed</p>;
  return (
    <details className="proposal" open={first}>
      <summary>
        <h3>{v.title}{v.priority && " · " + v.priority + " priority"} · {v.effort} effort{v.status === "deferred" && " · deferred"}</h3>
      </summary>
      <p>{v.evidence}</p>
      <ul>{v.criteria.map((x, n) => <li key={n}>{x}</li>)}</ul>
      <label>Change brief<textarea rows={3} value={text} onChange={e => setText(e.target.value)} /></label>
      <div className="buttons">
        <button className="button button-primary" onClick={() => send("select", { proposal: v.id, text })}>Build this improvement</button>
        {v.status !== "deferred" && <button className="button" onClick={() => send("defer", { proposal: v.id })}>Defer</button>}
        <button className="button" onClick={() => send("dismiss", { proposal: v.id })}>Dismiss</button>
      </div>
    </details>
  );
}
