import type { ImprovementSettings } from "../../api/types";
import { Field } from "../../components/Field";

export const initialSettings: ImprovementSettings = { mission: "", scope: "", check: "", delegated: false };

export function settingsFrom({ mission, scope, check, delegated }: ImprovementSettings): ImprovementSettings {
  return { mission: mission.trim(), scope: scope.trim(), check: check.trim(), delegated };
}

interface Props {
  draft: ImprovementSettings;
  onChange: (next: ImprovementSettings) => void;
  errors?: Record<string, string>;
}

export function ImprovementFields({ draft, onChange, errors = {} }: Props) {
  const set = (change: Partial<ImprovementSettings>) => onChange({ ...draft, ...change });
  return (
    <>
      <Field label="Improvement direction" error={errors["improvement.mission"]}>
        {props => <textarea {...props} placeholder="Make entering transactions faster on mobile" required rows={3}
          value={draft.mission} onChange={e => set({ mission: e.target.value })} />}
      </Field>
      <Field label="Allowed scope (optional)" hint="Leave blank to allow changes anywhere in the project needed for your selected improvements." error={errors["improvement.scope"]}>
        {props => <textarea {...props} placeholder="Change the form and tests. Keep storage and validation unchanged." rows={2}
          value={draft.scope} onChange={e => set({ scope: e.target.value })} />}
      </Field>
      <Field label="Review mode">
        {props => <select {...props} value={draft.delegated ? "delegated" : "assisted"} onChange={e => set({ delegated: e.target.value === "delegated" })}>
          <option value="assisted">Assisted</option>
          <option value="delegated">Delegated</option>
        </select>}
      </Field>
      <p className="hint">You choose and order the proposed improvements. {draft.delegated
        ? "AI plans and reviews the design, asking you about consequential decisions. You review the finished batch."
        : "You answer planning questions and approve the design. Passing batches are accepted locally, including partial successes."}</p>
      <Field label="Verification command (optional)" hint="Runs in fresh local checkouts before and after the batch. A failing final check blocks acceptance. Agents and commands run with your permissions.">
        {props => <textarea {...props} rows={2} value={draft.check} onChange={e => set({ check: e.target.value })} />}
      </Field>
    </>
  );
}
