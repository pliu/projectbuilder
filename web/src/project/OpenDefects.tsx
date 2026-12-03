import { useTask } from "../api/queries";
import type { Stage, Task, TaskDetails } from "../api/types";
import { count } from "../format";

/** The defects that a stage's last review found. Nothing has been done about them. */
function openDefects(task: TaskDetails, stage: Stage) {
  const last = task.iterations.findLast((it) => it.stage === stage && it.reviewer);
  return last?.findings.filter((f) => f.kind === "defect") ?? [];
}

/** A finished task that was not approved, with what is wrong. */
export function OpenDefects({ projectId, task: t }: { projectId: string; task: Task }) {
  const { data, error } = useTask(projectId, String(t.number));
  return (
    <li>
      Task {t.number}, {t.title}: {count(t.open_defects, "open defect")}
      {error && <p className="quiet">They can't be shown: {error.message}</p>}
      {data && (
        <ul aria-label={`Task ${t.number}`}>
          {[...openDefects(data, "correctness"), ...openDefects(data, "cleanup")].map((f) => (
            <li key={f.id}>
              {f.title}
              {f.file && (
                <>
                  {" in "}
                  <code>{f.line > 0 ? `${f.file}:${f.line}` : f.file}</code>
                </>
              )}
            </li>
          ))}
        </ul>
      )}
    </li>
  );
}
