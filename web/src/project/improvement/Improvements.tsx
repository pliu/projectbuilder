import { useState } from "react";
import { ApiError } from "../../api/client";
import { ErrorNotice } from "../../components/Notice";
import type { ProjectActions } from "../../api/queries";
import type { Cycle, ImprovementOperation, Project } from "../../api/types";
import { Comparison, ProposalSelection, type Send } from "./ImprovementDecision";
import { ConfirmButton } from "../../components/Confirm";
import { ImprovementFields, initialSettings, maxSessionMinutes, settingsErrors, settingsFrom, units } from "./ImprovementFields";
import { formatTime } from "../../format";

type Props = { project: Project; actions: ProjectActions };

export function Improvements({ project: p, actions }: Props) {
  const [open, setOpen] = useState(false);
  const error = actions.error instanceof ApiError ? actions.error.fields.improvement : undefined;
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
      {cycle && <Backlog cycle={cycle} />}
      {i && can("publish") && (
        <>
          <p>Accepted builds {i.unpublished.join(", ")} are local. Continuing manually includes these changes in the next delivery.</p>
          <button className="button" disabled={actions.pending} onClick={() => send("publish")}>
            {p.delivery.kind === "dry_run" ? "Preview accepted changes" : "Publish accepted changes"}
          </button>
        </>
      )}
      {open ? <Start previous={cycle} actions={actions} send={send} cancel={() => setOpen(false)} /> :
        <button className="button" onClick={() => setOpen(true)}>Improve this project</button>}
    </section>
  );
  if (!i || !cycle || i.stage === "finished" || i.stage === "setup") return null;
  return (
    <section className="panel improvement" aria-label="Improvement session">
      <div className="session-head">
        <h2>Improvement cycle {cycle.number} of {cycle.settings.max_cycles}</h2>
        <span>{cycle.settings.automatic ? "Delegated" : "Assisted"} · {cycle.settings.strategy}</span>
        <span>${p.spent.toFixed(2)} spent{p.unknown && " + unknown costs"}</span>
      </div>
      {cycle.selected && !can("reject") && <p><strong>{cycle.proposals.find(v => v.id === cycle.selected)?.title}</strong></p>}
      <p className="quiet">{i.deadline ? "Until " + formatTime(i.deadline) : "No time limit"}</p>
      <details>
        <summary>Mission and scope</summary>
        <p>{cycle.settings.mission}</p>
        <p>{cycle.settings.scope}</p>
        <p className="quiet">Baseline <code>{cycle.base.slice(0, 10)}</code></p>
      </details>
      {cycle.backlog_age > 0 && <p className="quiet">Using the backlog ranked {cycle.backlog_age} {cycle.backlog_age === 1 ? "cycle" : "cycles"} ago.</p>}
      {i.stage !== "select" && <Backlog cycle={cycle} />}
      {i.next_mission && <p>Next mission · {i.next_mission}</p>}
      {i.stop_after && <p>Stopping after this cycle</p>}
      {i.stage === "promote" && can("discard") && (
        <p>Retry if the branch already moved to the candidate. You can discard this attempt while the branch is still at the baseline. Local edits stay in place.</p>
      )}
      <fieldset key={cycle.session + "/" + cycle.number} disabled={actions.pending} className="form">
        {error && <ErrorNotice>{error}</ErrorNotice>}
        {can("extend") && i.deadline && (
          <ExtendDeadline key={i.deadline} deadline={i.deadline} remaining={maxSessionMinutes - cycle.settings.minutes} send={send} />
        )}
        {i.stage === "select" && p.run_state === "waiting" && !can("select") && <p>The deadline has passed. Discard this cycle to start a new assessment.</p>}
        {can("select") && <ProposalSelection cycle={cycle} send={send} />}
        {can("reject") && <Comparison project={p} cycle={cycle} send={send} />}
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
        <div className="buttons session-actions">
          {can("stop") && <button className="button" onClick={() => send("stop")}>Stop after cycle</button>}
          {can("discard") && (
            <ConfirmButton key={p.version} className="button button-danger" label="Discard and stop" disabled={actions.pending} question="Stop this session and discard the current attempt? Previously accepted work stays in place."
              confirm="Discard attempt" refuse="Keep working" onConfirm={() => send("discard")} />
          )}
        </div>
      </fieldset>
    </section>
  );
}

