import type { Task } from "../api/types";
import { count } from "../format";
import { FindingLocation } from "./Iteration";

export function OpenDefects({ task: t }: { task: Task }) {
  return (
    <li>
      {t.after_task ? `Build ${t.build}` : `Task ${t.number}, ${t.title}`}: {count(t.open_defects, "open defect")}
      <ul aria-label={t.after_task ? `Build ${t.build}` : `Task ${t.number}`}>
        {t.defects.map((f) => (
          <li key={f.id}>
            {f.title}
            <FindingLocation finding={f} />
          </li>
        ))}
      </ul>
    </li>
  );
}
