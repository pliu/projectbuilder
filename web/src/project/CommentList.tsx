import type { ReactNode } from "react";
import type { Comment } from "../api/types";

const actions = { changed: "Changed", not_changed: "Not changed" } as const;

interface Props {
  comments: Comment[];
  /** Names the document of a comment, if that is not clear from the place. */
  subject?: (comment: Comment) => ReactNode;
}

/** Comments that were sent, with the planner's responses. */
export function CommentList({ comments, subject }: Props) {
  return (
    <ul className="comments">
      {comments.map((c) => (
        <li key={c.id}>
          {subject && <p className="comment-subject">{subject(c)}</p>}
          <p className="text">{c.body}</p>
          {c.response_action === "" ? (
            <p className="quiet">No response yet</p>
          ) : (
            <p className="response text">
              <strong>{actions[c.response_action as keyof typeof actions]}:</strong> {c.response_note}
            </p>
          )}
        </li>
      ))}
    </ul>
  );
}
