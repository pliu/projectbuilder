import { useState } from "react";
import { ApiError } from "../../api/client";
import { ErrorNotice } from "../../components/Notice";
import type { ProjectActions } from "../../api/queries";
import type { Improve, ImprovementOperation, Project, Proposal } from "../../api/types";
import { Evidence } from "./ImprovementHistory";
import { ConfirmButton } from "../../components/Confirm";
import { ImprovementFields, initialSettings, settingsFrom } from "./ImprovementFields";
import { formatTime } from "../../format";

type Props = { project: Project; actions: ProjectActions };
type Send = (operation: ImprovementOperation, fields?: Partial<Pick<Improve, "settings" | "proposal" | "text">>) => void;

export function Improvements({ project: p, actions }: Props) {
  const [open, setOpen] = useState(false);
  const i = p.improvement;
  const cycle = i?.cycles.at(-1);
  const can = (operation: ImprovementOperation) => p.allowed_improvements.includes(operation);
  const send: Send = (operation, fields) => {
    void actions.run("improve", { operation, version: p.version, ...fields }).then(ok => {
      if (ok) setOpen(false);
    });
  };
  if (can("start")) return (
    <section className="panel improvement">
      {i && <p><strong>{i.stop_reason}</strong> · {p.accepted ? "Accepted build " + p.accepted : "Imported baseline"} · ${p.spent.toFixed(2)}{p.unknown && " + unknown costs"}</p>}
      {i && can("publish") && (
        <>
          <p>Accepted builds {i.unpublished.join(", ")} are local. Continuing manually includes these changes in the next delivery.</p>
          <button className="button" disabled={actions.pending} onClick={() => send("publish")}>
            {p.delivery.kind === "dry_run" ? "Preview accepted changes" : "Publish accepted changes"}
          </button>
        </>
      )}
      {open ? <Start actions={actions} send={send} cancel={() => setOpen(false)} /> :
        <button className="button" onClick={() => setOpen(true)}>Improve this project</button>}
    </section>
  );
  if (!i || !cycle || i.stage === "finished" || i.stage === "setup") return null;
  return (
    <section className="panel improvement" aria-label="Improvement session">
      <div className="page-head">
        <h2>Improvement cycle {cycle.number} of {cycle.settings.max_cycles}</h2>
        <span className="quiet">{cycle.settings.strategy} · {cycle.settings.automatic ? "Delegated" : "Assisted"}</span>
        <span>${p.spent.toFixed(2)}{cycle.settings.budget > 0 && " of $" + cycle.settings.budget}{p.unknown && " + unknown costs"}</span>
      </div>
      <p>{cycle.settings.mission}</p>
      {cycle.selected && !can("reject") && <p><strong>{cycle.proposals.find(v => v.id === cycle.selected)?.title}</strong></p>}
      <p className="quiet">Baseline <code>{cycle.base.slice(0, 10)}</code> · Until {formatTime(i.deadline)}</p>
      {i.next_mission && <p>Next mission · {i.next_mission}</p>}
      {i.stop_after && <p>Stopping after this cycle</p>}
      {i.stage === "promote" && can("discard") && (
        <p>Retry if the branch already moved to the candidate. You can discard this attempt while the branch is still at the baseline. Local edits stay in place.</p>
      )}
      <fieldset disabled={actions.pending} className="form">
        {i.stage === "select" && p.run_state === "waiting" && !can("select") && !can("remove_budget") && <p>The deadline has passed. Discard this cycle to start a new assessment.</p>}
        {can("select") && (
          <div>
            <h3>Choose an improvement</h3>
            <p className="text">{cycle.critique}</p>
            <p>{cycle.ranking}</p>
            {cycle.proposals.map(v => <Choice key={v.id} item={v} send={send} />)}
          </div>
        )}
        {can("reject") && (
          <div>
            <h3>Compare the results</h3>
            <Evidence id={p.id} cycle={cycle} />
            {!can("rerun") && <p>{i.stop_reason || "Deadline reached"}. You can still decide on the existing evaluation.</p>}
            <div className="buttons">
              {can("accept") && <button className="button button-primary" onClick={() => send("accept")}>Accept improvement</button>}
              {can("rerun") && <button className="button" onClick={() => send("rerun")}>Rerun evaluation</button>}
              <button className="button" onClick={() => send("reject", { text: "Rejected by owner" })}>Reject improvement</button>
            </div>
          </div>
        )}
        {can("remove_budget") && (
          <p>A turn has no price. {p.run_state === "paused" ? "After removing the limit, choose Resume to continue." :
            i.stage === "select" && cycle.settings.automatic ? "Removing the limit starts the top proposal." :
            "Remove the limit to allow more turns."} <button className="link" onClick={() => send("remove_budget")}>Remove dollar limit</button></p>
        )}
        {can("steer") && (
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
          {can("stop") && <button className="button" onClick={() => send("stop")}>Stop after cycle</button>}
          {can("discard") && (
            <ConfirmButton label="Discard and stop" disabled={actions.pending} question="Stop this session and discard the current attempt? Previously accepted work stays in place."
              confirm="Discard attempt" refuse="Keep working" onConfirm={() => send("discard")} />
          )}
        </div>
      </fieldset>
    </section>
  );
}

function Start({ actions, send, cancel }: { actions: ProjectActions; send: Send; cancel: () => void }) {
  const [draft, setDraft] = useState(initialSettings);
  const errors = actions.error instanceof ApiError ? actions.error.fields : {};
  return (
    <form onSubmit={e => {
      e.preventDefault();
      send("start", { settings: settingsFrom(draft) });
    }}>
      <h2>Improve this project</h2>
      <p>Start with an assessment. Each cycle tests one change in a separate checkout. Accepted changes stay local.</p>
      <fieldset className="form" disabled={actions.pending}>
        {errors.improvement && <ErrorNotice>{errors.improvement}</ErrorNotice>}
        <ImprovementFields draft={draft} onChange={setDraft} errors={errors} />
        <div className="buttons">
          <button className="button button-primary">Assess project</button>
          <button className="button" type="button" onClick={cancel}>Close</button>
        </div>
      </fieldset>
    </form>
  );
}

function Choice({ item: v, send }: { item: Proposal; send: Send }) {
  const [text, setText] = useState(v.title + "\n" + v.benefit);
  if (v.status === "dismissed") return <p className="quiet">{v.title} · dismissed</p>;
  return (
    <article>
      <h3>{v.title} · {v.effort} effort{v.status === "deferred" && " · deferred"}</h3>
      <p>{v.evidence}</p>
      <ul>{v.criteria.map((x, n) => <li key={n}>{x}</li>)}</ul>
      <label>Change brief<textarea rows={3} value={text} onChange={e => setText(e.target.value)} /></label>
      <div className="buttons">
        <button className="button button-primary" onClick={() => send("select", { proposal: v.id, text })}>Build this improvement</button>
        {v.status !== "deferred" && <button className="button" onClick={() => send("defer", { proposal: v.id })}>Defer</button>}
        <button className="button" onClick={() => send("dismiss", { proposal: v.id })}>Dismiss</button>
      </div>
    </article>
  );
}
