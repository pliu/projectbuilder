import { useState } from "react";
import type { ProjectActions } from "../api/queries";
import type { ProductDecision, ProductReview, Project } from "../api/types";
import { ApiError } from "../api/client";
import { Field } from "../components/Field";
import { ConfirmButton } from "../components/Confirm";

export function ReviewReport({ review }: { review: ProductReview }) {
  return (
    <>
      <p><strong>Product review · {review.verdict}</strong> · <code>{review.commit.slice(0, 10)}</code></p>
      <p className="text">{review.summary}</p>
      <ul>{review.evidence.map((observation, index) => <li className="text" key={index}>{observation}</li>)}</ul>
    </>
  );
}

interface Props {
  project: Project;
  review: ProductReview;
  actions: ProjectActions;
}

export function ProductReviewDecision({ project, review, actions }: Props) {
  const [guidance, setGuidance] = useState("");
  const decide = (decision: ProductDecision) => {
    void actions.run("product_review", {
      version: project.version, decision, guidance: decision === "deliver" ? "" : guidance.trim(),
    });
  };
  return (
    <>
      <ReviewReport review={review} />
      <p>
        Delivery is on hold. Request fixes to add a task within the approved design.
        The reviewer will check the whole product again after the fixes.
      </p>
      <p>
        To try it yourself, open <code>{project.folder}/candidate</code>. Changes that you
        make there are not kept. Your own copy in <code>repo</code> is
        updated once the build is finished.
      </p>
      <fieldset disabled={actions.pending} className="form">
        <Field label="Guidance for fixes or another review (optional)"
          error={actions.error instanceof ApiError ? actions.error.fields.guidance : undefined}>
          {props => <textarea {...props} rows={3} value={guidance} onChange={e => setGuidance(e.target.value)} />}
        </Field>
        <div className="buttons">
          <button className="button button-primary" onClick={() => decide("fix")}>Request fixes</button>
          <button className="button" onClick={() => decide("rerun")}>Rerun product review</button>
          {review.verdict === "inconclusive" && (
            <ConfirmButton label="Approve delivery" disabled={actions.pending}
              question={project.delivery.kind === "pull_request" && !project.improvement?.unpublished.length
                ? "Push this commit and open or update the pull request despite the inconclusive review?"
                : "Complete this build despite the inconclusive review?"}
              confirm="Approve this commit" refuse="Keep on hold" onConfirm={() => decide("deliver")} />
          )}
        </div>
      </fieldset>
    </>
  );
}
