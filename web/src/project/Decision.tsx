import { useState } from "react";
import type { ProjectActions } from "../api/queries";
import type { Revision } from "../api/types";
import { ConfirmButton } from "../components/Confirm";
import { count } from "../format";
import type { Comments } from "./comments";

export type ReviewActions = ProjectActions & { approvalBlocked?: boolean };

interface Props {
  revision: Revision;
  comments: Comments;
  actions: ReviewActions;
}

/** Approves a revision or sends the comments. Use a new key for each revision, so that a
 * question about one isn't answered for the next. */
export function Decision({ revision, comments, actions }: Props) {
  const { unsent } = comments;
  const [discarding, setDiscarding] = useState(0);
  const send = async (name: "approve" | "feedback") => {
    const ok = name === "approve"
      ? await actions.run("approve", { revision: revision.number, hashes: revision.hashes })
      : await actions.run("feedback", { revision: revision.number, comments: unsent });
    if (ok) comments.clear();
  };
  return (
    <section className="decision" aria-label="Your decision">
      <span>{unsent.length > 0 ? count(unsent.length, "unsent comment") : "Comment to request changes"}</span>
      <div className="buttons">
        <button
          type="button"
          className="button"
          disabled={unsent.length === 0 || actions.pending}
          onClick={() => void send("feedback")}
        >
          Request changes
        </button>
        <ConfirmButton
          key={revision.hashes.join(",")}
          label="Approve"
          className="button button-primary"
          disabled={actions.pending || actions.approvalBlocked}
          needed={() => {
            const n = comments.countNow();
            setDiscarding(n);
            return n > 0;
          }}
          question={`Approve without sending ${count(Math.max(discarding, unsent.length), "comment")}? They will be discarded.`}
          confirm="Approve and discard"
          refuse="Keep reviewing"
          onConfirm={() => void send("approve")}
        />
      </div>
    </section>
  );
}
