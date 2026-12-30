import { useEffect, type SubmitEvent } from "react";
import { Link } from "react-router";
import { ApiError } from "../api/client";
import { useUpdateDetails } from "../api/queries";
import type { Project } from "../api/types";
import { ReviewReport } from "./ProductReview";
import { ImprovementHistory } from "./improvement/ImprovementHistory";
import { Field } from "../components/Field";
import { ErrorNotice } from "../components/Notice";
import { useDraft } from "../draft";
import { tasksOfBuild } from "../status";
import { formatTime } from "../format";

function briefHeading(p: Project) {
  if (p.improvement && !p.builds.length) return "Repository assessment";
  if (p.improvement && p.phase === "completed" && p.accepted < p.builds.length) return "Last attempted brief";
  return p.builds.length > 1 ? "Current brief" : "Brief";
}

/** Whether the project's repo has the commits of a build. A rejected batch was only in the candidate. */
function inRepo(p: Project, build: Project["builds"][number]) {
  const decision = p.improvement?.batches.find(c => c.build === build.number)?.decision;
  return !!build.end_sha && decision !== "rejected" && decision !== "discarded";
}

export function Overview({ project: p }: { project: Project }) {
  const latest = p.builds.at(-1);
  return (
    <div className="overview">
      <section>
        <h2>{briefHeading(p)}</h2>
        <p className="text">{latest?.brief || p.improvement?.batches.at(-1)?.settings.mission}</p>
        {latest && inRepo(p, latest) && <CommitRange build={latest} />}
        {latest?.product_review && !p.allowed_actions.includes("product_review") && (
          <ReviewReport review={latest.product_review} />
        )}
      </section>
      <ImprovementHistory project={p} />
      {p.builds.length > 1 && (
        <section>
          <h2>Previous builds</h2>
          {p.builds.slice(0, -1).reverse().map((build) => {
            const firstTask = tasksOfBuild(p, build.number)[0]?.number;
            return (
              <details className="previous-build" key={build.number}>
                <summary>
                  Build {build.number} · {formatTime(build.finished_at!)} {p.improvement?.batches.find(c => c.build === build.number)?.decision}
                </summary>
                <p className="text">{build.brief}</p>
                {inRepo(p, build) && <CommitRange build={build} />}
                {build.product_review && <ReviewReport review={build.product_review} />}
                <div className="buttons">
                  {build.revision > (p.builds[build.number - 2]?.revision ?? 0) && <Link to={`/projects/${p.id}/design?revision=${build.revision}`}>Design revision {build.revision}</Link>}
                  {firstTask && <Link to={`/projects/${p.id}/tasks#build-${build.number}`}>
                    {firstTask === build.last_task ? `Task ${firstTask}` : `Tasks ${firstTask}–${build.last_task}`}
                  </Link>}
                  {build.pr_url && <a href={build.pr_url} target="_blank" rel="noreferrer">Pull request</a>}
                </div>
              </details>
            );
          })}
        </section>
      )}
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

function CommitRange({ build }: { build: Project["builds"][number] }) {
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
