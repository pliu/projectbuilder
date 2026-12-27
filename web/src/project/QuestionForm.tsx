import { useEffect, type SubmitEvent } from "react";
import type { ProjectActions } from "../api/queries";
import type { Project, Question, Round } from "../api/types";
import { Field } from "../components/Field";
import { dropDraft, useSharedDraft } from "../draft";
import { count } from "../format";

interface Props {
  projectId: string;
  round: Round;
  actions: ProjectActions;
}

const draftKey = (projectId: string, round: Round) => `draft:answers:${projectId}:${round.number}`;

/** Removes the drafts of rounds that have been answered, even if the page was reloaded
 * before it knew. */
export function useDropAnswered({ id, rounds }: Project) {
  useEffect(() => {
    for (const round of rounds) if (round.answered_at) dropDraft(draftKey(id, round));
  }, [id, rounds]);
}

export function QuestionForm({ projectId, round, actions }: Props) {
  const [answers, change, clear] = useSharedDraft<Record<string, string>>(draftKey(projectId, round), {});
  const blank = round.questions.filter((q) => !answers[q.id]?.trim()).length;

  const submit = async (event: SubmitEvent) => {
    event.preventDefault();
    if (await actions.run("answers", { round: round.number, answers })) clear();
  };

  return (
    <form onSubmit={submit}>
      {/* Edits made while the answers are being sent would be lost. */}
      <fieldset className="form" disabled={actions.pending}>
        {round.questions.map((q) => (
          <QuestionField
            key={q.id}
            question={q}
            answer={answers[q.id] ?? ""}
            onChange={(answer) => change((now) => ({ ...now, [q.id]: answer }))}
          />
        ))}
        <div className="buttons">
          <button className="button button-primary" type="submit">
            Send answers
          </button>
          {blank > 0 && <span className="quiet">{count(blank, "question")} left to the planner</span>}
        </div>
      </fieldset>
    </form>
  );
}

interface FieldProps {
  question: Question;
  answer: string;
  onChange: (answer: string) => void;
}

function QuestionField({ question: q, answer, onChange }: FieldProps) {
  return (
    <div className="question">
      <Field label={q.text} hint={q.why}>
        {(control) => (
          <>
            {q.options.length > 0 && (
              <div className="options" role="group" aria-label="Suggested answers">
                {q.options.map((option) => (
                  <button
                    key={option}
                    type="button"
                    className="option"
                    aria-pressed={answer === option}
                    onClick={() => onChange(option)}
                  >
                    {option}
                  </button>
                ))}
              </div>
            )}
            <textarea
              {...control}
              rows={2}
              value={answer}
              placeholder="Let the planner decide"
              onChange={(e) => onChange(e.target.value)}
            />
          </>
        )}
      </Field>
    </div>
  );
}
