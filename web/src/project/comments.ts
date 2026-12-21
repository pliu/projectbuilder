import { useEffect } from "react";
import type { Build, CommentRequest, Revision } from "../api/types";
import { readDraft, useDraft } from "../draft";

/** Comments that have not been sent. An empty document means the whole design. */
interface Draft {
  /** The latest revision when they were last edited. */
  revision: number;
  comments: CommentRequest[];
}

export const hasText = (c: CommentRequest) => c.body.trim() !== "";

/** Moves comments on documents that a revision no longer has to the design as a whole. */
function adapt(comments: CommentRequest[], revision: Revision): CommentRequest[] {
  const has = (document = "") => document === "" || revision.documents.some((d) => d.path === document);
  return comments.flatMap((c) => {
    if (has(c.document)) return c;
    return hasText(c) ? { document: "", body: `About ${c.document}: ${c.body}` } : [];
  });
}

/** Leaves out the comments that the server got with a revision. Each one there accounts
 * for one here, because the same comment can be made twice. */
function withoutSent(comments: CommentRequest[], revision: Revision): CommentRequest[] {
  const sent = [...revision.comments];
  return comments.filter((c) => {
    const i = sent.findIndex((s) => s.document === c.document && s.body.trim() === c.body.trim());
    if (i >= 0) sent.splice(i, 1);
    return i < 0;
  });
}

/** What is left of a draft in the latest revision. It goes through each revision since it
 * was edited, so a comment that has moved stays there even if its document comes back. */
function current(draft: Draft, revisions: Revision[]): CommentRequest[] {
  let comments = draft.comments;
  for (const revision of revisions) {
    if (revision.number < draft.revision) continue;
    comments = withoutSent(adapt(comments, revision), revision);
    if (revision.decision === "approved") return []; // without them
  }
  return comments;
}

/** Apply one editor's changes to the latest saved comments on a document.
 * Match each original once, so duplicates and conflicting edits both survive. */
function merge(originals: CommentRequest[], edits: CommentRequest[], saved: CommentRequest[]) {
  const take = (list: CommentRequest[], comment: CommentRequest) => {
    const index = list.findIndex((item) => item.body === comment.body);
    if (index < 0) return false;
    list.splice(index, 1);
    return true;
  };
  // An unchanged comment may have been removed or replaced in another tab.
  const keep = edits.filter((c) => !take(originals, c) || take(saved, c));
  for (const replaced of originals) take(saved, replaced);
  return [...keep, ...saved.filter(hasText)];
}

/** The unsent comments, changed to fit the latest revision. */
export function useComments(projectId: string, revisions: Revision[], latest: Revision, builds: Pick<Build, "number" | "revision">[]) {
  const build = builds.find(b => b.revision >= latest.number)?.number ?? 1;
  const key = "draft:comments:" + projectId + (build === 1 ? "" : ":" + build);
  const [draft, setDraft, clear, reload] = useDraft<Draft | null>(key, null);
  const all = draft ? current(draft, revisions) : [];
  const unsent = all.filter(hasText);
  // A different tab may have changed the draft since this editor rendered.
  useEffect(() => {
    const refresh = (event: StorageEvent) => {
      if (event.key === key || event.key === null) reload();
    };
    window.addEventListener("storage", refresh);
    return () => window.removeEventListener("storage", refresh);
  }, [key, reload]);
  // The page may have been reloaded before it knew that they were sent.
  const isOver = draft !== null && draft.comments.some(hasText) && unsent.length === 0;
  useEffect(() => {
    if (isOver) clear();
  });
  return {
    /** Including the blank ones. */
    all,
    unsent,
    clear,
    /** Counts the unsent comments, including those that another tab has saved since. */
    countNow: () => {
      const stored = readDraft<Draft | null>(key);
      return Math.max(unsent.length, stored ? current(stored, revisions).filter(hasText).length : 0);
    },
    /** The comments on one document, with a blank one if there are none. */
    of: (document: string): CommentRequest[] => {
      const own = all.filter((c) => c.document === document);
      return own.length > 0 ? own : [{ document, body: "" }];
    },
    /** Replaces the comments on one document. */
    replace: (document: string, own: CommentRequest[]) => {
      const stored = readDraft<Draft | null>(key) ?? draft;
      const saved = stored ? current(stored, revisions) : [];
      const here = (c: CommentRequest) => c.document === document;
      const others = saved.filter((c) => !here(c));
      const merged = merge(all.filter(here), own, saved.filter(here));
      setDraft({ revision: Math.max(stored?.revision ?? 0, latest.number), comments: [...others, ...merged] });
    },
  };
}

export type Comments = ReturnType<typeof useComments>;
