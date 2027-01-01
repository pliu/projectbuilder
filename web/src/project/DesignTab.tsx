import { Corrections, corrections, currentEdits } from "./Corrections";
import { designPath } from "../routes";
import { useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { useDesign } from "../api/queries";
import type { Project, Revision } from "../api/types";
import { Markdown } from "../components/Markdown";
import { Loading } from "../components/Notice";
import { readDraft, useDraft } from "../draft";
import { count, formatTime } from "../format";
import { CommentBoxes } from "./CommentBoxes";
import { CommentList } from "./CommentList";
import { useComments, type Comments } from "./comments";
import { Decision, type ReviewActions } from "./Decision";
import { ReviewerConcern } from "./ReviewerConcern";

interface Props {
  project: Project;
  actions: ReviewActions;
}

export function DesignTab({ project, actions }: Props) {
  const latest = project.revisions.at(-1);
  return latest ? <Design project={project} actions={actions} latest={latest} /> : <p>There is no design yet.</p>;
}

function Design({ project: p, actions, latest }: Props & { latest: Revision }) {
  const [query] = useSearchParams();
  const comments = useComments(p.id, p.revisions, latest, p.builds);
  const seenKey = `seen:${p.id}`;
  const [seen, setSeen] = useDraft(seenKey, 0);
  useEffect(() => {
    if (seen === 0) setSeen(latest.number); // opened for the first time
  }, [seen, setSeen, latest.number]);
  // Another tab may have shown a newer one.
  const dismiss = () => setSeen(Math.max(latest.number, readDraft<number>(seenKey) ?? 0));

  const asked = p.revisions.find((r) => String(r.number) === query.get("revision"));
  const revision = asked ?? latest;
  const document = revision.documents.find((d) => d.path === query.get("document")) ?? revision.documents[0];
  const items = corrections(p).filter(c => c.revision === revision.number);
  const edits = currentEdits(items);
  const original = query.get("view") === "original";
  const reviewing = revision === latest && p.allowed_actions.includes("approve");
  const counted = [...revision.comments, ...(reviewing ? comments.unsent : [])];

  return (
    <div className="design">
      {revision !== latest && p.allowed_actions.includes("approve") && (
        <div className="notice" role="status">
          This is an older revision. <Link to={designPath(p, "", latest.number)}>Revision {latest.number}</Link> is waiting for your review.
        </div>
      )}
      {revision === latest && seen > 0 && latest.number > seen && (
        <div className="notice" role="status">
          Revision {latest.number} has replaced revision {seen}.{" "}
          {comments.all.length > 0 && "Your unsent comments were kept. "}
          <button type="button" className="link" onClick={dismiss}>
            Dismiss
          </button>
        </div>
      )}
      <nav className="design-nav" aria-label="Design">
        <RevisionPicker project={p} revision={revision} latest={latest} />
        {edits.size > 0 && (
          <nav className="design-versions" aria-label="Design version">
            <Link aria-current={!original ? "page" : undefined} to={designPath(p, document?.path ?? "", revision.number)}>Current design</Link>
            <Link aria-current={original ? "page" : undefined} to={designPath(p, document?.path ?? "", revision.number, true)}>Originally approved</Link>
          </nav>
        )}
        <ul>
          {revision.documents.map((d) => (
            <li key={d.path}>
              <Link to={designPath(p, d.path, revision.number, original)} aria-current={d === document ? "page" : undefined}>
                {d.title}
              </Link>
              <CommentCount count={counted.filter((c) => c.document === d.path).length} />
            </li>
          ))}
        </ul>
      </nav>
      <div className="design-body">
        {reviewing && <ReviewerConcern project={p} />}
        <Corrections project={p} items={items} actions={actions} selected={query.get("correction")} />
        <Summary project={p} revision={revision} />
        {document && (
          <DocumentView
            key={`${revision.number} ${document.path}`}
            project={p}
            revision={revision}
            path={document.path}
            original={original}
            checkpoint={original ? undefined : edits.get(document.path)?.checkpoint}
            comments={reviewing ? comments : undefined}
            sending={actions.pending}
          />
        )}
        {reviewing && (
          <section className="whole-design">
            <h2>The design as a whole</h2>
            <CommentBoxes comments={comments} document="" label="Comment on the whole design" disabled={actions.pending} />
          </section>
        )}
      </div>
      {reviewing && (
        <div className="review-bar">
          <Decision key={revision.number} revision={revision} comments={comments} actions={actions} />
        </div>
      )}
    </div>
  );
}

function CommentCount({ count: n }: { count: number }) {
  return n > 0 && <span className="comment-count">{count(n, "comment")}</span>;
}

const decisions = { pending: "waiting for review", approved: "approved", changes_requested: "changes requested" };

function RevisionPicker({ project: p, revision, latest }: { project: Project; revision: Revision; latest: Revision }) {
  const [, setQuery] = useSearchParams();
  return (
    <label className="field">
      Revision
      <select
        value={revision.number}
        onChange={(e) => setQuery(Number(e.target.value) === latest.number ? {} : { revision: e.target.value })}
      >
        {[...p.revisions].reverse().map((r) => (
          <option key={r.number} value={r.number}>
            {r.number}, {r.decision === "pending" && (r !== latest || p.phase !== "approval") ? "not decided" : decisions[r.decision]}
          </option>
        ))}
      </select>
    </label>
  );
}

/** What the planner says about the revision, starting with the comments it answers. */
function Summary({ project: p, revision }: Pick<DocumentProps, "project" | "revision">) {
  const answered = p.revisions.find((r) => r.number === revision.number - 1)?.comments.filter(c => c.response_revision === revision.number) ?? [];
  const whole = revision.comments.filter((c) => c.document === "");
  return (
    <>
      {answered.length > 0 && (
        <section>
          <h2>Responses to your comments on revision {revision.number - 1}</h2>
          <CommentList
            comments={answered}
            subject={(c) => {
              if (c.document === "") return "The design as a whole";
              const now = revision.documents.find((d) => d.path === c.document);
              if (!now) {
                return (
                  <>
                    <Link to={designPath(p, c.document, revision.number - 1)}>{c.document}</Link> (no longer part of the design)
                  </>
                );
              }
              return <Link to={designPath(p, now.path, revision.number)}>{now.title}</Link>;
            }}
          />
        </section>
      )}
      <section>
        <h2>Revision {revision.number}</h2>
        <p className="quiet">
          {formatTime(revision.created_at)}
          {revision.decided_at && `, ${decisions[revision.decision]} by ${revision.decided_by} at ${formatTime(revision.decided_at)}`}
        </p>
        <p className="text">{revision.summary}</p>
        {whole.length > 0 && (
          <>
            <h3>Comments on the whole design</h3>
            <CommentList comments={whole} />
          </>
        )}
      </section>
    </>
  );
}

/** The path that a link in a document leads to, if it stays within the design. */
function linkedPath(from: string, href: string): string | undefined {
  try {
    const base = new URL(from, "http://design/");
    const target = new URL(href, base);
    return target.host === base.host ? decodeURIComponent(target.pathname.slice(1)) : undefined;
  } catch {
    return undefined; // not an address
  }
}

interface DocumentProps {
  project: Project;
  revision: Revision;
  path: string;
  original: boolean;
  checkpoint: string | undefined;
  comments: Comments | undefined; // if they can be changed
  sending: boolean;
}

function DocumentView({ project: p, revision, path, comments, sending, original, checkpoint }: DocumentProps) {
  const index = revision.documents.findIndex((d) => d.path === path);
  const { data: text, error } = useDesign(p.id, revision.number, path, checkpoint ? undefined : revision.hashes[index], checkpoint);
  const [diagramComments, setDiagramComments] = useState(0);
  const sent = revision.comments.filter((c) => c.document === path);

  const resolve = (href: string) => {
    const linked = linkedPath(path, href);
    return linked && revision.documents.some((d) => d.path === linked) ? designPath(p, linked, revision.number, original) : undefined;
  };
  const commentOnDiagram =
    comments && !sending
      ? (message: string) => {
          const others = comments.unsent.filter((c) => c.document === path);
          comments.replace(path, [...others, { document: path, body: message }]);
          setDiagramComments((n) => n + 1);
        }
      : undefined;

  return (
    <article>
      {text === undefined ? (
        <Loading error={error} />
      ) : (
        <Markdown id="doc" text={text} resolve={resolve} onDiagramError={commentOnDiagram} />
      )}
      {sent.length > 0 && (
        <section>
          <h2>Comments on this document</h2>
          <CommentList comments={sent} />
        </section>
      )}
      {comments && (
        <CommentBoxes
          comments={comments}
          document={path}
          label="Comment on this document"
          disabled={sending}
          focus={diagramComments}
        />
      )}
    </article>
  );
}
