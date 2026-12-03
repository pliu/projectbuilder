import type { ReactNode } from "react";
import type { Comment } from "../api/types";
import { ResponseNote } from "./ResponseNote";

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
          <ResponseNote to={c}>
            <p className="quiet">No response yet</p>
          </ResponseNote>
        </li>
      ))}
    </ul>
  );
}
