/** What can be done about an item on the Work page, in the card and in an opened row alike. */

import { actionsFor, allow, allowing, approve, approving, cannotReach, replyOf, say, sentTo, type Action, type Posted } from "../actions";
import { DEAF_MS } from "../box";
import { useRef, useState, type ReactNode } from "react";

import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { errorStatus, useActDraftMutation, useAnswerCodeMutation, useOpenWorkMutation, useRecentWorkQuery, useStepWorkMutation, type WorkItem } from "./api";
import { useOpenLink } from "./parts";
import { ui, useAppDispatch, type Went } from "./store";
import type { Ready } from "../step";

/** What an item can do to the page: put a mark on itself, say that it was dealt with, send something to a person or a session, take the field for what June's step on it lacks, say something in the status line, and keep a reply that is being changed. */
export type Hands = {
  mark: (item: WorkItem, mark: "done" | "hidden") => void;
  /** Takes the mark on an item back. */
  back: (item: WorkItem) => void;
  /** Ends one of June's jobs. */
  stop: (item: WorkItem) => void;
  answered: (item: WorkItem, words: string) => void;
  /** Waits HOLD_MS with Undo, with the item out of the way, and then sends. Input: the item, the words to say meanwhile, what sends it, and the words when they were typed, which can be put back in the field when they do not go. */
  send: (item: WorkItem, words: string, go: () => Promise<Went>, typed?: string) => void;
  /** Gives the field on the page to June's own step on an item, which lacks something. */
  aim: (item: WorkItem, lacks: Ready) => void;
  /** The words typed in the box under an item that wait for a press on its Send: as typed, or as June's card tool read them, which `proposed` says. `own` is what the owner typed. */
  typed?: { item: string; words: string; own: string; proposed: boolean };
  /** Puts those words away, or back in the box to be changed. */
  untype: (back?: boolean) => void;
  told: (words: string) => void;
  drafts: Record<string, string | undefined>;
  /** The reply that stood in an item's field when June reworded it, the owner's own edit included, by item id. */
  stood: Record<string, string | undefined>;
  /** Puts that reply back in the field, or the stored one when June changed nothing. */
  restore: (id: string) => void;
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
/** Whom an answer to an item goes to, as its Send button says it: its project, or its own name. */
export const sendName = (item: WorkItem) => folder(item.dir) || item.title;
/** The name of the repository in a pull request's link, or "". */
export const repo = (url = "") => /\/([^/]+)\/(?:pull|pulls|merge_requests)\/\d+/.exec(url)?.[1] ?? "";
/** A row of buttons, whose first one stands in line with the words above it also when it is a quiet one. */
export const BUTTONS = "flex flex-wrap items-center gap-2 *:first:data-[variant=ghost]:-ml-2";
export const PILL = "h-auto min-h-11 max-w-full shrink rounded-full px-5 py-2 text-base wrap-anywhere whitespace-normal";
export const QUIET = "h-11 px-2 text-base font-normal text-muted-foreground";

/** A session's last turns in place, as plain text. Input: its item's id, whether to show the turns, and whether June tried to open it, which then says why she could not. */
export function Recent({ id, turns = true, tried = true }: { id: string; turns?: boolean; tried?: boolean }) {
  const { data, isError } = useRecentWorkQuery(id, { refetchOnMountOrArgChange: true });
  const says = data?.says ?? (isError ? "June could not open it." : "June could not open it. Reading what it said…");
  return (
    <>
      {tried ? <p role="status" className="text-base text-muted-foreground" dir="auto">{says}</p> : null}
      {turns && data?.turns ? <div className="max-h-80 w-full overflow-auto border-l-2 pl-3 text-base wrap-anywhere whitespace-pre-wrap" dir="auto" ref={(el) => void (el && (el.scrollTop = el.scrollHeight))}>{data.turns}</div> : null}
    </>
  );
}

/** Words typed in the box under an item that takes an answer, in place of its buttons. They go only by a press on Send here, after the usual wait with Undo, and never by the Enter that brought them: a press in the first moments, or from a key still held, does nothing. */
function Typed({ item, words, own, proposed, hands }: { item: WorkItem; words: string; own: string; proposed: boolean; hands: Hands }) {
  const reply = useReply(hands);
  const since = useRef(Date.now());
  const send = () => {
    if (Date.now() - since.current < DEAF_MS) return;
    hands.untype();
    reply(item, words, true);
  };
  return (
    <div className="flex flex-col gap-3 py-1">
      {words === own ? null : (
        <p dir="auto" className="text-muted-foreground wrap-anywhere">
          You wrote “{own}”. June reads this as:
        </p>
      )}
      <p dir="auto" className="max-h-40 overflow-auto rounded-xl bg-muted px-4 py-3 text-base wrap-anywhere whitespace-pre-wrap">
        {words}
      </p>
      <div className={BUTTONS}>
        <Button variant={proposed ? "default" : "secondary"} className={PILL} onKeyDown={(e) => e.repeat && e.preventDefault()} onClick={send}>
          Send to {sendName(item)}
        </Button>
        <Button variant="secondary" className={PILL} onClick={() => hands.untype(true)}>
          Change it
        </Button>
        <Button variant="ghost" className={QUIET} onClick={() => (hands.untype(), hands.mark(item, "hidden"))}>
          Not now
        </Button>
      </div>
    </div>
  );
}

/** The buttons of a finished review, a session or a job that asks, as the one rule for what can be pressed gives them: approve or copy the note, answer with a choice or in words, open it, open the pull request, or put it off, and then what the surface adds. A note can be changed before it is copied. */
function Pressed({ item, replies, hands, more }: { item: WorkItem; replies: string[]; hands: Hands; more?: ReactNode }) {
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
  // A session that takes no answer from here shows its last words, so there is more to it than a way to open it.
  const unreached = item.source === "session" && !answers;
  if (answers && hands.typed?.item === item.id) return <Typed item={item} words={hands.typed.words} own={hands.typed.own} proposed={hands.typed.proposed} hands={hands} />;
  const button = (a: Action) => (
    <Button key={a.key} variant={a.look === "later" ? "ghost" : a.look === "yes" ? "default" : "secondary"} className={a.look === "later" ? QUIET : PILL} onClick={() => void press(a.key)}>
      {a.key === "copy" && copied ? "Copied" : a.label}
    </Button>
  );
  return (
    <div className="flex flex-col gap-3 py-1">
      {note ? <Textarea value={text} onChange={(e) => (setText(e.target.value), setCopied(false))} aria-label="The note" className="max-h-64 px-3 text-base md:text-base" /> : null}
      {opened.isLoading ? <p role="status" className="text-base text-muted-foreground">Opening it…</p> : null}
      {opened.isError || unreached ? <Recent id={item.id} turns={!item.message} tried={opened.isError} /> : null}
      {item.source === "session" && !item.say && (item.state === "needs_you" || item.state === "set_aside") ? <p className="text-base text-muted-foreground">{cannotReach(item)}</p> : null}
      <div className={BUTTONS}>
        {shown.filter((a) => a.look !== "later").map(button)}
        {shown.filter((a) => a.look === "later").map(button)}
        {more}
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
        <Button className={PILL} disabled={isLoading || (!chat && !text.trim())} onClick={() => void (chat ? press("yes", `Yes: ${item.title}`) : press("send", `Sent: ${text}`))}>
          {chat ? "Yes" : "Send"}
        </Button>
        {/* A reply June changed can be the one that stood there again, and one the owner changed the stored one. */}
        {!chat && text !== (hands.stood[item.id] ?? item.draft ?? "") ? (
          <Button variant="secondary" className={PILL} disabled={isLoading} onClick={() => hands.restore(item.id)}>
            Put the old one back
          </Button>
        ) : null}
        <Button variant={chat ? "secondary" : "ghost"} className={chat ? PILL : QUIET} disabled={isLoading} onClick={() => void (chat ? press("no", `No: ${item.title}`) : hands.mark(item, "hidden"))}>
          {chat ? "No" : "Not now"}
        </Button>
      </div>
    </div>
  );
}

/** Whether an item is a reply June wrote or her question about a chat, which only its own buttons settle. */
export const prepared = (item: WorkItem) => item.source === "draft" || item.source === "chat";
/** Whether an item is the owner's own task or promise. */
export const own = (item: WorkItem) => item.source === "task" || item.source === "meeting";

/** Whether the shared rule in actions.ts gives an item its buttons. */
export const pressable = (item: WorkItem) => !prepared(item) && !own(item) && item.state !== "done" && Boolean(item.asks || item.review || item.resume || item.source === "session");

/** The buttons of an item, followed by what the surface adds to them. */
export function Act({ item, replies = [], hands, more }: { item: WorkItem; replies?: string[]; hands: Hands; more?: ReactNode }) {
  if (prepared(item)) return item.state === "needs_you" || item.state === "set_aside" ? <Draft item={item} hands={hands} /> : null;
  if (pressable(item)) return <Pressed item={item} replies={replies} hands={hands} more={more} />;
  return (
    <div className={BUTTONS}>
      {own(item) && item.state !== "done" ? (
        <Button className={PILL} onClick={() => hands.mark(item, "done")}>
          Mark done
        </Button>
      ) : null}
      {more}
    </div>
  );
}
