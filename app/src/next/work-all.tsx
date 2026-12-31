/** Everything on the Work page as one list, a line for each item, which opens what can be done about it in place. */

import { useEffect, useRef, useState, type ReactNode } from "react";

import { verdictOf } from "../actions";
import { Button } from "@/components/ui/button";
import { stepStage } from "../step";
import { isOwn, useAllTasksQuery, useStopCodeMutation, type PagePart, type Task, type WorkItem } from "./api";
import { taskFrom, waited, workId } from "./format";
import { useOpenLink } from "./parts";
import { ui, useAppDispatch } from "./store";
import { TaskAbout, useTask } from "./task-about";
import { NewTask } from "./task-new";
import { About } from "./work-about";
import { Act, folder, jobId, PILL, prepared, pressable, QUIET, repo, type Hands } from "./work-row";
import { WorkingDots } from "./working-dots";

/** A task that the work list does not hold, such as one somebody else owes, as an item of it. */
const itemOf = (t: Task): WorkItem => ({ id: workId(t), state: t.done ? "done" : "not_started", source: t.source === "you" ? "task" : "meeting", title: t.title, last_at: t.when });

/** Sorts everything into the parts of the list. Input: the work items, every task or undefined while they are not read yet, and the ids that wait for the owner in their order. Output: each item in exactly one part: what waits, with people first and then by project, what June does, the owner's tasks, other people's, what is open besides, what was set aside and what is done. */
export function grouped(items: WorkItem[], tasks: Task[] | undefined, needs: string[]) {
  const byTask = new Map(tasks?.map((t) => [workId(t), t]));
  const known = new Set(items.map((i) => i.id));
  // A task that was dropped or given away is gone from the tasks before the work list is read again. A finished one June noticed may be on the work list alone.
  const all = [...items.filter((i) => !tasks || !isOwn(i.id) || byTask.has(i.id) || i.state === "done"), ...(tasks ?? []).filter((t) => !known.has(workId(t))).map(itemOf)];
  const waits = new Map<string, WorkItem[]>([["People", []]]);
  const parts = { june: [] as WorkItem[], yours: [] as WorkItem[], others: [] as WorkItem[], open: [] as WorkItem[], aside: [] as WorkItem[], done: [] as WorkItem[] };
  const order = new Map(needs.map((id, at) => [id, at]));
  for (const i of all.filter((i) => order.has(i.id)).sort((a, b) => order.get(a.id)! - order.get(b.id)!)) {
    const under = prepared(i) ? "People" : folder(i.dir) || repo(i.review?.url ?? i.pr) || "Other";
    waits.set(under, [...(waits.get(under) ?? []), i]);
  }
  for (const i of all) {
    if (order.has(i.id)) continue;
    if (i.state === "done") parts.done.push(i);
    else if (i.state === "set_aside") parts.aside.push(i);
    else if (isOwn(i.id)) (byTask.has(i.id) && byTask.get(i.id)!.owner !== "me" ? parts.others : parts.yours).push(i);
    else if (i.state !== "needs_you" && (i.source === "job" || i.source === "draft")) parts.june.push(i);
    else parts.open.push(i);
  }
  return { waits: [...waits].filter(([, list]) => list.length), ...parts };
}

/** One item: its title, what it asks or where it comes from under it, and on the right when it is due or that it runs. Opened, it shows all of its words and what can be done. */
export function Row({ item, part, doing, open, onOpen, hands }: { item: WorkItem; part?: PagePart; /** What a running job does now. */ doing?: string; open: boolean; onOpen: (open: boolean) => void; hands: Hands }) {
  const dispatch = useAppDispatch();
  const openLink = useOpenLink();
  const [stop, stopping] = useStopCodeMutation();
  const task = useTask(item);
  const row = useRef<HTMLDivElement>(null);
  useEffect(() => void (open && row.current?.scrollIntoView({ block: "nearest" })), [open]);
  const title = item.title || part?.text || "No title";
  // A prepared reply's question begins with its title.
  const question = item.question?.startsWith(title) ? item.question.slice(title.length).trim() : item.question;
  const under = item.review ? verdictOf(item.review).says : question || (task ? taskFrom(task) : "") || doing || part?.about || folder(item.dir);
  const stage = part && stepStage(part);
  const june = item.source === "job" && item.running;
  const right = stage?.at === "running" ? "June is on it" : stage?.at === "ready" ? "Ready to read" : item.running ? "Now" : part?.why[0] === "time" ? part.why[1] : item.source === "draft" && item.state === "needs_you" ? "Reply is ready" : "";
  const link = item.link || item.pr;
  const quiet = (words: string, act: () => void) => (
    <Button key={words} variant="ghost" className={QUIET} aria-label={`${words}: ${title}`} onClick={act}>
      {words}
    </Button>
  );
  const more: ReactNode = (
    <>
      {june ? (
        <Button variant="secondary" className={PILL} aria-label={`Stop: ${title}`} disabled={stopping.isLoading} onClick={() => void stop(jobId(item)).unwrap().catch(() => dispatch(ui.noticed({ text: "Could not stop that job", kind: "error" })))}>
          {stopping.isLoading ? "Stopping…" : "Stop"}
        </Button>
      ) : null}
      {link && !item.review ? quiet("Pull request", () => openLink(link)) : null}
      {item.state !== "done" && !prepared(item) && !isOwn(item.id) ? quiet("Mark done", () => hands.mark(item, "done")) : null}
      {item.state === "set_aside" ? quiet("Bring back", () => hands.back(item)) : null}
      {item.state === "needs_you" && !prepared(item) && !pressable(item) ? quiet("Set aside", () => hands.mark(item, "hidden")) : null}
    </>
  );
  const cut = open ? "wrap-anywhere whitespace-pre-wrap" : "truncate";
  return (
    <div ref={row} className="scroll-mb-40 border-t border-hairline">
      <button type="button" data-row aria-expanded={open} onClick={() => onOpen(!open)} className="-mx-3 flex min-h-[58px] w-[calc(100%+1.5rem)] items-center justify-between gap-6 rounded-md px-3 py-1.5 text-left outline-none hover:bg-hover focus-visible:ring-2 focus-visible:ring-ring">
        <span className="min-w-0 flex-1">
          <span dir="auto" className={`block text-doc font-normal ${cut}`}>{title}</span>{" "}
          {under ? <span dir="auto" className={`mt-0.5 block text-ui text-muted-foreground ${cut}`}>{under}</span> : null}
        </span>
        {right ? (
          <span className="flex max-w-[40%] shrink-0 items-center gap-2 text-ui text-muted-foreground">
            {june || stage?.at === "running" ? <WorkingDots /> : null}
            {right}
          </span>
        ) : null}
      </button>
      {open ? (
        <div className="flex flex-col gap-3 pb-4">
          {/* A task from a call says when it was under its title already. */}
          {task && under ? null : (
            <p className="text-ui text-muted-foreground" title={[item.dir, item.branch].filter(Boolean).join(", ")}>
              {[under === folder(item.dir) ? "" : folder(item.dir), item.review?.author, `${waited(item.last_at)} ago`].filter(Boolean).join(", ")}
            </p>
          )}
          <div className="empty:hidden *:first:mt-0">
            <About item={item} part={part} asked hands={hands} />
          </div>
          {task ? <TaskAbout task={task} item={item} part={part} hands={hands} /> : <Act item={item} replies={part?.replies} hands={hands} more={more} />}
        </div>
      ) : null}
    </div>
  );
}

