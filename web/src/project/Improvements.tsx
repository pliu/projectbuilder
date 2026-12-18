import { useState } from "react";
import type { ProjectActions } from "../api/queries";
import type { Cycle, Improve, Measurement, Project, Proposal } from "../api/types";
import { ConfirmButton } from "../components/Confirm";
import { formatTime } from "../format";

type Props = { project: Project; actions: ProjectActions };
type Send = (operation: string, fields?: Partial<Improve>) => void;

export function Improvements({ project: p, actions }: Props) {
  const [open, setOpen] = useState(false);
  const i = p.improvement;
  const cycle = i?.cycles.at(-1);
  const live = i && i.stage !== "finished";
  const ready = p.allowed_actions.includes("continue");
  if (!live && !ready) return null;
  const send: Send = (operation, fields) => {
    void actions.run("improve", { operation, version: p.version, ...fields }).then(ok => {
      if (ok) setOpen(false);
    });
  };
  if (!live || !cycle) return (
    <section className="panel improvement">
      {i && <p><strong>{i.stop_reason}</strong> · Accepted build {p.accepted} · ${p.spent.toFixed(2)}{p.unknown && " + unknown costs"}</p>}
      {!!i?.unpublished?.length && (
        <>
          <p>Accepted builds {i.unpublished.join(", ")} are local. Continuing manually includes these changes in the next delivery.</p>
          <button className="button" disabled={actions.pending} onClick={() => send("publish")}>
            {p.delivery.kind === "dry_run" ? "Preview accepted changes" : "Publish accepted changes"}
          </button>
        </>
      )}
      {open ? <Start pending={actions.pending} send={send} cancel={() => setOpen(false)} /> :
        <button className="button" onClick={() => setOpen(true)}>Improve automatically</button>}
    </section>
  );
  const locked = i.stage === "promote" || i.stage === "publish";
  return (
    <section className="panel improvement" aria-label="Improvement session">
      <div className="page-head">
        <h2>Improvement cycle {cycle.number} of {cycle.settings.max_cycles}</h2>
        <span className="quiet">{cycle.settings.strategy} · {cycle.settings.automatic ? "Delegated" : "Assisted"}</span>
        <span>${p.spent.toFixed(2)}{cycle.settings.budget > 0 && " of $" + cycle.settings.budget}{p.unknown && " + unknown costs"}</span>
      </div>
      <p>{cycle.settings.mission}</p>
      {cycle.selected && <p><strong>{cycle.proposals.find(v => v.id === cycle.selected)?.title}</strong></p>}
      <p className="quiet">Baseline <code>{cycle.base.slice(0, 10)}</code> · Until {formatTime(i.deadline)}</p>
      {i.next_mission && <p>Next mission · {i.next_mission}</p>}
      {i.stop_after && <p>Stopping after this cycle</p>}
      <fieldset disabled={actions.pending} className="form">
        {i.stage === "select" && (
          <div>
            <h3>Choose an improvement</h3>
            <p className="text">{cycle.critique}</p>
            <p>{cycle.ranking}</p>
            {cycle.proposals.map(v => <Choice key={v.id} item={v} send={send} />)}
          </div>
        )}
        {i.stage === "decision" && (
          <div>
            <h3>Compare the results</h3>
            <Evidence id={p.id} cycle={cycle} />
            <div className="buttons">
              {cycle.verdict !== "fail" && <button className="button button-primary" onClick={() => send("accept")}>Accept improvement</button>}
              <button className="button" onClick={() => send("rerun")}>Rerun evaluation</button>
              <button className="button" onClick={() => send("reject", {text: "Rejected by owner"})}>Reject improvement</button>
            </div>
          </div>
        )}
        {i.stop_reason === "Unknown turn cost" && (
          <p>Paused because a turn has no price. <button className="link" onClick={() => send("remove_budget")}>Remove dollar limit</button></p>
        )}
        {!locked && !i.stop_after && cycle.number < cycle.settings.max_cycles && (
          <details>
            <summary>Steer the next cycle</summary>
            <form className="form" onSubmit={e => {
              e.preventDefault();
              send("steer", { text: String(new FormData(e.currentTarget).get("mission")) });
            }}>
              <label>Next mission<textarea required name="mission" defaultValue={i.next_mission} /></label>
              <div><button className="button">Save mission</button></div>
            </form>
          </details>
        )}
        <div className="buttons">
          {!locked && !i.stop_after && <button className="button" onClick={() => send("stop")}>Stop after cycle</button>}
          {(!locked || (i.stage === "publish" && p.run_state === "failed")) && (
            <ConfirmButton label="Discard and stop" disabled={actions.pending} question="Stop this session and discard the current attempt? Previously accepted work stays in place."
              confirm="Discard attempt" refuse="Keep working" onConfirm={() => send("discard")} />
          )}
        </div>
      </fieldset>
    </section>
  );
}

