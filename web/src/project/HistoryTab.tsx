import { useMemo } from "react";
import { Link, useSearchParams } from "react-router";
import { useHistory, useRuns } from "../api/queries";
import type { HistoryEntry, Iteration, Project, Revision, Round, Run } from "../api/types";
import { ErrorNotice, Loading } from "../components/Notice";
import { formatTime } from "../format";
import { CommentList } from "./CommentList";
import { designPath } from "./DesignTab";
import { IterationView, TurnLink } from "./Iteration";

const groups = {
  planning: "Planning",
  review: "Design review",
  implementation: "Implementation",
  retries: "Retries",
} as const;
type Group = keyof typeof groups;

function groupOf(e: HistoryEntry): Group {
  if (e.round) return "planning";
  if (e.revision) return "review";
  return e.iteration ? "implementation" : "retries";
}

/** An entry with the planner's turn it came from. */
interface Item {
  entry: HistoryEntry;
  planner: Run | undefined;
}

/** Each successful planning turn made one question round or one revision, in order. */
function withPlanner(history: HistoryEntry[], runs: Run[]): Item[] {
  const turns = runs.filter((r) => r.kind === "plan" && r.status === "succeeded").reverse();
  let next = 0;
  return history.map((entry) => ({ entry, planner: entry.round || entry.revision ? turns[next++] : undefined }));
}

/** Entries of the same kind that follow each other. */
function sections(items: Item[]): { group: Group; items: Item[] }[] {
  const out: { group: Group; items: Item[] }[] = [];
  for (const item of items) {
    const group = groupOf(item.entry);
    const last = out.at(-1);
    if (last?.group === group) last.items.push(item);
    else out.push({ group, items: [item] });
  }
  return out;
}

export function HistoryTab({ project: p }: { project: Project }) {
  const history = useHistory(p.id);
  const runs = useRuns(p.id);
  const [query, setQuery] = useSearchParams();
  const shown = query.get("show") ?? "";

  const all = useMemo(() => withPlanner(history.data ?? [], runs.data ?? []), [history.data, runs.data]);
  const iterations = useMemo(() => all.flatMap(({ entry }) => entry.iteration ?? []), [all]);
  if (!history.data) return <Loading error={history.error} />;
  if (all.length === 0) return <p>Questions, reviews and their answers appear here.</p>;

  const matches = ({ entry }: Item) =>
    shown === "" || shown === groupOf(entry) || (entry.iteration !== null && shown === `task-${entry.iteration.task}`);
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
          {p.tasks.map((t) => (
            <option key={t.number} value={`task-${t.number}`}>
              Task {t.number}: {t.title}
            </option>
          ))}
        </select>
      </label>
      {runs.error && <ErrorNotice>The planner's turns can't be shown: {runs.error.message}</ErrorNotice>}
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
  item: Item;
  all: Item[];
  iterations: Iteration[];
}

function Entry({ project: p, item: { entry, planner }, all, iterations }: EntryProps) {
  const { round, revision, iteration, event } = entry;
  const finished = iteration && p.tasks.some((t) => t.number === iteration.task && t.finished_at);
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
  if (iteration) return `Task ${iteration.task}, ${iteration.task_title}: ${iteration.stage}, iteration ${iteration.iteration}`;
  return event?.type === "failed" ? "Stopped by a problem" : "Retried";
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

function RevisionView({ project: p, revision: r, all }: { project: Project; revision: Revision; all: Item[] }) {
  // A link to the latest revision leads to the next one once there is one.
  const path = (revision: number, document = "") =>
    designPath(p.id, document, revision === p.revisions.at(-1)?.number ? undefined : revision);
  const answer = r.comments.find((c) => c.response_revision > 0)?.response_revision;
  const planner = all.find(({ entry }) => entry.revision?.number === answer)?.planner;
  return (
    <>
      <p className="text">{r.summary}</p>
      <p>
        <Link to={path(r.number)}>Read revision {r.number}</Link>
      </p>
      {r.comments.length > 0 && (
        <CommentList
          comments={r.comments}
          subject={(c) => (c.document ? <Link to={path(r.number, c.document)}>{c.document}</Link> : "The design as a whole")}
        />
      )}
      {answer && (
        <p>
          Responses in <Link to={path(answer)}>revision {answer}</Link>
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
