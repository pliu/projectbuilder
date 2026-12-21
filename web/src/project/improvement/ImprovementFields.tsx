import type { ImprovementSettings } from "../../api/types";
import { Field } from "../../components/Field";

export const initialSettings = {
  mission: "", scope: "", strategy: "balanced", max_cycles: "1", minutes: "60",
  budget: "", check: "", automatic: false,
};

export type SettingsDraft = typeof initialSettings;

// Preserve invalid budget text until validation. Number inputs can turn an
// incomplete or overflowing value into an empty string, which means unlimited.
export function settingsErrors(draft: SettingsDraft): Record<string, string> {
  const errors: Record<string, string> = {};
  const cycles = Number(draft.max_cycles);
  const minutes = Number(draft.minutes);
  if (!Number.isInteger(cycles) || cycles < 1 || cycles > 100) {
    errors["improvement.max_cycles"] = "Enter a whole number of cycles from 1 to 100";
  }
  if (!Number.isInteger(minutes) || minutes < 1 || minutes > 43200) {
    errors["improvement.minutes"] = "Enter a whole number of minutes from 1 to 43200";
  }
  const budget = draft.budget.trim();
  if (budget && (!/^(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)$/.test(budget) || !Number.isFinite(Number(budget)) ||
      (Number(budget) === 0 && /[1-9]/.test(budget)))) {
    errors["improvement.budget"] = "Enter a nonnegative dollar amount or leave blank for no limit";
  }
  return errors;
}

export function settingsFrom(draft: SettingsDraft): ImprovementSettings {
  return {
    ...draft, mission: draft.mission.trim(), scope: draft.scope.trim(), check: draft.check.trim(),
    max_cycles: Number(draft.max_cycles), minutes: Number(draft.minutes), budget: Number(draft.budget),
  };
}

interface Props {
  draft: SettingsDraft;
  onChange: (next: SettingsDraft) => void;
  errors?: Record<string, string>;
}

export function ImprovementFields({ draft, onChange, errors = {} }: Props) {
  const set = (change: Partial<SettingsDraft>) => onChange({ ...draft, ...change });
  return (
    <>
      <Field label="Mission" error={errors["improvement.mission"]}>
        {props => <textarea {...props} placeholder="Make entering transactions on mobile faster" required rows={2}
          value={draft.mission} onChange={e => set({ mission: e.target.value })} />}
      </Field>
      <Field label="Allowed scope" error={errors["improvement.scope"]}>
        {props => <textarea {...props} placeholder="Entry form and validation tests. Keep existing storage and features." required rows={2}
          value={draft.scope} onChange={e => set({ scope: e.target.value })} />}
      </Field>
      <div className="agents">
        <Field label="Strategy" error={errors["improvement.strategy"]}>
          {props => <select {...props} value={draft.strategy} onChange={e => set({ strategy: e.target.value })}>
            {["Balanced","Polish","Expand","Harden","Optimize","Simplify"].map(x => <option key={x} value={x.toLowerCase()}>{x}</option>)}
          </select>}
        </Field>
        <Field label="Max cycles" error={errors["improvement.max_cycles"]}>
          {props => <input {...props} type="number" required min="1" max="100" value={draft.max_cycles} onChange={e => set({ max_cycles: e.target.value })} />}
        </Field>
        <Field label="Minutes" error={errors["improvement.minutes"]}>
          {props => <input {...props} type="number" required min="1" max="43200" value={draft.minutes} onChange={e => set({ minutes: e.target.value })} />}
        </Field>
        <Field label="Budget in USD" error={errors["improvement.budget"]}>
          {props => <input {...props} inputMode="decimal" placeholder="No dollar limit"
            value={draft.budget} onChange={e => set({ budget: e.target.value })} />}
        </Field>
      </div>
      <Field label="Verification command (optional)" hint="Runs in a fresh checkout before and after every change. A nonzero exit blocks acceptance. Write an optional PNG to $PB_SCREENSHOT.">
        {props => <textarea {...props} rows={2} placeholder="npm ci && npm test" value={draft.check} onChange={e => set({ check: e.target.value })} />}
      </Field>
      <label><input type="checkbox" checked={draft.automatic} onChange={e => set({ automatic: e.target.checked })} /> Delegate proposal selection, design approval and acceptance</label>
      <span className="quiet">Uncertain results and real builds without a verification command still need review. Agents and commands run as you without isolation. Use trusted projects only. The last turn can exceed your budget.</span>
    </>
  );
}
