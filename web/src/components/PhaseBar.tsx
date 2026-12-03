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
        const done = i < current;
        const active = i === current;
        const tasks = p.phase === "implementation" && tasksTotal > 0;
        const filled = done ? 1 : active && tasks ? tasksFinished / tasksTotal : 0;
        return (
          <li key={p.phase} className="phase" aria-current={active ? "step" : undefined}>
            <span className="phase-track">
              <span className="phase-fill" style={{ width: `${filled * 100}%` }} />
            </span>
            <span className="phase-name">
              {p.name}
              {done && <span className="visually-hidden"> (done)</span>}
            </span>
            {tasks && active && (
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
