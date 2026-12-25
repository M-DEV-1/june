/** The line that starts a June code job: a goal, the project to run it in, and Start. */

import { useState } from "react";
import { ChevronDown } from "lucide-react";

import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { useStartCodeMutation, type WorkItem } from "./api";
import { ui, useAppDispatch } from "./store";

/** The command-line agent a job runs on. */
const CLI = "claude";

export function StartJob({ items }: { items: WorkItem[] }) {
  const dispatch = useAppDispatch();
  const [start, { isLoading }] = useStartCodeMutation();
  const [goal, setGoal] = useState("");
  const [picked, setPicked] = useState("");
  const dirs = [...new Set(items.flatMap((i) => (i.dir ? [i.dir] : [])))].sort();
  const dir = dirs.includes(picked) ? picked : (dirs[0] ?? "");
  const name = (d: string) => d.split(/[\\/]/).filter(Boolean).pop() ?? d;
  if (dirs.length === 0) return null;
  return (
    <form
      aria-label="Start a job"
      className="-my-2 flex flex-wrap items-center gap-2 rounded-xl border bg-card p-2 shadow-sm"
      onSubmit={(e) => {
        e.preventDefault();
        if (!goal.trim() || isLoading) return;
        start({ goal: goal.trim(), dir, cli: CLI })
          .unwrap()
          .then(() => setGoal(""))
          .catch(() => dispatch(ui.noticed({ text: "Could not start that job", kind: "error" })));
      }}
    >
      <Input value={goal} onChange={(e) => setGoal(e.target.value)} aria-label="Goal for a new job" placeholder="Start a job: what should get done?" className="h-8 min-w-[16rem] flex-1 border-transparent bg-transparent shadow-none dark:bg-transparent" />
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button type="button" variant="ghost" className="h-8 text-muted-foreground" aria-label={`Project: ${name(dir)}`} title={dir}>
            {name(dir)} <ChevronDown />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {dirs.map((d) => (
            <DropdownMenuItem key={d} title={d} onClick={() => setPicked(d)}>
              {name(d)}
            </DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
      <Button type="submit" variant="secondary" className="ml-auto h-8" disabled={!goal.trim() || isLoading}>
        Start
      </Button>
    </form>
  );
}
