/** The things a day or a call left to do, as plain lines each of which can be marked done where it stands. */

import { Button } from "@/components/ui/button";
import { useSetTaskStatusMutation, type Task } from "./api";
import { ui, useAppDispatch } from "./store";

/** The lines under their heading. Input: the heading and the tasks. Output: the section, or nothing when there are none. The word at the end of a line marks it done, and then takes that back. */
export function Raised({ title, tasks }: { title: string; tasks?: Pick<Task, "id" | "title" | "done">[] }) {
  const dispatch = useAppDispatch();
  const [setStatus] = useSetTaskStatusMutation();
  if (!tasks?.length) return null;
  return (
    <section className="mt-8">
      <h2 className="text-doc">{title}</h2>
      <ul className="mt-2 divide-y border-y">
        {tasks.map((t) => (
          <li key={t.id} className="flex min-h-14 items-center gap-4 py-2">
            <span className={`min-w-0 flex-1 ${t.done ? "text-muted-foreground" : ""}`}>{t.done ? `${t.title}, done` : t.title}</span>
            <Button
              variant="ghost"
              size="sm"
              className="shrink-0 font-normal text-muted-foreground"
              aria-label={t.done ? `Reopen ${t.title}` : `Mark ${t.title} done`}
              onClick={() => void setStatus({ id: t.id, status: t.done ? "open" : "done" }).unwrap().catch(() => dispatch(ui.noticed({ text: "Could not change that task", kind: "error" })))}
            >
              {t.done ? "Reopen" : "Mark done"}
            </Button>
          </li>
        ))}
      </ul>
    </section>
  );
}