function ExtendDeadline({ deadline, remaining, send }: { deadline: string; remaining: number; send: Send }) {
  const [unit, setUnit] = useState<keyof typeof units>(remaining >= 60 ? "hours" : "minutes");
  const max = Math.floor(remaining / units[unit].minutes);
  const [amount, setAmount] = useState(String(Math.min(24, max)));
  const minutes = Number(amount) * units[unit].minutes;
  const valid = Number.isInteger(Number(amount)) && minutes > 0 && minutes <= remaining;
  return (
    <details>
      <summary>Extend deadline</summary>
      <form className="form" onSubmit={e => {
        e.preventDefault();
        if (valid) send("extend", { minutes });
      }}>
        <div className="time-limit">
          <input aria-label="Extra time" type="number" min="1" max={max} required value={amount}
            onChange={e => setAmount(e.target.value)} />
          <select aria-label="Extra time unit" value={unit} onChange={e => setUnit(e.target.value as keyof typeof units)}>
            {Object.entries(units).map(([key, u]) => <option key={key} value={key} disabled={u.minutes > remaining}>{u.label}</option>)}
          </select>
        </div>
        <p className="hint" aria-live="polite">
          {valid ? "New deadline · " + formatTime(new Date(Date.parse(deadline) + minutes * 60_000).toISOString())
            : `Enter a whole number of ${unit} from 1 to ${max}. Sessions can last up to 30 days.`}
        </p>
        <div><button className="button" disabled={!valid}>Apply extension</button></div>
      </form>
    </details>
  );
}

function Backlog({ cycle }: { cycle: Cycle }) {
  const remaining = cycle.proposals?.filter(v => v.status === "open" || v.status === "deferred");
  if (!remaining?.length) return null;
  return (
    <details>
      <summary>Improvement backlog · {remaining.length} remaining</summary>
      <ol>
        {remaining.map(v => (
          <li key={v.id}>
            <strong>{v.title}</strong>{v.priority && " · " + v.priority + " priority"}{v.status === "deferred" && " · deferred"}
            <p>{v.benefit}</p>
          </li>
        ))}
      </ol>
    </details>
  );
}

function Start({ previous, actions, send, cancel }: { previous?: Cycle; actions: ProjectActions; send: Send; cancel: () => void }) {
  const [draft, setDraft] = useState(() => {
    if (!previous) return initialSettings;
    const { mission, scope, strategy } = previous.settings;
    return { ...initialSettings, mission, scope, strategy };
  });
  const invalid = settingsErrors(draft);
  const errors = actions.error instanceof ApiError ? actions.error.fields : {};
  return (
    <form onSubmit={e => {
      e.preventDefault();
      if (Object.keys(invalid).length > 0) return;
      send("start", { settings: settingsFrom(draft) });
    }}>
      <h2>Improve this project</h2>
      <p>Each cycle tests one change in a separate checkout. ProjectBuilder reuses matching backlog items for up to five cycles. Changing the mission, scope or strategy starts a new assessment.</p>
      <fieldset className="form" disabled={actions.pending}>
        {errors.improvement && <ErrorNotice>{errors.improvement}</ErrorNotice>}
        <ImprovementFields draft={draft} onChange={setDraft} errors={{ ...errors, ...invalid }} />
        <div className="buttons">
          <button className="button button-primary">Assess project</button>
          <button className="button" type="button" onClick={cancel}>Close</button>
        </div>
      </fieldset>
    </form>
  );
}
