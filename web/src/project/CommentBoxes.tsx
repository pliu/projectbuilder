import { useEffect, useRef, useState } from "react";
import { Field } from "../components/Field";
import { hasText, type Comments } from "./comments";

interface Props {
  comments: Comments;
  document: string;
  label: string;
  /** While they are being sent, because edits would be sent again later. */
  disabled: boolean;
  /** Moves the focus to the last comment each time it increases. */
  focus?: number;
}

/** The unsent comments on a document, which can be changed or removed. */
export function CommentBoxes({ comments, document, label, disabled, focus = 0 }: Props) {
  const own = comments.of(document);
  const [added, setAdded] = useState(0);
  const last = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    if (added + focus > 0) last.current?.focus();
  }, [added, focus]);

  const replace = (i: number, ...by: typeof own) => comments.replace(document, [...own.slice(0, i), ...by, ...own.slice(i + 1)]);
  return (
    <fieldset className="comment-boxes" disabled={disabled}>
      {own.map((c, i) => (
        // The order never changes, and a key of its own would lose the focus when
        // the blank comment becomes a real one.
        <div key={i}>
          <Field label={own.length > 1 ? `${label} (${i + 1})` : label}>
            {(control) => (
              <textarea
                {...control}
                rows={3}
                ref={i === own.length - 1 ? last : undefined}
                value={c.body}
                onChange={(e) => replace(i, { document, body: e.target.value })}
              />
            )}
          </Field>
          {(c.body || own.length > 1) && (
            <button type="button" className="link" onClick={() => replace(i)}>
              Remove
            </button>
          )}
        </div>
      ))}
      {own.every(hasText) && (
        <button
          type="button"
          className="button"
          onClick={() => {
            comments.replace(document, [...own, { document, body: "" }]);
            setAdded(added + 1);
          }}
        >
          Add another comment
        </button>
      )}
    </fieldset>
  );
}
