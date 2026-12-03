import { useEffect } from "react";
import type { CommentRequest, Revision } from "../api/types";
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

/** The unsent comments, changed to fit the latest revision. */
export function useComments(projectId: string, revisions: Revision[], latest: Revision) {
  const key = `draft:comments:${projectId}`;
  const [draft, setDraft, clear] = useDraft<Draft | null>(key, null);
  const all = draft ? current(draft, revisions) : [];
  const unsent = all.filter(hasText);
  const set = (comments: CommentRequest[]) => setDraft({ revision: latest.number, comments });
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
    replace: (document: string, own: CommentRequest[]) => set([...all.filter((c) => c.document !== document), ...own]),
  };
}

export type Comments = ReturnType<typeof useComments>;
