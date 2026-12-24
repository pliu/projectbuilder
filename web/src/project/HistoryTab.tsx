import { Link, useSearchParams } from "react-router";
import { useHistory } from "../api/queries";
import type { HistoryEntry, Iteration, Project, Revision, Round } from "../api/types";
import { Loading } from "../components/Notice";
import { formatTime } from "../format";
import { iterationName } from "../status";
import { CommentList } from "./CommentList";
import { designPath } from "../routes";
import { IterationView, TurnLink } from "./Iteration";

const groups = {
  planning: "Planning",
  review: "Design review",
  implementation: "Implementation",
  builds: "Build reviews",
  retries: "Retries",
} as const;
type Group = keyof typeof groups;

function groupOf(e: HistoryEntry): Group {
  if (e.round) return "planning";
  if (e.revision) return "review";
  if (e.iteration?.after_task) return "builds";
  return e.iteration ? "implementation" : "retries";
}

/** Entries of the same kind that follow each other. */
function sections(items: HistoryEntry[]): { group: Group; items: HistoryEntry[] }[] {
  const out: { group: Group; items: HistoryEntry[] }[] = [];
  for (const item of items) {
    const group = groupOf(item);
    const last = out.at(-1);
    if (last?.group === group) last.items.push(item);
    else out.push({ group, items: [item] });
  }
  return out;
}

export function HistoryTab({ project: p }: { project: Project }) {
  const history = useHistory(p.id);
  const [query, setQuery] = useSearchParams();
  const shown = query.get("show") ?? "";

  if (!history.data) return <Loading error={history.error} />;
  if (history.data.length === 0) return <p>Questions, reviews and their answers appear here.</p>;
  const all = history.data;
  const iterations = history.data.flatMap((entry) => entry.iteration ?? []);

  const matches = (entry: HistoryEntry) =>
    shown === "" || shown === groupOf(entry) || shown === `build-review-${entry.iteration?.after_task}` || shown === `task-${entry.iteration?.task ?? entry.event?.task}`;
  return (
    <div className="history">
      <label className="field filter">
        Show
        <select value={shown} onChange={(e) => setQuery(e.target.value ? { show: e.target.value } : {})}>
          <option value="">Everything</option>
          {Object.entries(groups).map(([group, name]) => (
            <option key={group} value={group}>
              {name}
            </option>
          ))}
          {p.build_reviews.map((r) => (
            <option key={r.after_task} value={`build-review-${r.after_task}`}>Build {r.build} review after task {r.after_task}</option>
          ))}
          {p.tasks.map((t) => (
            <option key={t.number} value={`task-${t.number}`}>
              Task {t.number}: {t.title}
            </option>
          ))}
        </select>
      </label>
      {sections(all.filter(matches)).map((s, i) => (
        // A new choice starts with everything open.
        <details key={`${shown} ${i}`} open>
          <summary>
            <h2>{groups[s.group]}</h2>
          </summary>
          {s.items.map((item, j) => (
            <Entry key={j} project={p} item={item} all={all} iterations={iterations} />
          ))}
        </details>
      ))}
    </div>
  );
}

interface EntryProps {
  project: Project;
  item: HistoryEntry;
  all: HistoryEntry[];
  iterations: Iteration[];
}

function Entry({ project: p, item: entry, all, iterations }: EntryProps) {
  const { round, revision, iteration, event, planner } = entry;
  const finished = iteration && (iteration.after_task
    ? p.build_reviews.some(r => r.after_task === iteration.after_task && r.finished_at)
    : p.tasks.some(t => t.number === iteration.task && t.finished_at));
  return (
    <section className="entry">
      <h3>{title(entry)}</h3>
      <p className="quiet">
        <time dateTime={entry.at}>{formatTime(entry.at)}</time>
      </p>
      {planner && <TurnLink projectId={p.id} run={planner} />}
      {round && <RoundView round={round} />}
      {revision && <RevisionView project={p} revision={revision} all={all} />}
      {iteration && <IterationView projectId={p.id} iteration={iteration} all={iterations} finished={Boolean(finished)} />}
      {event && <p className="text">{event.message}</p>}
    </section>
  );
}

function title({ round, revision, iteration, event }: HistoryEntry): string {
  if (round) return `Questions, round ${round.number}`;
  if (revision) return `Design revision ${revision.number}`;
  if (iteration?.after_task) return `Full ${iteration.stage} review of ${iteration.task_title} after task ${iteration.after_task}, round ${iteration.iteration}`;
  if (iteration) return `Task ${iteration.task}, ${iteration.task_title}: ${iteration.stage}, ${iterationName(iteration.stage, iteration.iteration)}`;
  return (event?.type === "failed" ? "Stopped by a problem" : "Retried") + (event?.task ? ` (task ${event.task})` : "");
}

function RoundView({ round }: { round: Round }) {
  return (
    <dl className="answers">
      {round.questions.map((q) => (
        <div key={q.id}>
          <dt>{q.text}</dt>
          <dd className="text">{q.answer || <span className="quiet">{round.answered_at ? "Left to the planner" : "Not answered yet"}</span>}</dd>
        </div>
      ))}
    </dl>
  );
}

function RevisionView({ project: p, revision: r, all }: { project: Project; revision: Revision; all: HistoryEntry[] }) {
  const answer = r.comments.find((c) => c.response_revision > 0)?.response_revision;
  const planner = all.find((entry) => entry.revision?.number === answer)?.planner;
  return (
    <>
      <p className="text">{r.summary}</p>
      <p>
        <Link to={designPath(p, "", r.number)}>Read revision {r.number}</Link>
      </p>
      {r.comments.length > 0 && (
        <CommentList
          comments={r.comments}
          subject={(c) => (c.document ? <Link to={designPath(p, c.document, r.number)}>{c.document}</Link> : "The design as a whole")}
        />
      )}
      {answer && (
        <p>
          Responses in <Link to={designPath(p, "", answer)}>revision {answer}</Link>
          {planner && (
            <>
              : <TurnLink projectId={p.id} run={planner} />
            </>
          )}
        </p>
      )}
      {r.decided_at && (
        <p>
          {r.decision === "approved" ? "Approved" : "Changes requested"} by {r.decided_by} at {formatTime(r.decided_at)}
        </p>
      )}
    </>
  );
}
