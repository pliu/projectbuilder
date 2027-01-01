import { useEffect, type SubmitEvent } from "react";
import { CorrectionLink } from "./Corrections";
import { ApiError } from "../api/client";
import { useUpdateDetails } from "../api/queries";
import type { Project } from "../api/types";
import { currentBatch } from "../status";
import { CommitRange, WorkHistory } from "./work/WorkHistory";
import { Field } from "../components/Field";
import { ErrorNotice } from "../components/Notice";
import { useDraft } from "../draft";

function briefHeading(p: Project, prepared: boolean) {
  if (!prepared) return currentBatch(p).settings.discover ? "Repository assessment" : p.builds.length ? "Current brief" : "Brief";
  if (p.phase === "completed" && p.accepted < p.builds.length) return "Last attempted brief";
  return p.builds.length > 1 ? "Current brief" : "Brief";
}

export function Overview({ project: p }: { project: Project }) {
  const current = currentBatch(p);
  // New work has no build until it is prepared.
  const latest = current.build || current.decision ? p.builds.at(-1) : undefined;
  const work = latest && p.work.batches.find((b) => b.build === latest.number);
  return (
    <div className="overview">
      <section>
        <h2>{briefHeading(p, !!latest)}</h2>
        <p className="text">{latest?.brief || current.settings.mission}</p>
        {work && <CommitRange batch={work} />}
        {work && <CorrectionLink project={p} items={work.corrections} />}
      </section>
      <WorkHistory project={p} />
    </div>
  );
}

export function ProjectInfo({ project: p }: { project: Project }) {
  return (
    <div className="project-settings">
      <details>
        <summary>Repository and agents</summary>
        <dl className="facts">
          <dt>Started from</dt>
          <dd>{p.source.kind === "new" ? "Scratch" : `${p.source.url}, branch ${p.source.base_branch}`}</dd>
          <dt>Work branch</dt>
          <dd>{p.source.work_branch}</dd>
          <dt>Folder</dt>
          <dd>
            <code>{p.folder}</code>
          </dd>
          <dt>Planner</dt>
          <dd>{p.agents.planner}</dd>
          <dt>Implementer</dt>
          <dd>{p.agents.implementer}</dd>
          <dt>Reviewer</dt>
          <dd>{p.agents.reviewer}</dd>
          <dt>Build reviews</dt>
          <dd>{p.build_reviewers.join(", ")}</dd>
        </dl>
      </details>
      <Details project={p} />
    </div>
  );
}

interface Edit {
  /** What the server had when the edit began. */
  from: string;
  to: string;
}

/** A field that shows what the server has until the user edits it. */
function useEdited(key: string, saved: string) {
  const [edit, setEdit, clear] = useDraft<Edit | null>(key, null);
  // Nothing to save: it was changed back, or the server already has it.
  const changed = edit !== null && edit.to !== edit.from && edit.to !== saved;
  // While the user is in the field, the text stays, so that live updates don't replace it.
  const settle = () => {
    if (edit && !changed) clear();
  };
  useEffect(settle, []); // only when the form opens
  return {
    value: edit?.to ?? saved,
    set: (to: string) => setEdit({ from: edit?.from ?? saved, to }),
    clear,
    settle,
    changed,
  };
}

/** The fields that can be edited. */
function Details({ project: p }: { project: Project }) {
  const name = useEdited(`draft:name:${p.id}`, p.name);
  const notes = useEdited(`draft:notes:${p.id}`, p.notes);
  const changed = name.changed || notes.changed;
  const update = useUpdateDetails(p.id);
  const fields = update.error instanceof ApiError ? update.error.fields : {};

  const submit = async (event: SubmitEvent) => {
    event.preventDefault();
    const change = { ...(name.changed && { name: name.value }), ...(notes.changed && { notes: notes.value }) };
    if (!(await update.run(change))) return;
    name.clear();
    notes.clear();
  };

  return (
    <details>
      <summary>Name and notes</summary>
      <form onSubmit={submit}>
        {/* Edits made while it is being saved would be lost. */}
        <fieldset className="form" disabled={update.pending}>
          {update.error && !fields["name"] && <ErrorNotice>{update.error.message}</ErrorNotice>}
          <Field label="Name" error={fields["name"]}>
            {(control) => (
              <input {...control} value={name.value} onChange={(e) => name.set(e.target.value)} onBlur={name.settle} />
            )}
          </Field>
          <Field label="Notes" hint="For you. Agents don't see them.">
            {(control) => (
              <textarea
                {...control}
                rows={5}
                value={notes.value}
                onChange={(e) => notes.set(e.target.value)}
                onBlur={notes.settle}
              />
            )}
          </Field>
          <div className="buttons">
            <button className="button" type="submit" disabled={!changed}>
              Save
            </button>
            <span className="quiet" role="status">
              {changed ? "Not saved yet" : update.done && "Saved"}
            </span>
          </div>
        </fieldset>
      </form>
    </details>
  );
}
