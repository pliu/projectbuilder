import { useState, type ReactNode } from "react";
import { Link, useMatch } from "react-router";
import { activity } from "../activity";
import { useLiftHold, type ProjectActions } from "../api/queries";
import type { ActionName, Project, Revision } from "../api/types";
import { ConfirmButton } from "../components/Confirm";
import { Elapsed } from "../components/Elapsed";
import { Field } from "../components/Field";
import { Markdown } from "../components/Markdown";
import { ErrorNotice } from "../components/Notice";
import { useDraft } from "../draft";
import { count, formatTime } from "../format";
import { isHeld, reviewIteration } from "../status";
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
        <Panel title={`Parallel ${run.stage} review of build ${run.build}, ${reviewIteration(run.stage, run.iteration, true)}`}>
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
          {p.current_runs.filter(isHeld).map((r) => <LiftHold key={r.id} agent={r.agent} />)}
        </Panel>
      );
      return (
        <Panel title={activity(p)}>
          {isHeld(run) && (
            <>
              <p>Work continues at {formatTime(run.not_before)}.</p>
              <LiftHold key={run.id} agent={run.agent} />
            </>
          )}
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
          {can("discard_work") ? (
            <>
              <p>The agent’s unfinished work is kept. When you resume, it continues where it stopped. Don’t change files in the checkout meanwhile.</p>
              <ConfirmButton
                key={p.version}
                label="Discard unfinished work"
                disabled={actions.pending}
                question="Discard what the agent has done in this turn? Its files are reset, and the turn starts over in a new session when you resume."
                confirm="Discard it"
                refuse="Keep it"
                onConfirm={() => void actions.run("discard_work", { version: p.version })}
              />
            </>
          ) : (
            <p>Resume to continue.</p>
          )}
        </Panel>
      );
    case "finished":
      return p.phase === "cancelled" ? <Cancelled project={p} /> : <Completed project={p} actions={actions} />;
  }
}

/** Ends the wait for a usage limit that has been reset early. */
function LiftHold({ agent }: { agent: string }) {
  const { mutate, isPending, error } = useLiftHold(agent);
  return (
    <div>
      {error && <ErrorNotice>{error.message}</ErrorNotice>}
      <p>
        <button type="button" className="button" disabled={isPending} onClick={() => mutate()}>
          Continue {agent} now
        </button>
      </p>
      <p className="quiet">
        Use this if the usage limit of {agent} has been reset early. It applies to all projects. If the limit still holds, {agent} waits again.
      </p>
    </div>
  );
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
  const review = p.build_reviews.findLast(r => r.build === p.accepted);
  const issues = review?.status === "done_with_issues";
  return (
    <Panel title={issues ? "Completed with open issues" : "Completed"}>
      <Result project={p} />
      {issues && <OpenDefects review={review} />}
      {p.allowed_actions.includes("continue") && <ContinueBuild project={p} actions={actions} />}
    </Panel>
  );
}

function ContinueBuild({ project: p, actions }: Props) {
  const revision = p.revisions.at(-1)?.number ?? 0;
  const [brief, setBrief, clear] = useDraft(`draft:continue:${p.id}:${p.accepted}`, "");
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
              {p.delivery.kind === "pull_request" && (p.improvement?.unpublished.length
                ? " This build will stay local until you publish the pending changes."
                : " Delivery will push to this branch and update its open pull request or open a new one.")}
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
