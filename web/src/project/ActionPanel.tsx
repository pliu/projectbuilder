import { useState, type ReactNode } from "react";
import { Link, useMatch } from "react-router";
import { activity } from "../activity";
import { useLiftHold, type ProjectActions } from "../api/queries";
import type { ActionName, Project, Revision } from "../api/types";
import { ConfirmButton } from "../components/Confirm";
import { Elapsed } from "../components/Elapsed";
import { Field } from "../components/Field";
import { ErrorNotice } from "../components/Notice";
import { count, formatTime } from "../format";
import { isHeld, reviewIteration, status } from "../status";
import { useComments } from "./comments";
import { DeliveryResult } from "./work/DeliveryResult";
import { Decision, type ReviewActions } from "./Decision";
import { turnsPath } from "../routes";
import { OpenDefects } from "./OpenDefects";
import { QuestionForm } from "./QuestionForm";
import { ReviewerConcern } from "./ReviewerConcern";

interface Props {
  project: Project;
  actions: ReviewActions;
}

/** Says what happens now and offers what the user can do about it. */
export function ActionPanel({ project: p, actions }: Props) {
  const can = (name: ActionName) => p.allowed_actions.includes(name);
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
      if (p.allowed_operations.includes("approve_correction")) return (
        <Panel title="A design correction needs your decision" needsYou>
          <Link className="button button-primary" to={`/projects/${p.id}/design`}>Review design correction</Link>
        </Panel>
      );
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
              <p>The agent’s unfinished work is kept. When you resume, it continues where it stopped. Don’t change files in <code>candidate</code> meanwhile.</p>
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
      return p.phase === "cancelled" ? <Cancelled project={p} /> : <Completed project={p} />;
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
      <ReviewerConcern project={p} />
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

function Completed({ project: p }: { project: Project }) {
  const review = p.build_reviews.findLast(r => r.build === p.accepted);
  const issues = review?.status === "done_with_issues";
  // One with another reason failed for its open defects.
  const check = p.work.batches.find(b => p.accepted > 0 && b.build === p.accepted && b.verdict === "fail" && !b.reason);
  return (
    <Panel title={status(p).text}>
      {p.blank ? <p>Describe what to build.</p> : <DeliveryResult project={p} />}
      {issues && <OpenDefects review={review} />}
      {check && (
        <section>
          <h3>Failed final check of build {check.build}</h3>
          <p className="text">{check.evaluation}</p>
        </section>
      )}
    </Panel>
  );
}
