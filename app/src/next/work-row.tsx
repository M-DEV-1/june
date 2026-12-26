/** One item on the Work page: the line that names it, what can be done about it, and what is behind it. */

import { useState, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { errorStatus, useAnswerCodeMutation, useCodeJobQuery, useStopCodeMutation, type WorkItem } from "./api";
import { resumeCommand, waited } from "./format";
import { useOpenLink } from "./parts";
import { ui, useAppDispatch } from "./store";
import { WorkingGrid } from "./working-grid";

/** What an item can do to the page: put a mark on itself, and keep the answer being typed for it. */
export type Hands = { mark: (item: WorkItem, mark: "done" | "hidden" | "") => void; drafts: Record<string, string>; draft: (id: string, text: string) => void };

const jobId = (item: WorkItem) => item.id.replace(/^job:/, "");
export const folder = (dir = "") => dir.split(/[\\/]/).filter(Boolean).pop() ?? "";
export const QUIET = "h-8 px-2 text-base font-normal text-muted-foreground";

/** A line that opens what is under it when pressed, with moving dots while something in it runs. */
export function Press({ open, onPress, className = "", running, children }: { open: boolean; onPress: () => void; className?: string; running?: boolean; children: ReactNode }) {
  return (
    <button type="button" aria-expanded={open} onClick={onPress} className={`-mx-3 flex w-[calc(100%+1.5rem)] items-center gap-3 rounded-md px-3 py-2 text-left outline-none hover:bg-hover focus-visible:ring-2 focus-visible:ring-ring ${className}`}>
      {children}
      {running ? <WorkingGrid width={4} label="Running" /> : null}
      <ChevronRight className={`size-4 shrink-0 text-muted-foreground transition-transform duration-200 ${open ? "rotate-90" : ""}`} />
    </button>
  );
}

/** The button that copies the command which reopens a session, since June cannot answer one itself. */
function CopyResume({ item }: { item: WorkItem }) {
  const dispatch = useAppDispatch();
  const [copied, setCopied] = useState(false);
  const copy = () =>
    navigator.clipboard
      .writeText(resumeCommand(item))
      .then(() => setCopied(true))
      .catch(() => dispatch(ui.noticed({ text: "Could not copy", kind: "error" })));
  return (
    <Button variant="secondary" className="my-1 h-10 px-4 text-base" title={resumeCommand(item)} onClick={() => void copy()}>
      {copied ? "Copied, paste it in a terminal" : "Copy the command that opens it"}
    </Button>
  );
}

/** The answers June suggests for a job's question, each sent when pressed, and the field for any other. */
function Answer({ item, replies, hands }: { item: WorkItem; replies: string[]; hands: Hands }) {
  const dispatch = useAppDispatch();
  const [answer, { isLoading }] = useAnswerCodeMutation();
  const [own, setOwn] = useState(false);
  const text = hands.drafts[item.id] ?? "";
  const typing = own || text !== "" || replies.length === 0;
  const send = (said: string) => {
    if (!said.trim() || isLoading) return;
    answer({ id: jobId(item), text: said.trim(), question: item.question ?? "" })
      .unwrap()
      .then(() => {
        hands.draft(item.id, "");
        // The job goes on, so its next question should show again.
        if (item.state === "set_aside") hands.mark(item, "");
      })
      .catch((e) => dispatch(ui.noticed({ text: errorStatus(e) === 409 ? "The job is not asking that any more, so nothing was sent" : "Could not send that answer", kind: "error" })));
  };
  return (
    <div className="flex flex-col gap-2 py-1">
      {replies.length > 0 ? (
        <div className="flex flex-wrap gap-2">
          {replies.map((r) => (
            <Button key={r} variant="secondary" className="h-auto min-h-10 max-w-full shrink px-3 py-2 text-base wrap-anywhere whitespace-normal" disabled={isLoading} onClick={() => send(r)}>
              {r}
            </Button>
          ))}
          {typing ? null : (
            <Button variant="ghost" className="h-10 px-2 text-base font-normal text-muted-foreground" onClick={() => setOwn(true)}>
              Other
            </Button>
          )}
        </div>
      ) : null}
      {typing ? (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            send(text);
          }}
        >
          <Input autoFocus={own} value={text} onChange={(e) => hands.draft(item.id, e.target.value)} aria-label={`Answer for ${item.title}`} placeholder="Your answer, then Enter" className="h-10 px-3 text-base md:text-base" />
        </form>
      ) : null}
    </div>
  );
}

