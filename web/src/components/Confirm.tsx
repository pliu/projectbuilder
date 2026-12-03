import { useEffect, useRef, useState, type ReactNode } from "react";

interface Props {
  /** The button that asks, and whether it must. */
  label: string;
  className?: string;
  disabled?: boolean;
  needed?: () => boolean;
  question: ReactNode;
  confirm: string;
  refuse: string;
  onConfirm: () => void;
}

/** A button that asks within the page before it does something. */
export function ConfirmButton({ label, className = "button", disabled, needed = () => true, question, confirm, refuse, onConfirm }: Props) {
  const [asking, setAsking] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const safe = useRef<HTMLButtonElement>(null);
  const asked = useRef(false);

  useEffect(() => {
    // The focus follows the question, but doesn't move when the page opens.
    if (asking) safe.current?.focus();
    else if (asked.current) button.current?.focus();
    asked.current = asking;
  }, [asking]);

  if (!asking) {
    return (
      <button
        type="button"
        className={className}
        ref={button}
        disabled={disabled}
        onClick={() => (needed() ? setAsking(true) : onConfirm())}
      >
        {label}
      </button>
    );
  }
  return (
    <div
      className="confirm"
      role="group"
      aria-label={label}
      onKeyDown={(e) => {
        if (e.key === "Escape") setAsking(false);
      }}
    >
      <p>{question}</p>
      <div className="buttons">
        <button type="button" className="button" ref={safe} onClick={() => setAsking(false)}>
          {refuse}
        </button>
        <button
          type="button"
          className="button button-danger"
          disabled={disabled}
          onClick={() => {
            setAsking(false);
            onConfirm();
          }}
        >
          {confirm}
        </button>
      </div>
    </div>
  );
}
