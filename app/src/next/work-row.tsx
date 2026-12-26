/** One item on the Work page: the line that names it, what can be done about it, and what is behind it. */

import { actionsFor, allow, CANNOT_REACH, approve, approving, replyOf, say, sentTo } from "../actions";
import { useState, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { errorStatus, useActDraftMutation, useAnswerCodeMutation, useOpenWorkMutation, useStepWorkMutation, useStopCodeMutation, type WorkItem } from "./api";
import { waited } from "./format";
import { useOpenLink } from "./parts";
import { ui, useAppDispatch } from "./store";
import { WorkingDots } from "./working-dots";

/** What an item can do to the page: put a mark on itself, keep the answer being typed for it, and say that one was sent. */
export type Hands = { mark: (item: WorkItem, mark: "done" | "hidden") => void; answered: (item: WorkItem, words: string) => void; /** Puts an item out of the way while something about it waits to go, with the words to say and what sends it once it can no longer be taken back. */ held: (item: WorkItem, words: string, go: () => void) => void; /** Puts an item back in front after what waited did not go. */ back: (item: WorkItem) => void; /** Says something in the page's status line without moving anything. */ told: (words: string) => void; drafts: Record<string, string | undefined>; draft: (id: string, text?: string) => void };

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
      <ChevronRight className={`size-4 shrink-0 text-muted-foreground transition-transform duration-200 ${open ? "rotate-90" : ""}`} />
    </button>
  );
}

/** The buttons of a finished review or of a session, as the one rule for what can be pressed gives them: approve or copy the note, answer the session, open it, open the pull request, or put it off. A note can be changed before it is copied. */
function Pressed({ item, replies, hands, field }: { item: WorkItem; replies: string[]; hands: Hands; field: boolean }) {
  const dispatch = useAppDispatch();
  const openLink = useOpenLink();
  const [open] = useOpenWorkMutation();
  const [post, { isLoading }] = useStepWorkMutation();
  const { actions, answers, note } = actionsFor(item, replies);
  const reply = (to: WorkItem, words: string, going = say(to, words, posted)) => going.then((r) => (r.done ? hands.answered(to, r.says) : tell(r.says), r));
  const [text, setText] = useState(note);
  const [copied, setCopied] = useState(false);
  const posted = (path: string, body?: object) => post({ path, body }).unwrap().then(() => ({ status: 204, text: "" }), (e) => ({ status: errorStatus(e) ?? 0, text: typeof e?.data === "string" ? e.data : "" }));
  const tell = (says: string) => dispatch(ui.noticed({ text: says, kind: "error" }));
  const press = async (key: string) => {
    const words = replyOf(key);
    if (key === "") return hands.mark(item, "hidden");
    if (key === "link") return openLink(item.review?.url ?? item.pr ?? "");
    if (key === "copy") return navigator.clipboard.writeText(text).then(() => (setCopied(true), hands.told("Copied")), () => tell("Could not copy"));
    if (key === "approve" && item.review) {
      // An approval is seen by others at once, so it waits as on the pill: the review steps aside, and comes back when it is taken back or does not go.
      const review = item.review;
      return hands.held(item, approving(review), () => void approve(review, posted).then((r) => (r.done ? hands.answered(item, r.says) : (hands.back(item), tell(r.says)))));
    }
    if (words !== undefined) return reply(item, words);
    if (key === "allow") return reply(item, "", allow(item, posted));
    return open(item.id)
      .unwrap()
      .then(() => dispatch(ui.noticed({ text: "Opened in your terminal", kind: "info" })))
      .catch((e) => dispatch(errorStatus(e) === 409 ? ui.noticed({ text: `It is open in a terminal in ${folder(item.dir)}, and June could not bring that window forward`, kind: "info" }) : ui.noticed({ text: "Could not open it", kind: "error" })));
  };
  return (
    <div className="flex flex-col gap-3 py-1">
      {note ? <Textarea value={text} onChange={(e) => (setText(e.target.value), setCopied(false))} aria-label="The note" className="max-h-64 px-3 text-base md:text-base" /> : null}
      {item.source === "session" && !item.say && item.state === "needs_you" ? <p className="text-base text-muted-foreground">{CANNOT_REACH}</p> : null}
      <div className="flex flex-wrap items-center gap-2">
        {actions
          .filter((a) => a.key !== "" || item.state === "needs_you")
          .map((a) => (
            <Button key={a.key} variant={a.look === "later" ? "ghost" : "secondary"} className={a.look === "later" ? "h-10 px-2 text-base font-normal text-muted-foreground" : `${PILL} ${a.look === "yes" ? MAIN : ""}`} disabled={isLoading && a.look !== "later"} onClick={() => void press(a.key)}>
              {a.key === "copy" && copied ? "Copied" : a.label}
            </Button>
          ))}
      </div>
      {/* Words are cleared once they may have arrived, so a second Enter cannot type them twice. */}
      {field && answers ? <Field item={item} hands={hands} placeholder="Your answer, then Enter" busy={isLoading} send={(to, words) => reply(to, words).then((r) => r.done || !r.back)} /> : null}
    </div>
  );
}

