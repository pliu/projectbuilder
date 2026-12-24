import type { Task } from "../api/types";
import { count } from "../format";
import { FindingLocation } from "./Iteration";

export function OpenDefects({ review }: { review: Task }) {
  return (
    <section>
      <h3>Open issues</h3>
      Build {review.build}: {count(review.defects.length, "open defect")}
      <ul aria-label={`Build ${review.build}`}>
        {review.defects.map((f) => (
          <li key={f.id}>
            {f.title}
            <FindingLocation finding={f} />
          </li>
        ))}
      </ul>
    </section>
  );
}
