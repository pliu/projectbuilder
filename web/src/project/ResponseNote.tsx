import type { ReactNode } from "react";
import type { ResponseAction } from "../api/types";

const actions: Record<ResponseAction, string> = {
  changed: "Changed",
  not_changed: "Not changed",
  fixed: "Fixed",
  disputed: "Disputed",
};

interface Props {
  to: { response_action: ResponseAction | ""; response_note: string };
  /** Shown if there is no response. */
  children: ReactNode;
}

/** An agent's response to a comment or a finding. */
export function ResponseNote({ to, children }: Props) {
  if (to.response_action === "") return children;
  return (
    <p className="response text">
      <strong>{actions[to.response_action]}:</strong> {to.response_note}
    </p>
  );
}
