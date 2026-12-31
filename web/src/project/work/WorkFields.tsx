import { useId } from "react";
import type { WorkSettings } from "../../api/types";
import { Field } from "../../components/Field";
import { ErrorNotice } from "../../components/Notice";

/** What the owner has entered. Both kinds of work keep their text when the other is chosen. */
export interface WorkDraft {
  discover: boolean;
  brief: string;
  direction: string;
  scope: string;
  delegated: boolean;
  check: string;
}

export const emptyWork: WorkDraft = { discover: false, brief: "", direction: "", scope: "", delegated: false, check: "" };

/** The answers to start from after earlier work. Its brief is done. */
export function workAfter(previous: WorkSettings | undefined): WorkDraft {
  if (!previous) return emptyWork;
  const { discover, mission, scope, delegated, check } = previous;
  return { ...emptyWork, discover, direction: discover ? mission : "", scope, delegated, check };
}

/** Agents have nothing to inspect in a blank project, so its work is the owner's. */
export function settingsFrom(draft: WorkDraft, blank: boolean): WorkSettings {
  const { delegated } = draft;
  const check = draft.check.trim();
  if (blank || !draft.discover) return { discover: false, mission: draft.brief.trim(), scope: "", delegated, check };
  return { discover: true, mission: draft.direction.trim(), scope: draft.scope.trim(), delegated, check };
}

interface ChoiceProps<T> {
  legend: string;
  value: T;
  options: [value: T, label: string][];
  onChange: (value: T) => void;
  children?: React.ReactNode;
}

function Choice<T>({ legend, value, options, onChange, children }: ChoiceProps<T>) {
  const name = useId();
  return (
    <fieldset className="project-options">
      <legend>{legend}</legend>
      {options.map(([option, label]) => (
        <label className="choice" key={label}>
          <input type="radio" name={name} checked={option === value} onChange={() => onChange(option)} />
          {label}
        </label>
      ))}
      {children}
    </fieldset>
  );
}

interface Props {
  draft: WorkDraft;
  onChange: (next: WorkDraft) => void;
  blank: boolean;
  /** What the owner is asked to describe. */
  question: string;
  errors?: Record<string, string>;
}

/** The two questions about every piece of work, and what each answer needs. */
export function WorkFields({ draft, onChange, blank, question, errors = {} }: Props) {
  const set = (change: Partial<WorkDraft>) => onChange({ ...draft, ...change });
  const discover = !blank && draft.discover;
  return (
    <>
      {errors["work"] && <ErrorNotice>{errors["work"]}</ErrorNotice>}
      {!blank && (
        <Choice legend="Who chooses the work?" value={discover} onChange={(value) => set({ discover: value })}
          options={[[false, "I describe it"], [true, "Agents suggest it"]]}>
          {discover && <p className="hint">The planner and the reviewer inspect the project. You select and order their suggestions.</p>}
        </Choice>
      )}
      {discover ? (
        <>
          <Field label="Improvement direction" error={errors["work.mission"]}>
            {(control) => (
              <textarea {...control} placeholder="Make entering transactions faster on mobile" rows={3}
                value={draft.direction} onChange={(e) => set({ direction: e.target.value })} />
            )}
          </Field>
          <Field label="Allowed scope (optional)" hint="Leave blank to allow changes anywhere in the project needed for your selected improvements.">
            {(control) => (
              <textarea {...control} placeholder="Change the form and tests. Keep storage and validation unchanged." rows={2}
                value={draft.scope} onChange={(e) => set({ scope: e.target.value })} />
            )}
          </Field>
        </>
      ) : (
        <Field label={question} hint="Describe the goal and requirements. The planner asks about anything unclear." error={errors["work.mission"]}>
          {(control) => <textarea {...control} rows={5} value={draft.brief} onChange={(e) => set({ brief: e.target.value })} />}
        </Field>
      )}
      <Choice legend="How much do you want to approve?" value={draft.delegated} onChange={(delegated) => set({ delegated })}
        options={[[false, "The design (assisted)"], [true, "The result (delegated)"]]}>
        <p className="hint">
          {draft.delegated
            ? "The reviewer approves the design, and you are asked only about consequential decisions. You accept or reject the result."
            : "You answer planning questions and approve the design. A result that passes the final check is accepted."}
        </p>
      </Choice>
      <Field label="Verification command (optional)"
        hint={`Runs in a fresh local checkout ${blank ? "of the result" : "before and after the work"}. If it fails at the end, the result can’t be accepted. It runs with your permissions.`}>
        {(control) => <textarea {...control} rows={2} value={draft.check} onChange={(e) => set({ check: e.target.value })} />}
      </Field>
    </>
  );
}
