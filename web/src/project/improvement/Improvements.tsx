import { useState } from "react";
import { ApiError } from "../../api/client";
import { ErrorNotice } from "../../components/Notice";
import type { ProjectActions } from "../../api/queries";
import type { Batch, ImprovementOperation, Project } from "../../api/types";
import { DeliveryResult } from "../DeliveryResult";
import { Comparison, ProposalSelection, type Send } from "./ImprovementDecision";
import { Evidence } from "./ImprovementHistory";
import { ConfirmButton } from "../../components/Confirm";
import { formatDollars } from "../../format";
import { readDraft, useDraft } from "../../draft";
import { ImprovementFields, initialSettings, settingsFrom } from "./ImprovementFields";

type Props = { project: Project; actions: ProjectActions };

export function Improvements({ project: p, actions }: Props) {
  const settingsKey = `draft:improve:${p.id}`;
  const [open, setOpen] = useState(() => readDraft(settingsKey) !== undefined);
  const i = p.improvement;
  const batch = i?.batches.at(-1);
  const can = (operation: ImprovementOperation) => p.allowed_improvements.includes(operation);
  const send: Send = async (operation, fields) => {
    const ok = await actions.run("improve", { operation, version: p.version, ...fields });
    if (ok) setOpen(false);
    return ok;
  };
  const publish = can("publish") && <button className="button" disabled={actions.pending} onClick={() => send("publish")}>
    {p.delivery.kind === "dry_run" ? "Preview accepted changes" : "Publish accepted changes"}
  </button>;
  if (can("start")) return (
    <section className="panel improvement">
      {batch?.reason && <p><strong>{batch.reason}</strong> · {p.accepted ? "Accepted build " + p.accepted : "Imported baseline"}</p>}
      <div className="buttons">
        {publish}
        {can("sync") && <ConfirmButton label="Sync with upstream" disabled={actions.pending}
          question="Merge the upstream base branch into the local accepted branch? A conflict leaves your accepted version unchanged."
          confirm="Sync now" refuse="Cancel" onConfirm={() => send("sync")} />}
        {!open && <button className="button" onClick={() => setOpen(true)}>Improve this project</button>}
      </div>
      {open && <Start draftKey={settingsKey} previous={batch} actions={actions} send={send} cancel={() => setOpen(false)} />}
    </section>
  );
  if (i?.operation) return can("discard") ?
    <button className="button" onClick={() => send("discard")}>Stop {i.operation}</button> : null;
  if (!i || i.stage === "finished" || i.stage === "setup") return null;
  if (!batch) return null;
  const error = actions.error instanceof ApiError ? actions.error.fields.improvement : undefined;
  const selecting = can("select");
  const previous = i.batches.at(-2);
  return (
    <section className="panel improvement" aria-label="Improvement batch">
      <div className="session-head">
        <h2>Improvement batch {batch.number}</h2>
        <span>{batch.settings.delegated ? "Delegated" : "Assisted"}</span>
        <span>{formatDollars(p.spent)} spent{p.unknown && " + unknown costs"}</span>
      </div>
      {selecting && previous?.build && previous.session === batch.session ?
        <details><summary>Batch {previous.number} · {previous.decision} · {previous.items.filter(it => it.status === "passed" && !it.removed).length} of {previous.items.length} passed</summary>
          <Evidence id={p.id} batch={previous} />
        </details> : null}
      {publish}
      {selecting && (p.delivery.pr_url || p.delivery.pr_body) && <DeliveryResult project={p} />}
      <details>
        <summary>Direction and scope</summary>
        <p>{batch.settings.mission}</p><p>{batch.settings.scope || "Project-wide for selected improvements"}</p>
        <p className="quiet">Baseline <code>{batch.base.slice(0,10)}</code></p>
      </details>
      {i.stage === "promote" && can("discard") && <p>If your repo already has the candidate, retry to record that. Otherwise you can also discard it.</p>}
      <fieldset key={batch.session + "/" + batch.number} disabled={actions.pending} className="form">
        {error && <ErrorNotice>{error}</ErrorNotice>}
        {selecting && <ProposalSelection project={p} batch={batch} send={send} />}
        {can("reject") ? <Comparison project={p} batch={batch} send={send} /> :
          !!batch.items.length && <Evidence id={p.id} batch={batch} />}
        {can("discard") && (selecting
          ? <button className="button" onClick={() => send("discard")}>End assessment</button>
          : <ConfirmButton key={p.version} label="Discard and stop" question="Stop and discard this batch? Previously accepted work stays local."
              confirm="Discard batch" refuse="Keep working" onConfirm={() => send("discard")} />)}
      </fieldset>
    </section>
  );
}

function Start({ draftKey, previous, actions, send, cancel }: { draftKey: string; previous?: Batch; actions: ProjectActions; send: Send; cancel: () => void }) {
  const [draft, setDraft, clear] = useDraft(draftKey, previous?.settings ?? initialSettings);
  const errors = actions.error instanceof ApiError ? actions.error.fields : {};
  return (
    <form onSubmit={async e => {
      e.preventDefault();
      if (await send("start", { settings: settingsFrom(draft) })) clear();
    }}>
      <h2>Improve this project</h2>
      <p>Review up to ten suggestions, then select and order the work for one integrated design.</p>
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
