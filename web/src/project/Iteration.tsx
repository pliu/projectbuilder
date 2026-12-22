import { turnsPath } from "../routes";
import { Link } from "react-router";
import { maxIterations, type Finding, type Iteration, type Run } from "../api/types";
import { Markdown } from "../components/Markdown";
import { count, runCost, runTime } from "../format";
import { ResponseNote } from "./ResponseNote";

/** The time and cost of a turn, with a link to the rest. */
export function TurnLink({ projectId, run }: { projectId: string; run: Run }) {
  return (
    <span className="quiet">
      {run.agent}, {runTime(run)}, {runCost(run)} <Link to={turnsPath(projectId, run.id)}>Turn</Link>
    </span>
  );
}

interface Props {
  projectId: string;
  iteration: Iteration;
  /** All iterations of the task, or more. */
  all: Iteration[];
  /** Whether the task is finished. */
  finished: boolean;
}

/** What the implementer did, what the reviewer found, and the responses. */
export function IterationView({ projectId, iteration: it, all, finished }: Props) {
  // Task responses start the next iteration. Build responses end this round.
  const build = it.after_task > 0;
  const next = build ? undefined : all.find((o) => o.task === it.task && o.stage === it.stage && o.iteration === it.iteration + 1);
  const final = finished || (!build && it.iteration >= maxIterations[it.stage] && !next);
  const implementation = it.implementer && (
    <section>
      <h4>{build ? "Implementer response" : "Implementer"}</h4>
      <TurnLink projectId={projectId} run={it.implementer} />
      <Markdown text={it.implementer.summary} />
    </section>
  );
  return (
    <div className="iteration">
      {!build && implementation}
      {it.reviewer && (
        <section>
          <h4>{it.review_complete
            ? "Reviewer: " + (it.findings.length === 0 ? "nothing found" : count(it.findings.length, "finding"))
            : "Review incomplete · " + count(1 + it.additional_reviewers.length, "report") + " received"}</h4>
          {[it.reviewer, ...it.additional_reviewers].map((r, i) => (
            <div key={r.id}>
              <TurnLink projectId={projectId} run={r} />
              {(i === 0 || it.after_task > 0) && <Markdown text={r.summary} />}
            </div>
          ))}
          {it.findings.length > 0 && (
            <ul className="comments">
              {it.findings.map((f) => (
                <FindingView key={f.id} finding={f} final={final} />
              ))}
            </ul>
          )}
          {next?.implementer && it.findings.some((f) => f.response_action !== "") && (
            <p>
              Responses in iteration {next.iteration}: <TurnLink projectId={projectId} run={next.implementer} />
            </p>
          )}
        </section>
      )}
      {build && implementation}
    </div>
  );
}

/** Follows the text before it, such as " in main.go:12". */
export function FindingLocation({ finding: f }: { finding: Pick<Finding, "file" | "line"> }) {
  if (!f.file) return null;
  return (
    <>
      {" in "}
      <code>{f.line > 0 ? `${f.file}:${f.line}` : f.file}</code>
    </>
  );
}

function FindingView({ finding: f, final }: { finding: Finding; final: boolean }) {
  return (
    <li>
      <p className="comment-subject">{f.title}</p>
      <p className="quiet">
        {f.kind === "defect" ? "Defect" : "Cleanup, optional"}
        <FindingLocation finding={f} />
      </p>
      <Markdown text={f.body} />
      <ResponseNote to={f}>
        <p className="response quiet">{final ? "Still open" : "No response yet"}</p>
      </ResponseNote>
    </li>
  );
}