function Start({ pending, send, cancel }: { pending: boolean; send: Send; cancel: () => void }) {
  return (
    <form onSubmit={e => {
      e.preventDefault();
      const data = new FormData(e.currentTarget);
      const value = (name: string) => String(data.get(name) ?? "").trim();
      send("start", {settings: {
        mission: value("mission"), scope: value("scope"), strategy: value("strategy"),
        max_cycles: Number(value("cycles")), minutes: Number(value("minutes")), budget: Number(value("budget")),
        automatic: data.has("automatic"), check: value("check"),
      }});
    }}>
      <h2>Improve this project</h2>
      <p>Start with an assessment. Each cycle tests one change in a separate checkout. Accepted changes stay local.</p>
      <fieldset className="form" disabled={pending}>
        <label>Mission<textarea name="mission" placeholder="Make entering transactions on mobile faster" required rows={2} /></label>
        <label>Allowed scope<textarea name="scope" placeholder="Entry form and validation tests. Keep existing storage and features." required rows={2} /></label>
        <div className="agents">
          <label>Strategy<select name="strategy">{["Balanced","Polish","Expand","Harden","Optimize","Simplify"].map(x => <option key={x} value={x.toLowerCase()}>{x}</option>)}</select></label>
          <label>Max cycles<input type="number" required name="cycles" min="1" max="100" defaultValue="1" /></label>
          <label>Minutes<input type="number" required name="minutes" min="1" max="43200" defaultValue="60" /></label>
          <label>Budget in USD<input type="number" name="budget" step="0.01" min="0" placeholder="No dollar limit" /></label>
        </div>
        <label>Verification command (optional)<textarea name="check" rows={2} placeholder="npm ci && npm test" /></label>
        <span className="quiet">Runs in a fresh checkout before and after every change. A nonzero exit blocks acceptance. Write an optional PNG to $PB_SCREENSHOT.</span>
        <label><input name="automatic" type="checkbox" /> Delegate proposal selection, design approval and acceptance</label>
        <span className="quiet">Uncertain results and real builds without a verification command still need review. Agents and commands run as you without isolation. Use trusted projects only. The last turn can exceed your budget.</span>
        <div className="buttons">
          <button className="button button-primary">Assess project</button>
          <button className="button" type="button" onClick={cancel}>Close</button>
        </div>
      </fieldset>
    </form>
  );
}

function Choice({ item: v, send }: {item: Proposal; send: Send}) {
  const [text, setText] = useState(v.title + "\n" + v.benefit);
  if (v.status === "dismissed") return <p className="quiet">{v.title} · dismissed</p>;
  return (
    <article>
      <h3>{v.title} · {v.effort} effort{v.status === "deferred" && " · deferred"}</h3>
      <p>{v.evidence}</p>
      <ul>{v.criteria.map((x,n) => <li key={n}>{x}</li>)}</ul>
      <label>Change brief<textarea rows={3} value={text} onChange={e => setText(e.target.value)} /></label>
      <div className="buttons">
        <button className="button button-primary" onClick={() => send("select",{proposal:v.id,text})}>Build this improvement</button>
        {v.status !== "deferred" && <button className="button" onClick={() => send("defer",{proposal:v.id})}>Defer</button>}
        <button className="button" onClick={() => send("dismiss",{proposal:v.id})}>Dismiss</button>
      </div>
    </article>
  );
}

function Check({ id, title, check }: { id: string; title: string; check: Measurement }) {
  return <div>
    <h3>{title} · exit {check.exit} · {check.milliseconds} ms</h3>
    <pre>{check.log}</pre>
    {check.screenshot && <img loading="lazy" alt={title + " screenshot"} src={`/api/projects/${id}/screenshots/${check.screenshot}`} />}
  </div>;
}

function Evidence({ id, cycle: c }: {id: string; cycle: Cycle}) {
  const choice = c.proposals?.find(v => v.id === c.selected);
  return <>
    <p><strong>{choice?.title}</strong> {c.verdict && "· " + c.verdict}</p>
    <p>{c.reason}</p>
    {choice?.criteria.map((x,n) => <p key={n}><strong>{x}</strong> {c.evidence?.[n]}</p>)}
    <div className="agents">
      {c.before && <Check id={id} title="Before" check={c.before} />}
      {c.after && <Check id={id} title="After" check={c.after} />}
    </div>
    {c.diff && <details><summary>Product diff · {c.candidate.slice(0,10)}</summary><pre>{c.diff}</pre></details>}
  </>;
}

export function ImprovementHistory({ project: p }: {project: Project}) {
  const cycles = p.improvement?.cycles;
  if (!cycles?.length) return null;
  return <section className="improvement">
    <h2>Improvement history</h2>
    {cycles.slice().reverse().map(c => (
      <details key={c.session+c.number}>
        <summary>Cycle {c.number}{c.build ? " · Build " + c.build : ""} · {c.decision || "in progress"}</summary>
        <p>{c.settings.mission}</p>
        <p className="quiet">{c.settings.scope} · {c.settings.strategy} · {c.settings.automatic ? "Delegated" : "Assisted"}</p>
        <p>Baseline <code>{c.base.slice(0,10)}</code>{c.candidate && <> · Candidate <code>{c.candidate.slice(0,10)}</code></>}</p>
        {c.settings.check && <pre>{c.settings.check}</pre>}
        <p className="text">{c.critique}</p>
        <p>{c.ranking}</p>
        {c.proposals?.map(v => <p key={v.id}>{v.title} · {v.status}</p>)}
        <Evidence id={p.id} cycle={c} />
      </details>
    ))}
  </section>;
}
