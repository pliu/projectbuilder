import { useState, type ReactNode } from "react";
import { Link, useMatch } from "react-router";
import { activity } from "../activity";
import type { ProjectActions } from "../api/queries";
import type { Project, Revision } from "../api/types";
import { Elapsed } from "../components/Elapsed";
import { Field } from "../components/Field";
import { Markdown } from "../components/Markdown";
import { count, formatTime } from "../format";
import { isHeld } from "../status";
import { useComments } from "./comments";
import { Decision } from "./Decision";
import { OpenDefects } from "./OpenDefects";
import { QuestionForm } from "./QuestionForm";

interface Props {
  project: Project;
  actions: ProjectActions;
}

/** Says what happens now and offers what the user can do about it. */
export function ActionPanel({ project: p, actions }: Props) {
  const can = (name: Project["allowed_actions"][number]) => p.allowed_actions.includes(name);
  const round = p.rounds.at(-1);
  if (can("answers") && round) {
    return (
      <Panel title={count(round.questions.length, "question") + " for you"} needsYou>
        <p>The planner continues when you send the answers. It decides whatever you leave blank.</p>
        <QuestionForm projectId={p.id} round={round} actions={actions} />
      </Panel>
    );
  }
  switch (p.run_state) {
    case "waiting":
      return <Review project={p} actions={actions} />;
    case "failed":
      return (
        <Panel title="Stopped by a problem" needsYou>
          <p className="problem">{p.error}</p>
          {can("retry") && <RetryForm actions={actions} />}
        </Panel>
      );
    case "active": {
      const run = p.current_run;
      return (
        <Panel title={activity(p)}>
          {isHeld(run) && <p>Work continues at {formatTime(run.not_before)}.</p>}
          {run?.status === "running" && run.started_at && (
            <p>
              {run.agent}, <Elapsed since={run.started_at} />{" "}
              <a href={`/api/runs/${run.id}/log`} target="_blank" rel="noreferrer">
                Log
              </a>
            </p>
          )}
        </Panel>
      );
    }
    case "paused":
      return (
        <Panel title="Paused">
          <p>Nothing happens until you resume. A turn that was cut off starts again from its beginning.</p>
        </Panel>
      );
    case "finished":
      return p.phase === "cancelled" ? <Cancelled project={p} /> : <Completed project={p} />;
  }
}

function Panel({ title, needsYou, children }: { title: string; needsYou?: boolean; children?: ReactNode }) {
  return (
    <section className={needsYou ? "panel panel-needs-you" : "panel"} aria-labelledby="panel-title">
      <h2 id="panel-title" aria-live="polite">
        {title}
      </h2>
      {children}
    </section>
  );
}

function Review({ project: p, actions }: Props) {
  const latest = p.revisions.at(-1)!;
  const reading = useMatch("/projects/:id/design") !== null; // where the decision stays in view
  return (
    <Panel title={`Review revision ${latest.number}`} needsYou>
      <p>Read the design, then approve it or ask for changes.</p>
      {!reading && (
        <>
          <p>
            <Link className="button button-primary" to={`/projects/${p.id}/design`}>
              Open the design
            </Link>
          </p>
          <ReviewDecision key={latest.number} project={p} actions={actions} latest={latest} />
        </>
      )}
    </Panel>
  );
}

function ReviewDecision({ project: p, actions, latest }: Props & { latest: Revision }) {
  const comments = useComments(p.id, p.revisions, latest);
  return <Decision revision={latest} comments={comments} actions={actions} />;
}

function RetryForm({ actions }: { actions: ProjectActions }) {
  const [guidance, setGuidance] = useState("");
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        void actions.run("retry", { guidance });
      }}
    >
      <fieldset className="form" disabled={actions.pending}>
        <Field label="Guidance (optional)" hint="Added to the instructions for the next attempt">
          {(control) => <textarea {...control} rows={3} value={guidance} onChange={(e) => setGuidance(e.target.value)} />}
        </Field>
        <div>
          <button className="button button-primary" type="submit">
            Retry
          </button>
        </div>
      </fieldset>
    </form>
  );
}

function Cancelled({ project: p }: { project: Project }) {
  return (
    <Panel title="Cancelled">
      <p>
        Everything done so far is kept in <code>{p.folder}</code>.
      </p>
    </Panel>
  );
}

function Completed({ project: p }: { project: Project }) {
  const issues = p.tasks.filter((t) => t.status === "done_with_issues");
  return (
    <Panel title={issues.length > 0 ? "Completed with open issues" : "Completed"}>
      <Result project={p} />
      {issues.length > 0 && (
        <>
          <h3>Open issues</h3>
          <ul>
            {issues.map((t) => (
              <OpenDefects key={t.number} projectId={p.id} task={t} />
            ))}
          </ul>
        </>
      )}
    </Panel>
  );
}

function Result({ project: p }: { project: Project }) {
  const { delivery, source } = p;
  const place = (
    <p>
      The work is on the branch <code>{source.work_branch}</code> in <code>{p.folder}/repo</code>.
    </p>
  );
  switch (delivery.kind) {
    case "pull_request":
      return (
        <p>
          <a href={delivery.pr_url} target="_blank" rel="noreferrer">
            Open the pull request
          </a>
        </p>
      );
    case "dry_run":
      return (
        <>
          <p>This was a dry run with simulated agents. Nothing was pushed.</p>
          {place}
          <details>
            <summary>The pull request that would have been opened</summary>
            <h3>{delivery.pr_title}</h3>
            <Markdown text={delivery.pr_body} />
          </details>
        </>
      );
    default:
      return place;
  }
}