/** The one thing to do about an item, or nothing when it asks for nothing. */
export function Act({ item, replies = [], hands }: { item: WorkItem; replies?: string[]; hands: Hands }) {
  if (item.asks) return <Answer item={item} replies={replies} hands={hands} />;
  return item.source === "claude" && item.state !== "done" ? <CopyResume item={item} /> : null;
}

/** What is behind an item: its own question unless that was already said, where it comes from, and the ways to put it away. */
export function Detail({ item, said, hands }: { item: WorkItem; said: string; hands: Hands }) {
  const dispatch = useAppDispatch();
  const openLink = useOpenLink();
  const [stop] = useStopCodeMutation();
  const [kind, n] = item.id.split(":");
  const acts: [words: string, act: () => void][] = [];
  if (item.link) acts.push(["Pull request", () => openLink(item.link!)]);
  if (kind === "task" || kind === "owed")
    acts.push([
      "Open in Tasks",
      () => {
        dispatch(ui.placeShown("tasks"));
        // The Tasks page names a typed task "task-<n>" and a meeting's action item by its number alone.
        dispatch(ui.taskOpened(kind === "task" ? `task-${n}` : n));
      },
    ]);
  if (kind === "job" && item.running) acts.push(["Stop", () => void stop(jobId(item)).unwrap().catch(() => dispatch(ui.noticed({ text: "Could not stop that job", kind: "error" })))]);
  if (item.state !== "done") acts.push(["Mark done", () => hands.mark(item, "done")]);
  if (item.state === "needs_you") acts.push(["Set aside", () => hands.mark(item, "hidden")]);
  const about = [item.title, folder(item.dir), item.source === "meeting" ? "from a meeting" : "", `${waited(item.last_at)} ago`].filter((s) => s && s !== said);
  return (
    <div className="animate-in pb-1 text-base break-words duration-200 fade-in">
      {item.question && item.question !== said ? <p>{item.question}</p> : null}
      <p className="text-muted-foreground" title={[item.dir, item.branch].filter(Boolean).join(", ")}>
        {about.join(", ")}
      </p>
      <div className="-ml-2 flex flex-wrap">
        {acts.map(([words, act]) => (
          <Button key={words} variant="ghost" className={QUIET} aria-label={`${words}: ${item.title}`} onClick={act}>
            {words}
          </Button>
        ))}
      </div>
    </div>
  );
}

/** One item on one line, which opens what is behind it and what can be done about it. A quiet row is one that just changed, and leads with the job's own latest words. */
export function Row({ item, quiet, hands }: { item: WorkItem; quiet?: boolean; hands: Hands }) {
  const [open, setOpen] = useState(false);
  const { data: job } = useCodeJobQuery(jobId(item), { skip: !item.running || !/^job:(?!act-)/.test(item.id) });
  const said = item.question || item.title;
  return (
    <div>
      <Press open={open} onPress={() => setOpen(!open)} running={item.running} className={`text-base ${quiet ? "text-muted-foreground" : ""}`}>
        <span className={`min-w-0 flex-1 ${open ? "break-words" : "truncate"}`}>{[job?.last, said].filter(Boolean).join(": ")}</span>
      </Press>
      {open ? (
        <div className="pb-3">
          <Detail item={item} said={said} hands={hands} />
          <Act item={item} hands={hands} />
        </div>
      ) : null}
    </div>
  );
}
