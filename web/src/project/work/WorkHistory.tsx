import type { ReactNode } from "react";
import { Link } from "react-router";
import type { Batch, Measurement, Project } from "../../api/types";
import { formatTime } from "../../format";
import { tasksOfBuild, workName } from "../../status";

function Check({ id, title, check }: { id: string; title: string; check: Measurement }) {
  return <div>
    <h3>{title} · exit {check.exit} · {check.milliseconds} ms</h3>
    <pre>{check.log}</pre>
    {check.screenshot && <img loading="lazy" alt={title + " screenshot"} src={`/api/projects/${id}/screenshots/${check.screenshot}`} />}
  </div>;
}

export function Evidence({ id, batch: b, feedback }: { id: string; batch: Batch; feedback?: (id: string, title: string) => ReactNode }) {
  return <>
    {b.verdict && <strong>Final check · {b.verdict}</strong>}
    {b.evaluation && <p className="text">{b.evaluation}</p>}
    {b.reason && <p>{b.reason}</p>}
    {b.verify && <><h3>How to verify</h3><p className="text">{b.verify}</p></>}
    {!b.settings.discover && b.evidence.length > 0 && <ul>{b.evidence.map((observation, n) => <li className="text" key={n}>{observation}</li>)}</ul>}
    {b.settings.discover && b.items.map((item, n) => {
      const v = b.proposals.find(p => p.id === item.proposal)!;
      return <div className="proposal" key={item.proposal}>
        <strong>{n+1}. {v.title} · {item.removed ? "removed" : item.status}</strong>
        {b.evidence[n] && <p>{b.evidence[n]}</p>}
        <details><summary>Brief and criteria</summary>
          <p className="text">{item.brief}</p>
          {v.criteria.map((criterion,k) => <p key={k}><strong>{criterion}</strong></p>)}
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

/** The commits of a build. Those of rejected or discarded work were never in the repo. */
export function CommitRange({ build, decision }: { build: Project["builds"][number]; decision: Batch["decision"] | undefined }) {
  if (!build.end_sha || decision === "rejected" || decision === "discarded") return null;
  return (
    <details className="commit-range">
      <summary>
        Commits <code>{build.start_sha.slice(0, 10)}..{build.end_sha.slice(0, 10)}</code>
      </summary>
      <dl className="facts">
        <dt>Start</dt>
        <dd><code>{build.start_sha}</code></dd>
        <dt>End</dt>
        <dd><code>{build.end_sha}</code></dd>
      </dl>
    </details>
  );
}

/** Where to find what a build consists of. */
function Build({ project: p, batch }: { project: Project; batch: Batch }) {
  const build = p.builds.find(b => b.number === batch.build);
  if (!build) return null;
  const firstTask = tasksOfBuild(p, build.number)[0]?.number;
  return <>
    {build.finished_at && <p className="quiet">Finished {formatTime(build.finished_at)}</p>}
    <CommitRange build={build} decision={batch.decision} />
    <div className="buttons">
      {build.revision > (p.builds[build.number - 2]?.revision ?? 0) && <Link to={`/projects/${p.id}/design?revision=${build.revision}`}>Design revision {build.revision}</Link>}
      {firstTask && <Link to={`/projects/${p.id}/tasks#build-${build.number}`}>
        {firstTask === build.last_task ? `Task ${firstTask}` : `Tasks ${firstTask}–${build.last_task}`}
      </Link>}
      {build.pr_url && <a href={build.pr_url} target="_blank" rel="noreferrer">Pull request</a>}
    </div>
  </>;
}

/** All finished work, newest first. */
export function WorkHistory({ project: p }: { project: Project }) {
  const batches = p.work.batches.filter(b => b.decision);
  if (!batches.length) return null;
  return <section className="work">
    <h2>Work history</h2>
    {batches.reverse().map(b => (
      <details key={b.session + b.number}>
        <summary>{workName(b)}{b.settings.discover && b.build ? " · Build " + b.build : ""} · {b.decision.replaceAll("_"," ")}</summary>
        <p className="text">{b.settings.mission}</p>
        <p className="quiet">{b.settings.discover && (b.settings.scope || "Project-wide") + " · "}{b.settings.delegated ? "Delegated" : "Assisted"}</p>
        <Build project={p} batch={b} />
        <p>{b.base && <>Baseline <code>{b.base.slice(0,10)}</code></>}{b.candidate && <> · Candidate <code>{b.candidate.slice(0,10)}</code></>}</p>
        <Evidence id={p.id} batch={b} />
        {b.proposals.filter(v => !b.items.some(it => it.proposal === v.id)).map(v => <p key={v.id}>{v.title} · {v.status}</p>)}
      </details>
    ))}
  </section>;
}
