import type { ReactNode } from "react";
import type { Batch, Measurement, Project } from "../../api/types";

function Check({ id, title, check }: { id: string; title: string; check: Measurement }) {
  return <div>
    <h3>{title} · exit {check.exit} · {check.milliseconds} ms</h3>
    <pre>{check.log}</pre>
    {check.screenshot && <img loading="lazy" alt={title + " screenshot"} src={`/api/projects/${id}/screenshots/${check.screenshot}`} />}
  </div>;
}

export function Evidence({ id, batch: b, feedback }: { id: string; batch: Batch; feedback?: (id: string, title: string) => ReactNode }) {
  return <>
    {b.verdict && <strong>Integrated evaluation · {b.verdict}</strong>}
    {b.evaluation && <p className="text">{b.evaluation}</p>}
    {b.reason && b.reason !== b.evaluation && <p>{b.reason}</p>}
    {b.verify && <><h3>How to verify</h3><p className="text">{b.verify}</p></>}
    {b.items.map((item, n) => {
      const v = b.proposals.find(p => p.id === item.proposal)!;
      return <div className="proposal" key={item.proposal}>
        <strong>{n+1}. {v.title} · {item.status.replaceAll("_"," ")}</strong>
        {!!item.requires.length && <p>Requires items {item.requires.join(", ")}</p>}
        {b.evidence[n] && <p>{b.evidence[n]}</p>}
        {!b.evidence[n] && item.summary && <p>{item.summary}</p>}
        <details><summary>Brief, criteria and initial review</summary>
          <p className="text">{item.brief}</p>
          {b.evidence[n] && item.summary && <p>{item.summary}</p>}
          {v.criteria.map((criterion,k) => <p key={k}><strong>{criterion}</strong> {item.evidence[k]}</p>)}
        </details>
        {feedback?.(v.id, v.title)}
      </div>;
    })}
    {b.feedback.map((note,n) => <p key={n} className="text">Revision {n+1} · {note}</p>)}
    {b.settings.check && <div className="agents">
      {b.before && <Check id={id} title="Before" check={b.before} />}
      {b.after && <Check id={id} title="After" check={b.after} />}
    </div>}
    {b.diff && <details><summary>Product diff · {b.candidate.slice(0,10)}</summary><pre>{b.diff}</pre></details>}
  </>;
}

export function ImprovementHistory({ project: p }: { project: Project }) {
  const batches = p.improvement?.batches.filter(b => b.decision);
  if (!batches?.length) return null;
  return <section className="improvement">
    <h2>Improvement history</h2>
    {batches.reverse().map(b => (
      <details key={b.session + b.number}>
        <summary>Batch {b.number}{b.build ? " · Build " + b.build : ""} · {b.decision.replaceAll("_"," ")}</summary>
        <p>{b.settings.mission}</p>
        <p className="quiet">{b.settings.scope || "Project-wide"} · {b.settings.delegated ? "Delegated" : "Assisted"}</p>
        <p>Baseline <code>{b.base.slice(0,10)}</code>{b.candidate && <> · Candidate <code>{b.candidate.slice(0,10)}</code></>}</p>
        <Evidence id={p.id} batch={b} />
        {b.proposals.filter(v => !b.items.some(it => it.proposal === v.id)).map(v => <p key={v.id}>{v.title} · {v.status}</p>)}
      </details>
    ))}
  </section>;
}
