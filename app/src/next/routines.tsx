/** The "What June does on its own" page: the routines it runs at a time, and what it has learned from the owner. A routine is added with the form at the foot, since an ordinary ask has no tool that makes one. */

import { useState, type ReactNode } from "react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import {
  useChangeHabitMutation,
  useChangeRuleMutation,
  useCreateRoutineMutation,
  useDeleteRoutineMutation,
  useHabitsQuery,
  useRoutinesQuery,
  useRulesQuery,
  useRunRoutineMutation,
  errorWord,
  type Routine,
} from "./api";
import { shortWhen } from "./format";
import { Nothing } from "./parts";
import { Heading, Page } from "./settings-parts";
import { ui, useAppDispatch } from "./store";

/** The form at the foot of the page: what to do and when, both needed. */
function NewRoutine() {
  const dispatch = useAppDispatch();
  const [text, setText] = useState("");
  const [schedule, setSchedule] = useState("");
  const [createRoutine, { isLoading }] = useCreateRoutineMutation();

  const add = async () => {
    const t = text.trim();
    const s = schedule.trim();
    if (!t || !s) return;
    try {
      await createRoutine({ text: t, schedule: s }).unwrap();
      setText("");
      setSchedule("");
      dispatch(ui.noticed(undefined));
    } catch (e) {
      const why = errorWord(e);
      dispatch(ui.noticed({ text: `Could not add that routine${why ? `: ${why}` : ""}`, kind: "error" }));
    }
  };

  return (
    <form
      className="flex gap-2 rounded-2xl border bg-card p-2 shadow-sm"
      onSubmit={(e) => {
        e.preventDefault();
        void add();
      }}
    >
      <Input aria-label="Instruction" value={text} placeholder="Tell June what to do" onChange={(e) => setText(e.target.value)} className="flex-1 border-0" />
      <Input aria-label="When" value={schedule} placeholder="and when: weekdays at 8" onChange={(e) => setSchedule(e.target.value)} className="w-52 border-0" />
      <Button type="submit" disabled={!text.trim() || !schedule.trim() || isLoading}>
        Add
      </Button>
    </form>
  );
}

/** One row that opens to its buttons; only one is open at a time. Input: its sentence, the line under it, the buttons, and a control that stays outside the opening press. */
function Opening({ says, hint, actions, control }: { says: string; hint: string; actions: ReactNode; control?: ReactNode }) {
  return (
    <li className="flex items-start gap-6 border-t">
      <details name="own" className="min-w-0 flex-1">
        <summary className="flex min-h-14 cursor-pointer list-none flex-col justify-center rounded-sm py-1.5 outline-none focus-visible:ring-2 focus-visible:ring-ring [&::-webkit-details-marker]:hidden">
          <span className="text-read">{says}</span>
          <span className="text-ui text-muted-foreground">{hint}</span>
        </summary>
        <div className="flex gap-2 pt-1 pb-4">{actions}</div>
      </details>
      {control ? <div className="pt-4">{control}</div> : null}
    </li>
  );
}

/** One routine: what it does, when, and what it last said; opened, a way to run it now and to forget it. */
function RoutineRow({ routine }: { routine: Routine }) {
  const dispatch = useAppDispatch();
  const [runRoutine, { isLoading: running }] = useRunRoutineMutation();
  const [deleteRoutine] = useDeleteRoutineMutation();

  const run = async () => {
    try {
      await runRoutine(routine.id).unwrap();
      // The daemon answers as soon as the run has started, not when it has finished; what the routine says arrives as a notice, the same as on its own schedule.
      dispatch(ui.noticed({ text: "Running…", kind: "info" }));
    } catch {
      dispatch(ui.noticed({ text: "Could not run that routine", kind: "error" }));
    }
  };

  const remove = async () => {
    try {
      await deleteRoutine(routine.id).unwrap();
    } catch {
      dispatch(ui.noticed({ text: "Could not remove that routine", kind: "error" }));
    }
  };

  const said = routine.last_answer === "NOTHING" ? "nothing worth saying" : routine.last_answer;
  const last = routine.last_run ? `Last said: ${said} (${shortWhen(routine.last_run)})` : "Has not run yet";

  return (
    <Opening
      says={routine.text}
      hint={`${routine.schedule} · ${last}`}
      actions={
        <>
          <Button disabled={running} onClick={() => void run()}>
            Run now
          </Button>
          <Button variant="ghost" className="text-muted-foreground" onClick={() => void remove()}>
            Forget it
          </Button>
        </>
      }
    />
  );
}

/** What June has learned: the rules made from presses and the habits it prepares for, each with a switch, and Forget once opened. Draws nothing until GET /rules has answered, which on a daemon without the route is never. */
function Learned() {
  const dispatch = useAppDispatch();
  const { data: rules } = useRulesQuery();
  const [changeRule] = useChangeRuleMutation();
  const { data: habits } = useHabitsQuery();
  const [changeHabit] = useChangeHabitMutation();
  if (!rules) return null;
  // The daemon gives a refused habit and a turned-off one the same state, so only those that are on are listed.
  const on = habits?.filter((h) => h.state === "on") ?? [];
  const failed = () => dispatch(ui.noticed({ text: "Could not change that", kind: "error" }));
  const forget = (press: () => void) => (
    <Button variant="ghost" className="text-muted-foreground" onClick={press}>
      Forget
    </Button>
  );

  return (
    <section>
      <Heading count={rules.length + on.length}>Learned from you</Heading>
      {rules.length === 0 && on.length === 0 ? (
        <p className="py-3 text-read text-muted-foreground">Nothing yet. June learns from what you press and what you put off.</p>
      ) : (
        <ul>
          {rules.map((r) => (
            <Opening
              key={r.id}
              says={r.says}
              hint={r.on ? "On" : "Off"}
              control={<Switch checked={r.on} aria-label={r.says} onCheckedChange={(v) => void changeRule({ id: r.id, change: v ? "on" : "off" }).unwrap().catch(failed)} />}
              actions={forget(() => void changeRule({ id: r.id, change: "forget" }).unwrap().catch(failed))}
            />
          ))}
          {on.map((h) => (
            <Opening
              key={`habit:${h.id}`}
              says={h.says}
              hint={`${h.where}, ${h.when}`}
              control={<Switch checked aria-label={h.says} onCheckedChange={() => void changeHabit({ id: h.id, change: "off" }).unwrap().catch(failed)} />}
              actions={forget(() => void changeHabit({ id: h.id, change: "forget" }).unwrap().catch(failed))}
            />
          ))}
        </ul>
      )}
    </section>
  );
}

/** The page. Input: the way back to the first Settings page, when it was opened from there. */
export function OwnPage({ onBack }: { onBack?: () => void }) {
  const { data: routines = [], isError, isLoading } = useRoutinesQuery();
  return (
    <Page title="What June does on its own" onBack={onBack} foot={<NewRoutine />}>
      <Heading count={routines.length}>At a time</Heading>
      {routines.length === 0 ? (
        <Nothing up={!isError} loading={isLoading} empty="No routines yet. Tell June below." />
      ) : (
        <ul aria-label="Routines">
          {routines.map((r) => (
            <RoutineRow key={r.id} routine={r} />
          ))}
        </ul>
      )}
      <Learned />
    </Page>
  );
}

/** The same page for the sidebar's Routines place, until the shell drops that place. */
export function RoutinesScreen() {
  return <OwnPage />;
}
