/** One item on the Work page: the line that names it, what can be done about it, and what is behind it. */

import { actionsFor, allow, allowing, approve, approving, cannotReach, IN_WORDS, replyOf, say, sentTo, type Action, type Posted } from "../actions";
import { useState, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { errorStatus, useActDraftMutation, useAnswerCodeMutation, useOpenWorkMutation, useRecentWorkQuery, useStepWorkMutation, useStopCodeMutation, type WorkItem } from "./api";
import { waited } from "./format";
import { useOpenLink } from "./parts";
import { ui, useAppDispatch, type Went } from "./store";
import type { Ready } from "../step";
import { WorkingDots } from "./working-dots";

/** What an item can do to the page: put a mark on itself, say that it was dealt with, send something to a person or a session, take the field for an answer in the owner's words, say something in the status line, and keep a reply that is being changed. */
export type Hands = {
  mark: (item: WorkItem, mark: "done" | "hidden") => void;
  answered: (item: WorkItem, words: string) => void;
  /** Waits HOLD_MS with Undo, with the item out of the way, and then sends. Input: the item, the words to say meanwhile, what sends it, and the words when they were typed, which can be put back in the field when they do not go. */
  send: (item: WorkItem, words: string, go: () => Promise<Went>, typed?: string) => void;
  /** Gives the field on the page to an item, or to June's own step on it when that lacks something. */
  aim: (item: WorkItem, lacks?: Ready) => void;
  told: (words: string) => void;
  drafts: Record<string, string | undefined>;
  draft: (id: string, text?: string) => void;
};

/** The way this page posts to the daemon for the shared send functions. Input: the status a taken post counts as. Output: the post, which gives the status, or 0 when nothing answered, and the answer's text. */
export function usePosted(taken = 204): (path: string, body?: object) => Promise<Posted> {
  const [post] = useStepWorkMutation();
  return (path, body) =>
    post({ path, body })
      .unwrap()
      .then(() => ({ status: taken, text: "" }), (e) => ({ status: errorStatus(e) ?? 0, text: typeof e?.data === "string" ? e.data : "" }));
}

/** Sends an answer, pressed or typed, to the session or the job that asked, with the question the owner saw. */
export function useReply(hands: Hands): (item: WorkItem, words: string, typed?: boolean) => void {
  const posted = usePosted();
  const [answer] = useAnswerCodeMutation();
  const toJob = (item: WorkItem, words: string): Promise<Went> =>
    answer({ id: jobId(item), text: words, question: item.question ?? "" })
      .unwrap()
      .then(() => ({ done: true, says: sentTo(item, words) }), (e) => ({ done: false, back: true, says: errorStatus(e) === 409 ? "It is not asking that any more, so nothing was sent." : "Could not send that answer." }));
  return (item, words, typed) => hands.send(item, sentTo(item, words, "Sending"), () => (item.source === "session" ? say(item, words, posted) : toJob(item, words)), typed ? words : undefined);
}

export const jobId = (item: WorkItem) => item.id.replace(/^job:/, "");
export const folder = (dir = "") => dir.split(/[\\/]/).filter(Boolean).pop() ?? "";
/** The one button of a card that is filled. */
export const MAIN = "bg-foreground text-background hover:bg-foreground/85";
const PILL = "h-auto min-h-10 max-w-full shrink rounded-full px-4 py-2 text-base wrap-anywhere whitespace-normal";
export const QUIET = "h-8 px-2 text-base font-normal text-muted-foreground";

/** A line that opens what is under it when pressed, with moving dots while something in it runs. */
export function Press({ open, onPress, className = "", running, children }: { open: boolean; onPress: () => void; className?: string; running?: boolean; children: ReactNode }) {
  return (
    <button type="button" aria-expanded={open} onClick={onPress} className={`-mx-3 flex w-[calc(100%+1.5rem)] items-center gap-3 rounded-md px-3 py-2 text-left outline-none hover:bg-hover focus-visible:ring-2 focus-visible:ring-ring ${className}`}>
      {children}
      {running ? <WorkingDots label="Running" /> : null}
      <ChevronRight className={`size-4 shrink-0 text-muted-foreground transition-transform ${open ? "rotate-90" : ""}`} />
    </button>
  );
}

/** A session June could not open, shown in place: where it is and its last turns, as plain text. */
export function Recent({ id }: { id: string }) {
  const { data, isError } = useRecentWorkQuery(id, { refetchOnMountOrArgChange: true });
  const says = data ? `June could not open it. ${data.says}` : isError ? "June could not open it, and her background service did not answer. Try again in a moment." : "June could not open it. Reading what it said…";
  return (
    <>
      <p role="status" className="text-base text-muted-foreground" dir="auto">{says}</p>
      {data?.turns ? <div className="max-h-80 w-full overflow-auto border-l-2 pl-3 text-base wrap-anywhere whitespace-pre-wrap" dir="auto" ref={(el) => void (el && (el.scrollTop = el.scrollHeight))}>{data.turns}</div> : null}
    </>
  );
}

/** The buttons of a finished review, a session or a job that asks, as the one rule for what can be pressed gives them: approve or copy the note, answer with a choice or in words, open it, open the pull request, or put it off. A note can be changed before it is copied. */
function Pressed({ item, replies, hands }: { item: WorkItem; replies: string[]; hands: Hands }) {
  const dispatch = useAppDispatch();
  const openLink = useOpenLink();
  const [open, opened] = useOpenWorkMutation();
  const posted = usePosted();
  const reply = useReply(hands);
  const { actions, answers, note } = actionsFor(item, replies);
  const [text, setText] = useState(note);
  const [copied, setCopied] = useState(false);
  const tell = (says: string) => dispatch(ui.noticed({ text: says, kind: "error" }));
  const press = async (key: string) => {
    const words = replyOf(key);
    if (key === "") return hands.mark(item, "hidden");
    if (key === "link") return openLink(item.review?.url ?? item.pr ?? "");
    if (key === "copy") return navigator.clipboard.writeText(text).then(() => (setCopied(true), hands.told("Copied")), () => tell("Could not copy"));
    // What others would see at once waits as on the bar, and can be taken back.
    if (key === "approve" && item.review) return hands.send(item, approving(item.review), () => approve(item.review!, posted));
    if (key === "allow") return hands.send(item, allowing(item.title), () => allow(item, posted));
    if (words !== undefined) return reply(item, words);
    return open(item.id)
      .unwrap()
      .then(() => dispatch(ui.noticed({ text: "Opened in your terminal", kind: "info" })))
      .catch(() => {});
  };
  const shown = actions.filter((a) => a.key !== "" || item.state === "needs_you");
  const button = (a: Action) => (
    <Button key={a.key} variant={a.look === "later" ? "ghost" : "secondary"} className={a.look === "later" ? "h-10 px-2 text-base font-normal text-muted-foreground" : `${PILL} ${a.look === "yes" ? MAIN : ""}`} onClick={() => void press(a.key)}>
      {a.key === "copy" && copied ? "Copied" : a.label}
    </Button>
  );
  return (
    <div className="flex flex-col gap-3 py-1">
      {note ? <Textarea value={text} onChange={(e) => (setText(e.target.value), setCopied(false))} aria-label="The note" className="max-h-64 px-3 text-base md:text-base" /> : null}
      {opened.isLoading ? <p role="status" className="text-base text-muted-foreground">Opening it…</p> : null}
      {opened.isError ? <Recent id={item.id} /> : null}
      {item.source === "session" && !item.say && item.state === "needs_you" ? <p className="text-base text-muted-foreground">{cannotReach(item)}</p> : null}
      <div className="flex flex-wrap items-center gap-2">
        {shown.filter((a) => a.look !== "later").map(button)}
        {answers ? (
          <Button variant="secondary" className={`${PILL} ${shown[0]?.look === "yes" ? "" : MAIN}`} onClick={() => hands.aim(item)}>
            {IN_WORDS}
          </Button>
        ) : null}
        {shown.filter((a) => a.look === "later").map(button)}
      </div>
    </div>
  );
}

/** What June wrote for the owner to send, which can be changed first, or her question whether to look after a chat. */
function Draft({ item, hands }: { item: WorkItem; hands: Hands }) {
  const dispatch = useAppDispatch();
  const [act, { isLoading }] = useActDraftMutation();
  const id = item.id.split(":")[1];
  const text = hands.drafts[item.id] ?? item.draft ?? "";
  const refused = (e: unknown) => (errorStatus(e) === 409 ? "That has changed since you read it, so nothing was sent" : "Could not do that");
  const press = async (action: "send" | "yes" | "no", words: string) => {
    try {
      // The daemon sends only the reply it holds, on one line, so a changed one is stored first. What it stored differently is shown and waits for another press.
      if (action === "send" && text !== item.draft) {
        const stored = (await act({ id, action: "reply", reply: text }).unwrap())?.reply ?? text;
        if (stored !== text) {
          hands.draft(item.id, stored);
          dispatch(ui.noticed({ text: "It goes out on one line. Read it once more, then press Send", kind: "info" }));
          return;
        }
      }
      const go = () => act({ id, action, reply: action === "send" ? text : "" }).unwrap();
      // A reply that goes out waits as on the bar, and can be taken back; a yes or a no goes at once.
      if (action === "send") return hands.send(item, `Sending: ${text}`, () => go().then(() => (hands.draft(item.id), { done: true, says: words }), (e) => ({ done: false, says: refused(e) })));
      await go();
      hands.draft(item.id);
      hands.answered(item, words);
    } catch (e) {
      dispatch(ui.noticed({ text: refused(e), kind: "error" }));
    }
  };
  const chat = item.source === "chat";
  return (
    <div className="flex flex-col gap-3 py-1">
      {chat ? null : <Textarea value={text} onChange={(e) => hands.draft(item.id, e.target.value)} aria-label={`Reply for ${item.title}`} className="max-h-64 px-3 text-base md:text-base" />}
      <div className="flex flex-wrap gap-2">
        <Button className={`${PILL} ${MAIN}`} disabled={isLoading || (!chat && !text.trim())} onClick={() => void (chat ? press("yes", `Yes: ${item.title}`) : press("send", `Sent: ${text}`))}>
          {chat ? "Yes" : "Send"}
        </Button>
        <Button variant="secondary" className={PILL} disabled={isLoading} onClick={() => void (chat ? press("no", `No: ${item.title}`) : hands.mark(item, "hidden"))}>
          {chat ? "No" : "Not now"}
        </Button>
      </div>
    </div>
  );
}

/** Whether an item is a reply June wrote or her question about a chat, which only its own buttons settle. */
const prepared = (item: WorkItem) => item.source === "draft" || item.source === "chat";
/** Whether an item is the owner's own task or promise. */
const own = (item: WorkItem) => item.source === "task" || item.source === "meeting";

/** The one thing to do about an item, or nothing when it asks for nothing. */
export function Act({ item, replies = [], hands }: { item: WorkItem; replies?: string[]; hands: Hands }) {
  if (prepared(item)) return item.state === "needs_you" || item.state === "set_aside" ? <Draft item={item} hands={hands} /> : null;
  if (own(item) && item.state !== "done")
    return (
      <Button className={`my-1 ${PILL} ${MAIN}`} onClick={() => hands.mark(item, "done")}>
        Mark done
      </Button>
    );
  return (item.asks || item.review || item.resume || item.source === "session") && item.state !== "done" ? <Pressed item={item} replies={replies} hands={hands} /> : null;
}

/** What is behind an item: where it comes from, and the ways to put it away. */
function Detail({ item, hands }: { item: WorkItem; hands: Hands }) {
  const dispatch = useAppDispatch();
  const openLink = useOpenLink();
  const [stop] = useStopCodeMutation();
  const [kind, n] = item.id.split(":");
  const acts: [words: string, act: () => void][] = [];
  if (item.link) acts.push(["Pull request", () => openLink(item.link!)]);
  if (own(item))
    acts.push([
      "Open in Tasks",
      () => {
        dispatch(ui.placeShown("tasks"));
        // The Tasks page names a typed task "task-<n>" and a meeting's action item by its number alone.
        dispatch(ui.taskOpened(kind === "task" ? `task-${n}` : n));
      },
    ]);
  if (kind === "job" && item.running) acts.push(["Stop", () => void stop(jobId(item)).unwrap().catch(() => dispatch(ui.noticed({ text: "Could not stop that job", kind: "error" })))]);
  if (item.state !== "done" && !prepared(item) && !own(item)) acts.push(["Mark done", () => hands.mark(item, "done")]);
  if (item.state === "needs_you" && !prepared(item) && !item.asks && !item.resume) acts.push(["Set aside", () => hands.mark(item, "hidden")]);
  const about = [folder(item.dir), item.source === "meeting" ? "from a meeting" : "", `${waited(item.last_at)} ago`].filter(Boolean);
  return (
    <div className="pb-1 text-base break-words">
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

/** One item on one line, which opens what is behind it and what can be done about it. */
export function Row({ item, hands }: { item: WorkItem; hands: Hands }) {
  const [open, setOpen] = useState(false);
  const said = item.question || item.title;
  return (
    <div>
      <Press open={open} onPress={() => setOpen(!open)} running={item.running} className="text-base">
        <span className={`min-w-0 flex-1 ${open ? "break-words whitespace-pre-wrap" : "truncate"}`}>{said}</span>
      </Press>
      {open ? (
        <div className="pb-3">
          {item.question ? <p className="text-base break-words">{item.title}</p> : null}
          <Detail item={item} hands={hands} />
          <Act item={item} hands={hands} />
        </div>
      ) : null}
    </div>
  );
}