/** The field under a row for a typed answer. The words go with the question they were begun under, so the daemon refuses them when it has changed, and after a refusal they are for the question shown now. `send` says whether to clear them. */
function Field({ item, hands, placeholder, busy, send }: { item: WorkItem; hands: Hands; placeholder: string; busy: boolean; send: (to: WorkItem, words: string) => Promise<boolean> }) {
  const text = hands.drafts[item.id] ?? "";
  const under = `asked:${item.id}`;
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (!text.trim() || busy) return;
        void send({ ...item, question: hands.drafts[under] ?? item.question }, text.trim()).then((clear) => {
          hands.draft(under);
          if (clear) hands.draft(item.id);
        });
      }}
    >
      <Input
        value={text}
        onChange={(e) => {
          if (!text) hands.draft(under, item.question ?? "");
          hands.draft(item.id, e.target.value);
        }}
        aria-label={`Answer for ${item.title}`}
        placeholder={placeholder}
        className="h-10 px-3 text-base md:text-base"
      />
    </form>
  );
}

/** Sends an answer, pressed or typed, to the job that asked, with the question the owner saw. Output: the way to send one, which says whether the job took it and tells the owner when it did not, and whether one is on its way. */
export function useAnswer(hands: Hands): [send: (item: WorkItem, said: string) => Promise<boolean>, busy: boolean] {
  const dispatch = useAppDispatch();
  const [answer, { isLoading }] = useAnswerCodeMutation();
  const send = (item: WorkItem, said: string) =>
    answer({ id: jobId(item), text: said.trim(), question: item.question ?? "" })
      .unwrap()
      .then(
        () => {
          hands.draft(item.id);
          hands.answered(item, sentTo(item, said.trim()));
          return true;
        },
        (e) => {
          dispatch(ui.noticed({ text: errorStatus(e) === 409 ? "The job is not asking that any more, so nothing was sent" : "Could not send that answer", kind: "error" }));
          return false;
        },
      );
  return [send, isLoading];
}

/** The answers June suggests for a job's question, each sent when pressed, the way to put it off, and one field for any other answer. */
function Answer({ item, replies, hands, field }: { item: WorkItem; replies: string[]; hands: Hands; field: boolean }) {
  const [answer, isLoading] = useAnswer(hands);
  const send = (said: string) => void (!isLoading && answer(item, said));
  return (
    <div className="flex flex-col gap-3 py-1">
      <div className="flex flex-wrap items-center gap-2">
        {replies.map((r, n) => (
          <Button key={r} variant="secondary" className={`${PILL} ${n === 0 ? MAIN : ""}`} disabled={isLoading} onClick={() => send(r)}>
            {r}
          </Button>
        ))}
        <Button variant="ghost" className="h-10 px-2 text-base font-normal text-muted-foreground" onClick={() => hands.mark(item, "hidden")}>
          Not now
        </Button>
      </div>
      {field ? <Field item={item} hands={hands} placeholder={replies.length > 0 ? "Or type your answer, then Enter" : "Your answer, then Enter"} busy={isLoading} send={answer} /> : null}
    </div>
  );
}

/** What June wrote for the owner to send, which can be changed first, or her question whether to look after a chat. */
function Draft({ item, hands }: { item: WorkItem; hands: Hands }) {
  const dispatch = useAppDispatch();
  const [act, { isLoading }] = useActDraftMutation();
  const id = item.id.split(":")[1];
  const text = hands.drafts[item.id] ?? item.draft ?? "";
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
      const refused = (e: unknown) => dispatch(ui.noticed({ text: errorStatus(e) === 409 ? "That has changed since you read it, so nothing was sent" : "Could not do that", kind: "error" }));
      // A reply that goes out waits as on the pill, and can be taken back; a yes or a no goes at once.
      if (action === "send") {
        return hands.held(item, `Sending: ${text}`, () => void go().then(() => (hands.draft(item.id), hands.answered(item, words)), (e) => (hands.back(item), refused(e))));
      }
      await go();
      hands.draft(item.id);
      hands.answered(item, words);
    } catch (e) {
      dispatch(ui.noticed({ text: errorStatus(e) === 409 ? "That has changed since you read it, so nothing was sent" : "Could not do that", kind: "error" }));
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
export function Act({ item, replies = [], hands, field = true }: { item: WorkItem; replies?: string[]; hands: Hands; field?: boolean }) {
  if (prepared(item)) return item.state === "needs_you" || item.state === "set_aside" ? <Draft item={item} hands={hands} /> : null;
  if (own(item) && item.state !== "done")
    return (
      <Button className={`my-1 ${PILL} ${MAIN}`} onClick={() => hands.mark(item, "done")}>
        Mark done
      </Button>
    );
  if (item.asks) return <Answer item={item} replies={replies} hands={hands} field={field} />;
  return (item.review || item.resume || item.source === "session") && item.state !== "done" ? <Pressed item={item} replies={replies} hands={hands} field={field} /> : null;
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
