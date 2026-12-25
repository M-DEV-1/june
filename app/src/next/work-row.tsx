/** One row of the Work page, as a question that needs an answer or as a line of a list. */

import { useState, type ReactNode } from "react";
import { Check, Copy, EyeOff, Square } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useAnswerCodeMutation, useCodeJobQuery, useStopCodeMutation, type WorkItem } from "./api";
import { resumeCommand, waited } from "./format";
import { useOpenLink } from "./parts";
import { ui, useAppDispatch } from "./store";
import { WorkingGrid } from "./working-grid";

export type Mark = (item: WorkItem, mark: "done" | "hidden") => void;

const jobId = (item: WorkItem) => item.id.replace(/^job:/, "");
const folder = (dir = "") => dir.split(/[\\/]/).filter(Boolean).pop() ?? "";
const SOURCE = { claude: "Claude session", job: "June job", task: "Task", meeting: "From a meeting" };
const LINK = "rounded-xs underline-offset-2 outline-none hover:text-foreground hover:underline focus-visible:ring-2 focus-visible:ring-ring";

/** Where a row comes from, with the way to get there: a task or meeting item opens on the Tasks page, and a pull request opens in the browser. */
function Source({ item, children }: { item: WorkItem; children?: ReactNode }) {
  const dispatch = useAppDispatch();
  const open = useOpenLink();
  const [kind, n] = item.id.split(":");
  return (
    <span className="flex flex-wrap items-center gap-x-1.5 text-meta text-muted-foreground">
      {kind === "task" || kind === "owed" ? (
        // The Tasks page names a typed task "task-<n>" and a meeting's action item by its number alone.
        <button type="button" className={LINK} onClick={() => dispatch(ui.taskOpened(kind === "task" ? `task-${n}` : n))}>
          {SOURCE[item.source]}
        </button>
      ) : (
        <span>{SOURCE[item.source]}</span>
      )}
      {item.dir ? <span title={item.dir}>· {folder(item.dir)}</span> : null}
      {item.branch ? <span>· {item.branch}</span> : null}
      {item.link ? (
        <a
          href={item.link}
          className={LINK}
          onClick={(e) => {
            e.preventDefault();
            open(item.link!);
          }}
        >
          · Pull request{item.pr ? ` ${item.pr.toLowerCase()}` : ""}
        </a>
      ) : null}
      {children}
    </span>
  );
}

function CopyResume({ item, quiet }: { item: WorkItem; quiet?: boolean }) {
  const dispatch = useAppDispatch();
  const [copied, setCopied] = useState(false);
  const copy = () =>
    navigator.clipboard
      .writeText(resumeCommand(item))
      .then(() => setCopied(true))
      .catch(() => dispatch(ui.noticed({ text: "Could not copy", kind: "error" })));
  return quiet ? (
    <Button variant="ghost" size="icon" className="text-muted-foreground" aria-label={`Copy resume command for ${item.title}`} title={copied ? "Copied" : "Copy resume command"} onClick={() => void copy()}>
      {copied ? <Check /> : <Copy />}
    </Button>
  ) : (
    <Button variant="outline" className="h-8" title={resumeCommand(item)} onClick={() => void copy()}>
      {copied ? <Check /> : <Copy />}
      {copied ? "Copied, paste it in a terminal" : "Copy resume command"}
    </Button>
  );
}

function Marks({ item, mark }: { item: WorkItem; mark: Mark }) {
  return (
    <>
      {item.state !== "done" ? (
        <Button variant="ghost" size="icon" className="text-muted-foreground" aria-label={`Mark ${item.title} done`} title="Mark done" onClick={() => mark(item, "done")}>
          <Check />
        </Button>
      ) : null}
      <Button variant="ghost" size="icon" className="text-muted-foreground" aria-label={`Hide ${item.title}`} title="Hide" onClick={() => mark(item, "hidden")}>
        <EyeOff />
      </Button>
    </>
  );
}

/** The text field that answers a June job's question. */
function Answer({ item }: { item: WorkItem }) {
  const dispatch = useAppDispatch();
  const [text, setText] = useState("");
  const [answer, { isLoading }] = useAnswerCodeMutation();
  return (
    <form
      className="flex gap-2"
      onSubmit={(e) => {
        e.preventDefault();
        if (!text.trim() || isLoading) return;
        answer({ id: jobId(item), text: text.trim() })
          .unwrap()
          .then(() => setText(""))
          .catch(() => dispatch(ui.noticed({ text: "Could not send that answer", kind: "error" })));
      }}
    >
      <Input value={text} onChange={(e) => setText(e.target.value)} aria-label={`Answer for ${item.title}`} placeholder="Your answer" className="h-8" />
      <Button type="submit" className="h-8" disabled={!text.trim() || isLoading}>
        Send
      </Button>
    </form>
  );
}

export function NeedsYou({ item, mark }: { item: WorkItem; mark: Mark }) {
  return (
    <li className="flex flex-col gap-2 py-5 first:pt-0">
      <p className="text-lead font-medium break-words text-foreground">{item.question || item.title}</p>
      <div className="flex items-start gap-2">
        <div className="min-w-0 flex-1">
          {item.question ? <p className="truncate text-ui text-muted-foreground" title={item.title}>{item.title}</p> : null}
          <Source item={item}>
            <span className="text-work">· waiting {waited(item.last_at)}</span>
          </Source>
        </div>
        <Marks item={item} mark={mark} />
      </div>
      {item.source === "job" ? <Answer item={item} /> : null}
      {item.source === "claude" ? (
        <div>
          <CopyResume item={item} />
        </div>
      ) : null}
    </li>
  );
}

/** A running June job's latest step and its Stop button. */
function JobStep({ item }: { item: WorkItem }) {
  const dispatch = useAppDispatch();
  const { data: job } = useCodeJobQuery(jobId(item));
  const [stop] = useStopCodeMutation();
  return (
    <div className="flex items-center gap-2">
      <span className="min-w-0 flex-1 truncate text-meta text-foreground" title={job?.last}>
        {job?.last}
      </span>
      <Button variant="outline" className="h-8" aria-label={`Stop ${item.title}`} onClick={() => void stop(jobId(item)).unwrap().catch(() => dispatch(ui.noticed({ text: "Could not stop that job", kind: "error" })))}>
        <Square className="size-3" /> Stop
      </Button>
    </div>
  );
}

export function WorkRow({ item, mark }: { item: WorkItem; mark: Mark }) {
  return (
    <li className="group rounded-md px-3 py-2 hover:bg-hover">
      <div className="flex items-center gap-2">
        <div className="min-w-0 flex-1">
          <p className={`text-read break-words ${item.state === "done" ? "text-muted-foreground" : "text-foreground"}`}>{item.title}</p>
          <Source item={item}>
            {item.running ? <WorkingGrid width={4} label="Running" /> : <span>· {waited(item.last_at)} ago</span>}
          </Source>
        </div>
        <div className="flex shrink-0 opacity-40 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100">
          {item.source === "claude" ? <CopyResume item={item} quiet /> : null}
          <Marks item={item} mark={mark} />
        </div>
      </div>
      {item.source === "job" && item.running ? <JobStep item={item} /> : null}
    </li>
  );
}
