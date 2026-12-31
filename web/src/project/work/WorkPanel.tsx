import { useState } from "react";
import { ApiError } from "../../api/client";
import type { ProjectActions } from "../../api/queries";
import type { Batch, Project, WorkOperation } from "../../api/types";
import { ConfirmButton } from "../../components/Confirm";
import { ErrorNotice } from "../../components/Notice";
import { readDraft, useDraft } from "../../draft";
import { formatDollars } from "../../format";
import { workName } from "../../status";
import { DeliveryResult } from "../DeliveryResult";
import { Comparison, ProposalSelection, type Send } from "./WorkDecision";
import { settingsFrom, workAfter, WorkFields } from "./WorkFields";
import { Evidence } from "./WorkHistory";

type Props = { project: Project; actions: ProjectActions };

/** Starts work on the project and shows the one in progress, whoever chose it. */
export function WorkPanel({ project: p, actions }: Props) {
  const draftKey = `draft:work:${p.id}`;
  const [open, setOpen] = useState(() => readDraft(draftKey) !== undefined);
  const asking = open || p.blank;
  const { work } = p;
  const batch = work.batches.at(-1);
  const can = (operation: WorkOperation) => p.allowed_operations.includes(operation);
  const send: Send = async (operation, fields) => {
    const ok = await actions.run("work", { operation, version: p.version, ...fields });
    if (ok) setOpen(false);
    return ok;
  };
  const publish = can("publish") && (
    <button className="button" disabled={actions.pending} onClick={() => send("publish")}>
      {p.delivery.kind === "dry_run" ? "Preview accepted changes" : "Publish accepted changes"}
    </button>
  );
  if (can("start")) return (
    <section className="panel work">
      {batch?.reason && <p><strong>{batch.reason}</strong>{!p.blank && <> · {p.accepted ? "Accepted build " + p.accepted : "Imported baseline"}</>}</p>}
      <div className="buttons">
        {publish}
        {can("sync") && <ConfirmButton label="Sync with upstream" disabled={actions.pending}
          question="Merge the upstream base branch into the local accepted branch? A conflict leaves your accepted version unchanged."
          confirm="Sync now" refuse="Cancel" onConfirm={() => send("sync")} />}
        {!asking && <button className="button button-primary" onClick={() => setOpen(true)}>Start new work</button>}
      </div>
      {asking && <Start project={p} draftKey={draftKey} previous={batch} actions={actions} send={send} close={() => setOpen(false)} />}
    </section>
  );
  if (work.operation) return can("discard") ?
    <button className="button" onClick={() => send("discard")}>Stop {work.operation}</button> : null;
  if (!batch || work.stage === "finished" || work.stage === "setup") return null;
  const { discover, delegated, mission, scope } = batch.settings;
  const error = actions.error instanceof ApiError ? actions.error.fields["work"] : undefined;
  const selecting = can("select");
  const previous = work.batches.at(-2);
  return (
    <section className="panel work" aria-label="Current work">
      <div className="session-head">
        <h2>{workName(batch)}</h2>
        <span>{delegated ? "Delegated" : "Assisted"}</span>
        <span>{formatDollars(p.spent)} spent{p.unknown && " + unknown costs"}</span>
      </div>
      {selecting && previous?.build && previous.session === batch.session ?
        <details><summary>Batch {previous.number} · {previous.decision} · {previous.items.filter(it => it.status === "passed" && !it.removed).length} of {previous.items.length} passed</summary>
          <Evidence id={p.id} batch={previous} />
        </details> : null}
      {publish}
      {selecting && (p.delivery.pr_url || p.delivery.pr_body) && <DeliveryResult project={p} />}
      {discover && (
        <details>
          <summary>Direction and scope</summary>
          <p>{mission}</p><p>{scope || "Project-wide for selected improvements"}</p>
          <p className="quiet">Baseline <code>{batch.base.slice(0,10)}</code></p>
        </details>
      )}
      {work.stage === "promote" && can("discard") && <p>If your repo already has the candidate, retry to record that. Otherwise you can also discard it.</p>}
      <fieldset key={batch.session + "/" + batch.number} disabled={actions.pending} className="form">
        {error && <ErrorNotice>{error}</ErrorNotice>}
        {selecting && <ProposalSelection project={p} batch={batch} send={send} />}
        {can("reject") ? <Comparison project={p} batch={batch} send={send} /> :
          !!batch.items.length && <Evidence id={p.id} batch={batch} />}
        {/* Rejecting the owner's own build stops too. */}
        {can("discard") && (selecting
          ? <button className="button" onClick={() => send("discard")}>End assessment</button>
          : (discover || !can("reject")) && <ConfirmButton key={p.version} label={discover ? "Discard and stop" : "Discard"}
              question={`Stop and discard this ${discover ? "batch" : "build"}? ${p.blank ? "You can then start over with another brief." : "The project returns to the last accepted version."}`}
              confirm={discover ? "Discard batch" : "Discard build"} refuse="Keep working" onConfirm={() => send("discard")} />)}
      </fieldset>
    </section>
  );
}

interface StartProps {
  project: Project;
  draftKey: string;
  previous: Batch | undefined;
  actions: ProjectActions;
  send: Send;
  close: () => void;
}

function Start({ project: p, draftKey, previous, actions, send, close }: StartProps) {
  const [draft, setDraft, clear] = useDraft(draftKey, workAfter(previous?.settings));
  const errors = actions.error instanceof ApiError ? actions.error.fields : {};
  const settings = settingsFrom(draft, p.blank);
  return (
    <form onSubmit={async e => {
      e.preventDefault();
      if (await send("start", { settings })) clear();
    }}>
      <fieldset className="form" disabled={actions.pending}>
        <WorkFields draft={draft} onChange={setDraft} blank={p.blank} errors={errors}
          question={p.blank ? "What should be built?" : "What should change next?"} />
        <div className="buttons">
          <button className="button button-primary" disabled={!settings.mission}>{settings.discover ? "Inspect the project" : "Start build"}</button>
          {!p.blank && <button className="button" type="button" onClick={close}>Close</button>}
        </div>
      </fieldset>
    </form>
  );
}
