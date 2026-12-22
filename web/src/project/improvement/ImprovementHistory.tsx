import type { Cycle, Measurement, Project } from "../../api/types";

function Check({ id, title, check }: { id: string; title: string; check: Measurement }) {
  return <div>
    <h3>{title} · exit {check.exit} · {check.milliseconds} ms</h3>
    <pre>{check.log}</pre>
    {check.screenshot && <img loading="lazy" alt={title + " screenshot"} src={`/api/projects/${id}/screenshots/${check.screenshot}`} />}
  </div>;
}

export function Evidence({ id, cycle: c }: { id: string; cycle: Cycle }) {
  const choice = c.proposals?.find(v => v.id === c.selected);
  return <>
    {choice && <p><strong>{choice.title}</strong> {c.verdict && "· " + c.verdict}</p>}
    {c.evaluation && <p>{c.evaluation}</p>}
    {c.reason && c.reason !== c.evaluation && <p>{c.reason}</p>}
    {choice?.criteria.map((x, n) => <p key={n}><strong>{x}</strong> {c.evidence?.[n]}</p>)}
    <div className="agents">
      {c.before && <Check id={id} title="Before" check={c.before} />}
      {c.after && <Check id={id} title="After" check={c.after} />}
    </div>
    {c.diff && <details><summary>Product diff · {c.candidate.slice(0, 10)}</summary><pre>{c.diff}</pre></details>}
  </>;
}

export function ImprovementHistory({ project: p }: { project: Project }) {
  const cycles = p.improvement?.cycles;
  if (!cycles?.length || p.improvement?.stage === "setup") return null;
  return <section className="improvement">
    <h2>Improvement history</h2>
    {cycles.slice().reverse().map(c => (
      <details key={c.session + c.number}>
        <summary>Cycle {c.number}{c.build ? " · Build " + c.build : ""} · {c.decision || "in progress"}</summary>
        <p>{c.settings.mission}</p>
        <p className="quiet">{c.settings.scope} · {c.settings.strategy} · {c.settings.automatic ? "Delegated" : "Assisted"}</p>
        <p>Baseline <code>{c.base.slice(0, 10)}</code>{c.candidate && <> · Candidate <code>{c.candidate.slice(0, 10)}</code></>}</p>
        {c.settings.check && <pre>{c.settings.check}</pre>}
        {c.backlog_age > 0 && <p>Reused the backlog ranked {c.backlog_age} {c.backlog_age === 1 ? "cycle" : "cycles"} ago.</p>}
        {c.critique && <p className="text">{c.critique}</p>}
        {c.ranking && <p>{c.ranking}</p>}
        {c.proposals?.map(v => <p key={v.id}>{v.title}{v.priority && " · " + v.priority + " priority"} · {v.status}</p>)}
        <Evidence id={p.id} cycle={c} />
      </details>
    ))}
  </section>;
}
