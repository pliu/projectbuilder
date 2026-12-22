import { useState, type ReactNode } from "react";
import { Link, useMatch } from "react-router";
import { activity } from "../activity";
import type { ProjectActions } from "../api/queries";
import type { ActionName, Project, Revision } from "../api/types";
import { Elapsed } from "../components/Elapsed";
import { Field } from "../components/Field";
import { Markdown } from "../components/Markdown";
import { useDraft } from "../draft";
import { count, formatTime } from "../format";
import { currentTasks, isHeld, reviewIteration } from "../status";
import { useComments } from "./comments";
import { Decision, type ReviewActions } from "./Decision";
import { turnsPath } from "../routes";
import { OpenDefects } from "./OpenDefects";
import { ReviewDecision as ProductDecision } from "./ProductReview";
import { QuestionForm } from "./QuestionForm";

interface Props {
  project: Project;
  actions: ReviewActions;
}

/** Says what happens now and offers what the user can do about it. */
export function ActionPanel({ project: p, actions }: Props) {
  const can = (name: ActionName) => p.allowed_actions.includes(name);
  const round = p.rounds.at(-1);
  const review = p.builds.at(-1)?.product_review;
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
      if (can("product_review") && review) {
        return (
          <Panel title="Review the finished product" needsYou>
            <ProductDecision key={p.version} project={p} review={review} actions={actions} />
          </Panel>
        );
      }
      if (!can("approve")) return null;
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
      if (p.current_runs.length > 1 && run?.stage) return (
        <Panel title={`Parallel ${run.stage} review of ${run.task ? `task ${run.task}` : `build ${run.build}`}, ${reviewIteration(run.stage, run.iteration, run.task === 0)}`}>
          <div className="reviewers">
            {p.current_runs.map(r => (
              <Link key={r.id} to={turnsPath(p.id, r.id)} aria-label={`${r.agent} log`}>
                <strong>{r.agent}</strong>
                <span>{isHeld(r) ? "Waiting until " + formatTime(r.not_before)
                  : r.status === "running" && r.started_at ? <Elapsed since={r.started_at} /> : "Queued"}</span>
                <span>Log →</span>
              </Link>
            ))}
          </div>
        </Panel>
      );
      return (
        <Panel title={activity(p)}>
          {isHeld(run) && <p>Work continues at {formatTime(run.not_before)}.</p>}
          {run?.status === "running" && run.started_at && (
            <p>
              {run.agent}, <Elapsed since={run.started_at} /> <Link to={turnsPath(p.id, run.id)}>Log</Link>
            </p>
          )}
        </Panel>
      );
    }
    case "paused":
      return (
        <Panel title="Paused">
          <p>When you resume, an interrupted turn starts again from the beginning.</p>
        </Panel>
      );
    case "finished":
      return p.phase === "cancelled" ? <Cancelled project={p} /> : <Completed project={p} actions={actions} />;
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
  const comments = useComments(p.id, p.revisions, latest, p.builds);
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
        Saved work is kept in <code>{p.folder}</code>.
      </p>
    </Panel>
  );
}

function Completed({ project: p, actions }: Props) {
  const tasks = p.improvement ? p.tasks.filter(t => t.build === p.accepted) : currentTasks(p);
  const review = p.build_reviews.find(r => r.after_task === tasks.at(-1)?.number && r.finished_at);
  const issues = (review ? [review] : tasks).filter(t => t.status === "done_with_issues");
  return (
    <Panel title={issues.length > 0 ? "Completed with open issues" : "Completed"}>
      <Result project={p} />
      {issues.length > 0 && (
        <>
          <h3>Open issues</h3>
          <ul>
            {issues.map((t) => (
              <OpenDefects key={t.number} task={t} />
            ))}
          </ul>
        </>
      )}
      {p.allowed_actions.includes("continue") && <ContinueBuild project={p} actions={actions} />}
    </Panel>
  );
}

function ContinueBuild({ project: p, actions }: Props) {
  const revision = p.revisions.at(-1)?.number ?? 0;
  const [brief, setBrief, clear] = useDraft(`draft:continue:${p.id}:${revision}`, "");
  const [open, setOpen] = useState(Boolean(brief));
  if (!open) {
    return (
      <button className="button button-primary" type="button" onClick={() => setOpen(true)}>
        Continue building
      </button>
    );
  }
  return (
    <form
      onSubmit={async (event) => {
        event.preventDefault();
        if (brief.trim() && (await actions.run("continue", { revision, brief }))) clear();
      }}
    >
      <fieldset className="form" disabled={actions.pending}>
        <Field
          label="What should change next?"
          hint={
            <>
              The same agents will plan changes on <code>{p.source.work_branch}</code>. You’ll review the design before implementation.
              {p.delivery.kind === "pull_request" && " Delivery will push to this branch and update its open pull request or open a new one."}
              {p.delivery.kind === "dry_run" && " This is still a dry run. Nothing will be pushed."}
            </>
          }
        >
          {(control) => (
            <textarea {...control} rows={4} value={brief} onChange={(e) => setBrief(e.target.value)} />
          )}
        </Field>
        <div className="buttons">
          <button className="button button-primary" type="submit" disabled={!brief.trim()}>
            {actions.pending ? "Starting…" : "Start next build"}
          </button>
          <button className="button" type="button" onClick={() => setOpen(false)}>
            Close
          </button>
        </div>
      </fieldset>
    </form>
  );
}

function Result({ project: p }: { project: Project }) {
  const { delivery, source } = p;
  const place = (
    <p>
      The work is on the branch <code>{source.work_branch}</code> in <code>{p.folder}/repo</code>.
    </p>
  );
  if (p.improvement && !delivery.pr_body && !delivery.pr_url) return place;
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