const HEADING = "flex gap-2 text-base font-semibold";

/** The whole list. Input: the items, June's parts about them, the ids that wait in their order, what each running job does, how to look further back when that is still possible, the id of the row that is open and what sets it, the way back to one at a time, and what an item can do to the page. */
export function Everything({ items, parts, needs, doing, onMonth, open, onOpen, onClose, hands }: { items: WorkItem[]; parts: PagePart[]; needs: string[]; doing: Record<string, string>; onMonth?: () => void; open?: string; onOpen: (id?: string) => void; onClose: () => void; hands: Hands }) {
  const { data: tasks } = useAllTasksQuery();
  const { waits, june, yours, others, open: rest, aside, done } = grouped(items, tasks, needs);
  const by = new Map(parts.map((p) => [p.item, p]));
  const [unfolded, setUnfolded] = useState<string[]>([]);
  const rows = (list: WorkItem[]) => list.map((i) => <Row key={i.id} item={i} part={by.get(i.id)} doing={doing[i.id]} open={open === i.id} onOpen={(on) => onOpen(on ? i.id : undefined)} hands={hands} />);
  const count = (list: WorkItem[]) => <span className="font-normal text-muted-foreground">{list.length}</span>;
  const part = (name: string, list: WorkItem[], after?: ReactNode) =>
    list.length || after ? (
      <section aria-label={name} className="mt-8">
        <h2 className={`mb-2 ${HEADING}`}>
          {name} {count(list)}
        </h2>
        {rows(list)}
        {after}
      </section>
    ) : null;
  const folded = (name: string, list: WorkItem[]) => {
    // A row that is opened from elsewhere is never behind a fold.
    const shown = unfolded.includes(name) || list.some((i) => i.id === open);
    return list.length ? (
      <section aria-label={name} className="border-t border-hairline">
        <button type="button" data-row aria-expanded={shown} className="-mx-3 flex min-h-[52px] w-[calc(100%+1.5rem)] items-center justify-between rounded-md px-3 text-left text-doc font-normal outline-none hover:bg-hover focus-visible:ring-2 focus-visible:ring-ring" onClick={() => (setUnfolded(shown ? unfolded.filter((n) => n !== name) : [...unfolded, name]), shown && list.some((i) => i.id === open) && onOpen(undefined))}>
          {name} <span className="text-ui text-muted-foreground">{list.length}</span>
        </button>
        {shown ? rows(list) : null}
      </section>
    ) : null;
  };
  return (
    <section aria-label="Everything" className="mx-auto w-full max-w-[824px] px-8">
      <div className="flex flex-wrap items-center justify-between gap-x-6">
        <h1 className="text-title">Everything</h1>
        <Button variant="ghost" className={`-mr-2 ${QUIET}`} onClick={onClose}>
          One at a time
        </Button>
      </div>
      {waits.length ? (
        <section aria-label="Waits for you" className="mt-4">
          <h2 className={HEADING}>
            Waits for you {count(waits.flatMap(([, list]) => list))}
          </h2>
          {waits.map(([name, list]) => (
            <div key={name} className="mt-4">
              <h3 className="mb-1.5 text-ui font-medium text-muted-foreground">{name}</h3>
              {rows(list)}
            </div>
          ))}
        </section>
      ) : null}
      {part("June is on it", june)}
      {part("Yours", yours, <NewTask />)}
      {part("Others owe you", others)}
      {part("Also open", rest)}
      <div className="mt-8">
        {folded("Set aside", aside)}
        {folded("Done", done)}
      </div>
      {onMonth ? (
        <Button variant="ghost" className={`mt-2 -ml-2 ${QUIET}`} onClick={onMonth}>
          Look back 30 days
        </Button>
      ) : null}
    </section>
  );
}
