import type { Phase } from "../api/types";
import { phases } from "../status";

interface Props {
  phase: Phase;
  tasksFinished: number;
  tasksTotal: number;
}

/** Shows how far a project is. Implementation fills up task by task. */
export function PhaseBar({ phase, tasksFinished, tasksTotal }: Props) {
  if (phase === "cancelled") return null;
  const current = phase === "completed" ? phases.length : phases.findIndex((p) => p.phase === phase);
  return (
    <ol className="phases" aria-label="Phases">
      {phases.map((p, i) => {
        const state = i < current ? "done" : i === current ? "current" : "next";
        const tasks = p.phase === "implementation" && tasksTotal > 0;
        const filled = state === "done" ? 1 : state === "current" && tasks ? tasksFinished / tasksTotal : 0;
        return (
          <li key={p.phase} className={`phase phase-${state}`} aria-current={state === "current" ? "step" : undefined}>
            <span className="phase-track">
              <span className="phase-fill" style={{ width: `${filled * 100}%` }} />
            </span>
            <span className="phase-name">
              {p.name}
              {state === "done" && <span className="visually-hidden"> (done)</span>}
            </span>
            {tasks && state === "current" && (
              <span className="phase-tasks">
                {tasksFinished} of {tasksTotal} tasks
              </span>
            )}
          </li>
        );
      })}
    </ol>
  );
}
