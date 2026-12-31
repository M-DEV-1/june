/** The Work page, what the window opens on: the one thing that needs the owner, as the daemon names it (see WorkPage in api.ts), with its answer under it, and everything else behind one press. */

import { actionsFor, ANSWER_OR_ASK } from "../actions";
import { useEffect, useLayoutEffect, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import { useAllTasksQuery, useChangeHabitMutation, useHabitsQuery, useMarkWorkMutation, useNameGoalMutation, useStopJobMutation, useWorkQuery, isOwn, type PageGoal, type PagePart, type Returned, type Task, type Work, type WorkItem } from "./api";
import { Composer, useAskNow } from "./chat-composer";
import { ReplyMarkdown } from "./chat-markdown";
import { Blank, Scroller, MEASURE, useOpenLink } from "./parts";
import { needs as needing } from "../barwork";
import { boxModel, boxSaid, DEAF_MS, needsYou, pullNumber, type Said } from "../box";
import { DayField } from "./day-field";
import { markPageSeen } from "../shared/seen";
import { Step } from "./step";
import { stageLacks, stepStage, stepTell, TELL } from "../step";
import { stepLine, taskContext, workId } from "./format";
import { Face, useJuneState } from "./face";
import { isJobLive } from "../shared/job";
import { DRAFT_CHAT, sendWork, ui, useAppDispatch, useAppSelector, workField } from "./store";
import { useTaskChat } from "./task-about";
import { About } from "./work-about";
import { Everything, Row } from "./work-all";
import { Act, folder, jobId, pressable, QUIET, repo, sendName, usePosted, useReply, type Hands } from "./work-row";
import { WorkingDots } from "./working-dots";

/** How far back the page looks at first and when asked for more, in days. */
export const WEEK = 7;
const MONTH = 30;

/** How long a line that says what just happened stays on the page, in milliseconds. */
/** The room in pixels the box under the page takes from the landscape, and the least the landscape needs to show its sun whole. */
const [BOX_ROOM, LAND_ROOM] = [80, 120];

export const STATUS_MS = 6000;
/** How long it stays when it can be undone, in milliseconds. */
const UNDO_MS = 20000;

/** How long after the pointer last moved over something that can be pressed the page may change again, in milliseconds. */
const HAND_RESTS_MS = 3000;

/** What to draw: the newest list and page, held back while the owner is typing or pointing at something, unless an item that needs them has changed or come back, and never while the page shows nothing that waits. */
function useCalmWork(data: Work | undefined) {
  const [shown, setShown] = useState<Work>();
  // The words in the field are the store's, so a field emptied by sending is empty here too.
  const typing = useAppSelector((s) => Boolean(s.ui.ask[workField(s)]));
  // The hand is followed without a render, and its coming to rest makes one only when something was held back for it.
  const pointing = useRef(false);
  const held = useRef(false);
  const [rests, setRests] = useState(0);
  const rested = () => {
    pointing.current = false;
    if (held.current) setRests((n) => n + 1);
  };
  const rest = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(rest.current), []);
  useEffect(() => {
    held.current = false;
    if (!data || data === shown) return;
    // A page that shows nothing waiting has nothing a change could disturb, so it never holds anything back.
    const waits = shown?.items.some((i) => i.state === "needs_you");
    const holds = shown?.items.every((i) => i.state !== "needs_you" || data.items.some((d) => d.id === i.id && d.state === i.state && d.question === i.question && d.draft === i.draft));
    // One that comes back after a refused press is shown at once, while a new one waits for the hand to rest.
    const back = data.items.some((d) => d.state === "needs_you" && shown?.items.some((i) => i.id === d.id && i.state !== "needs_you"));
    if (waits && holds && !back && (typing || pointing.current)) return void (held.current = true);
    setShown(data);
  }, [data, shown, typing, rests]);
  const hand = {
    onPointerMove: (e: React.PointerEvent) => {
      if (!(e.target as Element).closest("button, a, input, textarea")) return;
      pointing.current = true;
      clearTimeout(rest.current);
      rest.current = setTimeout(rested, HAND_RESTS_MS);
    },
  };
  return { shown, hand, letGo: rested };
}

/** How many waiting things have a lamp of their own. The rest share one that opens everything. */
const LAMPS = 7;

/** The column the page's words stand in, in the middle of the window: 860 px and its margins. */
const COLUMN = "mx-auto w-full max-w-[924px] px-8";

/** Something the owner marked here: the item as it was with June's words about it, and what to say. */
type Marked = Returned & { words: string };

/** June's sentence with each goal's name in it as something to press, which opens that goal. */
function Said({ text, goals, open, onOpen }: { text: string; goals: PageGoal[]; open?: string; onOpen: (goal?: string) => void }) {
  const names = goals.map((g) => g.name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).filter(Boolean);
  if (names.length === 0) return <>{text}</>;
  return (
    <>
      {text.split(new RegExp(`(${names.join("|")})`, "gi")).map((piece, at) => {
        const id = goals.find((g) => g.name.toLowerCase() === piece.toLowerCase())?.id;
        return id === undefined ? (
          piece
        ) : (
          <button key={at} type="button" aria-expanded={open === id} className="rounded-sm underline decoration-muted-foreground/50 decoration-dotted decoration-2 underline-offset-[0.2em] outline-none hover:decoration-foreground focus-visible:ring-2 focus-visible:ring-ring aria-expanded:decoration-foreground aria-expanded:decoration-solid" onClick={() => onOpen(open === id ? undefined : id)}>
            {piece}
          </button>
        );
      })}
    </>
  );
}

/** The one thing June offers to prepare, with what she noticed and a Yes and a No. It stays until answered. */
function HabitOffer() {
  const dispatch = useAppDispatch();
  const { data } = useHabitsQuery();
  const [change, { isLoading }] = useChangeHabitMutation();
  const offer = data?.find((h) => h.state === "offered");
  if (!offer) return null;
  const answer = (to: "yes" | "no") => void change({ id: offer.id, change: to }).unwrap().catch(() => dispatch(ui.noticed({ text: "Could not send that answer", kind: "error" })));
  return (
    <section aria-label="June's offer" className="mt-6 max-w-[640px] rounded-2xl border border-hairline-strong bg-card px-5 py-4">
      <p className="text-ui text-muted-foreground wrap-anywhere">You use {offer.where} often. I could do this for you:</p>
      <p className="mt-1 text-base text-pretty wrap-anywhere">{offer.says}</p>
      <p className="mt-1 text-base">Shall I do it {offer.when}?</p>
      <div className="mt-3 flex gap-2">
        <Button className="h-10 px-4 text-base" disabled={isLoading} onClick={() => answer("yes")}>
          Yes
        </Button>
        <Button variant="ghost" className="h-10 px-2 text-base font-normal text-muted-foreground" disabled={isLoading} onClick={() => answer("no")}>
          No
        </Button>
      </div>
    </section>
  );
}

/** One small line on June's own jobs that run now, never the owner's sessions: the newest by name and the rest as a count. Input: every item, what each job does now, and what opens a job in the list. Output: the line, or nothing when none runs. */
function Running({ items, doing, onOpen, className = "" }: { items: Map<string, WorkItem>; doing: Record<string, string>; onOpen: (id: string) => void; className?: string }) {
  const [newest, ...others] = [...items.values()].filter((i) => i.source === "job" && i.running).sort((a, b) => b.last_at.localeCompare(a.last_at));
  if (!newest) return null;
  const name = [newest.title, doing[newest.id]?.toLowerCase()].filter(Boolean).join(", ");
  const more = others.length ? `${others.length} more` : "";
  return (
    <button type="button" onClick={() => onOpen(newest.id)} aria-label={`June is running ${[name, more].filter(Boolean).join(" and ")}. Opens it in Everything.`} className={`flex min-h-11 max-w-full min-w-0 items-center gap-2 rounded-sm text-left text-base text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring ${className}`}>
      <WorkingDots />
      <span className="truncate">{name}</span>
      {more ? <span className="shrink-0">and {more}</span> : null}
    </button>
  );
}

/** The page at rest: one sentence from June on what the owner is getting done, one quiet line on the jobs of hers that run, one on what she has ready, and under them the items of the goal that was opened from the sentence or from its hill. */
function Rest({ work, items, doing, open, onOpen, onRow, hands }: { work: Work; items: Map<string, WorkItem>; doing: Record<string, string>; open?: string; onOpen: (goal?: string) => void; onRow: (id: string) => void; hands: Hands }) {
  const { lead, ahead, goals = [] } = work.page;
  const goal = goals.find((g) => g.id === open);
  const step = work.page.parts.find((p) => stepStage(p));
  const [nameGoal] = useNameGoalMutation();
  const [row, setRow] = useState<string>();
  return (
    <div className="w-full">
      <h1 className="max-w-[30ch] text-[clamp(26px,2.7vw,40px)] leading-[1.18] font-medium tracking-[-0.02em] text-pretty">{lead ? <Said text={lead} goals={goals} open={open} onOpen={onOpen} /> : work.page.at ? "Nothing needs you." : ""}</h1>
      {ahead ? <p className="mt-3 max-w-[60ch] text-lead text-pretty text-muted-foreground">{ahead}</p> : null}
      <Running items={items} doing={doing} onOpen={onRow} className="mt-3" />
      {/* Her first step stands under her words as the one thing to press: the hills are for looking and this is for doing. */}
      {step ? (
        <div className="mt-5">
          <p className="mb-2 max-w-[60ch] text-lead font-medium text-pretty wrap-anywhere">{step.text}</p>
          <Step
            key={step.item}
            part={step}
            onDone={() => items.has(step.item) && hands.mark(items.get(step.item)!, "done")}
            onLater={() => items.has(step.item) && hands.mark(items.get(step.item)!, "hidden")}
            onTell={(lacks) => items.has(step.item) && hands.aim(items.get(step.item)!, lacks)}
          />
        </div>
      ) : null}
      {goal ? (
        <div className="mt-5 max-w-[640px] rounded-xl bg-background/90 px-3 py-1">
          {/* The goal's name can be changed here: Enter or leaving the field keeps it, Escape does not, and an empty one gives the naming back to June. */}
          <input
            key={goal.id + goal.name}
            defaultValue={goal.name}
            aria-label="Name of this goal"
            className="w-full rounded-sm bg-transparent py-2 text-base font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring"
            onKeyDown={(e) => {
              if (e.key === "Escape") e.currentTarget.value = goal.name;
              if (e.key === "Enter" || e.key === "Escape") e.currentTarget.blur();
            }}
            onBlur={(e) => {
              const name = e.currentTarget.value.trim();
              if (name !== goal.name) void nameGoal({ id: goal.id, name });
            }}
          />
          {goal.items.flatMap((id) => (items.has(id) ? [<Row key={id} item={items.get(id)!} part={work.page.parts.find((p) => p.item === id)} open={row === id} onOpen={(on) => setRow(on ? id : undefined)} hands={hands} />] : []))}
        </div>
      ) : null}
      <HabitOffer />
    </div>
  );
}

/** One thing that needs the owner: a quiet line with its project and why it waits, its subject, what it is about, and the answers under it. A reply June wrote stands beside the message where there is room. */
function Front({ part, item, hands }: { part: PagePart; item: WorkItem; hands: Hands }) {
  const openLink = useOpenLink();
  const pull = pullNumber(item.pr);
  const where = folder(item.dir) || repo(item.review?.url) || (item.title === part.text ? "" : item.title);
  const why = part.why[1];
  const beside = item.source === "draft";
  return (
    <article className="@container w-full rounded-2xl border border-hairline-strong bg-card px-8 pt-6 pb-5 shadow-xs">
      <div className={beside ? "grid gap-x-8 gap-y-4 @2xl:grid-cols-2" : "flex flex-col gap-4"}>
        <div className="min-w-0">
          <p className="mb-1.5 flex flex-wrap gap-x-3 text-ui text-muted-foreground">
            <span className="min-w-0 truncate">{where ? [where, why.charAt(0).toLowerCase() + why.slice(1)].filter(Boolean).join(", ") : why}</span>
            {item.review?.author ? <span>{item.review.author}</span> : null}
            {pull && item.pr ? (
              <button type="button" className="rounded-sm underline underline-offset-2 outline-none focus-visible:ring-2 focus-visible:ring-ring" onClick={() => openLink(item.pr!)}>
                pull request {pull}
              </button>
            ) : null}
          </p>
          <h1 className="text-title text-pretty wrap-anywhere">{part.text}</h1>
          <About item={item} part={part} hands={hands} />
        </div>
        <Act item={item} replies={part.replies} hands={hands} />
      </div>
    </article>
  );
}

/** Whether a key pressed anywhere on the page is the page's own: with no other key held, no dialog open, no words in the field, and not on a control that uses it itself. */
function free(e: KeyboardEvent): boolean {
  if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey || e.defaultPrevented || document.querySelector('[role="dialog"], [role="alertdialog"]')) return false;
  const on = document.activeElement as HTMLInputElement | null;
  if (on?.matches('textarea, input:not([type]), input[type="text"], input[type="search"]')) return on.value === "";
  return !on?.closest('input, select, [contenteditable="true"], [role="menu"], [role="menubar"], [role="listbox"], [role="combobox"], [role="tablist"], [role="radiogroup"], [role="slider"], [role="tree"], [role="grid"]');
}

/** Moves the focus to the next or the last row of the list from the one that has it, or to the first. */
function stepRow(by: number): void {
  const rows = [...document.querySelectorAll<HTMLElement>("[data-row]")];
  // From inside an opened row, the row itself is the one before.
  const at = rows.map((r) => r === document.activeElement || r.parentElement!.contains(document.activeElement)).lastIndexOf(true);
  rows[at < 0 ? 0 : Math.min(rows.length - 1, Math.max(0, at + by))]?.focus();
}

export function WorkScreen() {
  const dispatch = useAppDispatch();
  const [days, setDays] = useState(WEEK);
  const { data, isError: down } = useWorkQuery(days);
  const { shown, hand, letGo } = useCalmWork(data);
  const [markWork] = useMarkWorkMutation();
  const [stopJob] = useStopJobMutation();
  const [marked, setMarked] = useState<Marked[]>([]);
  const [drafts, setDrafts] = useState<Hands["drafts"]>({});
  const [stood, setStood] = useState<Hands["stood"]>({});
  // Where the words under the card end, so the landscape starts below them.
  const underCard = useRef<HTMLDivElement>(null);
  const [textEnd, setTextEnd] = useState<number | "full">();
  // The page in front of the owner has been seen, which puts out the pill's lit dot for what was new on it: when it is drawn in a window in use, and when its window is come back to.
  useEffect(() => {
    const seen = () => shown && !document.hidden && document.hasFocus() && markPageSeen();
    seen();
    window.addEventListener("focus", seen);
    return () => window.removeEventListener("focus", seen);
  }, [shown]);
  const [goal, setGoal] = useState<string>();
  const all = useAppSelector((s) => s.ui.workAll);
  const setAll = (on: boolean) => void dispatch(ui.workAllShown(on));
  const [row, setRow] = useState<string>();
  const openRow = (id: string) => (setAll(true), setRow(id));
  // A task named from elsewhere opens in the list, once.
  const named = useAppSelector((s) => s.ui.taskId);
  useEffect(() => {
    if (!named) return;
    openRow(workId({ id: named }));
    dispatch(ui.taskOpened(undefined));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [named, dispatch]);
  const june = useJuneState(!down);
  const notice = useAppSelector((s) => s.ui.notice);
  const picked = useAppSelector((s) => s.ui.workId);
  const jobs = useAppSelector((s) => s.progress.jobs);
  // A desktop job that asks something is in GET /work with its question.
  const deskJobs = Object.values(jobs)
    .filter((j) => j.id && isJobLive(j.state) && !j.question && !j.stopping)
    .map((j): WorkItem => ({ id: `job:${j.id}`, state: "in_progress", running: true, source: "job", title: j.goal, last_at: new Date(j.startedAt).toISOString() }));
  const doing = Object.fromEntries(Object.values(jobs).flatMap((j) => (j.id && j.steps.length ? [[`job:${j.id}`, stepLine(j)]] : [])));

  // What a press changes is shown at once, also under the hand that made it.
  const send = (id: string, mark: "done" | "hidden" | "", back?: Returned) => {
    letGo();
    return markWork({ id, mark, back })
      .unwrap()
      .then(() => {
        letGo();
        return true;
      })
      .catch(() => {
        dispatch(ui.noticed({ text: "Could not change that item", kind: "error" }));
        return false;
      });
  };
  // The item is back at the press as it was before the mark, with June's words about it.
  const undo = (m: Marked) => {
    setMarked((all) => all.filter((one) => one !== m));
    if (m.item.state === "needs_you") dispatch(ui.workPicked(m.item.id));
    void send(m.item.id, "", m).then((ok) => ok || setMarked((all) => [...all, m]));
  };
  // One marked before this page was opened: where it stands is a guess from what it holds, which the daemon's answer corrects.
  const bringBack = (item: WorkItem) => {
    const state = isOwn(item.id) ? "not_started" : item.question || item.draft ? "needs_you" : item.running ? "in_progress" : "not_started";
    void send(item.id, "", { item: { ...item, state }, part: partOf(item) });
  };
  const partOf = (item: WorkItem) => shown?.page.parts.find((p) => p.item === item.id);
  // One status at a time, and each goes after a few seconds: a refusal or a word from elsewhere takes the place of what was done here, and the other way round.
  const told = useAppSelector((s) => s.ui.workSaid);
  const last = marked[marked.length - 1];
  useEffect(() => {
    if (!notice && !told && !last) return;
    const gone = setTimeout(() => {
      dispatch(ui.workTold(undefined));
      setMarked([]);
    }, last && !notice && !told ? UNDO_MS : STATUS_MS);
    return () => clearTimeout(gone);
  }, [notice, told, last, dispatch]);
  // What was sent is out of the way until it comes back, or until the list has changed after it went.
  const out = useAppSelector((s) => s.ui.workOut);
  const unsent = useAppSelector((s) => s.ui.workUnsent);
  useEffect(() => void dispatch(ui.workSettled()), [shown, dispatch]);
  // The last words typed in the box, with June's run on them while it lasts.
  const talk = useAppSelector((s) => s.ui.workTalk);
  const run = useAppSelector((s) => (s.progress.run && s.progress.run.question === s.ui.workTalk?.words ? s.progress.run : undefined));
  const hands: Hands = {
    untype: (back) => {
      if (back && talk) dispatch(ui.asked({ conversationId: DRAFT_CHAT, text: talk.text ?? talk.words }));
      dispatch(ui.workTalked(undefined));
    },
    // A job that was set aside goes on once it is answered, so its next question should show again.
    send: (item, words, go, typed) => dispatch(sendWork({ item, words, typed }, () => go().then((went) => (went.done && item.state === "set_aside" && void send(item.id, ""), went)))),
    aim: (item, lacks) => dispatch(ui.workAimed({ name: "June", item, lacks })),
    told: (words) => dispatch(ui.workTold(words)),
    mark: (item, mark) => {
      const part = partOf(item);
      void send(item.id, mark).then((ok) => {
        if (!ok) return;
        dispatch(ui.workTold(undefined));
        dispatch(ui.workPicked(undefined));
        setMarked((all) => [...all.filter((m) => m.item.id !== item.id), { item, part, words: `${mark === "done" ? "Marked done" : "Not now"}: ${item.title}` }]);
      });
    },
    back: bringBack,
    stop: (item) => {
      letGo();
      void stopJob(jobId(item)).unwrap().catch(() => dispatch(ui.noticed({ text: "Could not stop that job", kind: "error" })));
    },
    answered: (item, words) => {
      if (item.state === "set_aside") void send(item.id, "");
      dispatch(ui.workTold(words));
      dispatch(ui.workPicked(undefined));
    },
    drafts,
    draft: (id, text) => setDrafts((d) => ({ ...d, [id]: text })),
    stood,
    restore: (id) => {
      setDrafts((d) => ({ ...d, [id]: stood[id] }));
      setStood((k) => ({ ...k, [id]: undefined }));
    },
  };

  const items = new Map([...(shown?.items ?? []), ...deskJobs].filter((i) => !out.some((o) => o.item.id === i.id)).map((i) => [i.id, i]));
  const waiting = needing([...items.values()], shown?.page);
  // What was picked in the bar is in front, and otherwise the first that needs the owner.
  // Words being typed keep what they were begun under, a card, a task or plain June, whatever is opened or picked afterwards, and the box names it. The thing in front stays under them too, unless another is picked.
  const typed = useAppSelector((s) => Boolean(s.ui.ask[workField(s)]));
  const begun = useRef<{ picked?: string; id?: string; said?: Said; task?: Task; name?: string }>({});
  // Words that come back by Undo begin under what is shown as they arrive.
  const had = useRef(false);
  const kept = typed && had.current ? begun.current : undefined;
  had.current = typed;
  const need = waiting.find((n) => n.id === (kept && kept.picked === picked ? kept.id : picked)) ?? waiting[0];
  const part = shown?.page.parts.find((p) => p.item === need?.id);
  const front = part && items.get(part.item);
  // The card the box's words may be meant for: the thing in front, or in the list the open row when it waits. As the box would say it, it goes with what is typed to June.
  const rowNeed = all ? waiting.find((n) => n.id === row) : front && need;
  const card = rowNeed ? items.get(rowNeed.id) : undefined;
  const box = shown && (all ? rowNeed && boxModel({ needs: [rowNeed], page: shown.page }) : boxModel({ needs: rowNeed ? [rowNeed] : [], page: shown.page }));
  const { data: tasks } = useAllTasksQuery();
  const rowTask = all && row ? tasks?.find((t) => workId(t) === row) : undefined;
  if (!kept) begun.current = { picked, id: front?.id, said: !rowTask && box ? boxSaid(box) : undefined, task: rowTask, name: rowTask?.title ?? (card && sendName(card)) };
  const { task } = begun.current;
  /** Whether an item takes an answer in the owner's words. */
  const answers = (item?: WorkItem) => !!item && pressable(item) && actionsFor(item).answers;
  // Typed words go to June, whatever is shown, unless her own step on an item lacks something and the field was given to it.
  const to = useAppSelector((s) => s.ui.workTo);
  const stillLacks = to && stageLacks(stepStage(shown?.page.parts.find((p) => p.item === to.item.id) ?? { item: to.item.id }));
  // With no words begun there is nothing to keep for something that has gone.
  useEffect(() => {
    if (to && shown && !typed && !stillLacks) dispatch(ui.workAimed(undefined));
  }, [to, shown, typed, stillLacks, dispatch]);
  // The words are for the question the owner saw: once their item asks something else, or is gone, they are for nobody.
  const asked = talk?.said?.item ? items.get(talk.said.item) : undefined;
  const live = asked && (waiting.find((n) => n.id === asked.id)?.question ?? "") === talk!.said!.question ? asked : undefined;
  // Until June has answered in words, and after she proposed them as the answer, they stand on the item with its Send.
  if (talk && answers(live) && (talk.text !== undefined || !talk.reply)) hands.typed = { item: live!.id, words: talk.text ?? talk.words, own: talk.words, proposed: talk.text !== undefined };
  // June's reply is kept with the words, since her run ends before it is read.
  const answer = run?.answer;
  useEffect(() => {
    if (answer) dispatch(ui.workTalkGot({ reply: answer }));
  }, [answer, dispatch]);
  // What her card tool proposed is done as the item's own buttons do it: an answer waits for Send, a reworded reply stands in the reply's field unsent, and later puts the item off with Undo.
  const proposal = run?.proposal;
  const proposedAt = useRef(0);
  useEffect(() => {
    if (!proposal || !live || proposal.item !== live.id || proposal.question !== talk?.said?.question) return;
    if (proposal.do === "later") hands.mark(live, "hidden");
    if (proposal.do === "reword" && live.source === "draft") {
      setStood((k) => ({ ...k, [live.id]: drafts[live.id] ?? live.draft ?? "" }));
      hands.draft(live.id, proposal.text);
    }
    if (proposal.do === "answer" && answers(live)) {
      proposedAt.current = Date.now();
      dispatch(ui.workTalkGot({ text: proposal.text }));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [proposal]);
  // The conversation her run is in is kept with the words, so the next ones under the same card go on in it. A run that ends badly is kept too, since it is gone a moment later.
  const chatId = run?.askId && run.conversationId !== DRAFT_CHAT ? run.conversationId : undefined;
  const failed = useAppSelector((s) => !!run && !!s.progress.ended && !s.progress.ended.ok && s.progress.ended.at >= (s.ui.workTalk?.at ?? 0));
  useEffect(() => {
    if (chatId) dispatch(ui.workTalkGot({ chat: chatId }));
    if (failed) dispatch(ui.workTalkGot({ failed }));
  }, [chatId, failed, dispatch]);
  // The landscape keeps clear of June's reply and the status line: while there are words under the card it starts where they end.
  useLayoutEffect(() => {
    const el = underCard.current;
    if (!el || typeof ResizeObserver !== "function") return setTextEnd(undefined);
    const measure = () => {
      const pane = el.closest("[data-pane]")!.getBoundingClientRect();
      const end = Math.ceil(el.getBoundingClientRect().bottom - pane.top) + 8;
      // With less room than the sun and the hills need whole, there is no landscape.
      setTextEnd(!el.textContent?.trim() ? undefined : pane.height - BOX_ROOM - end < LAND_ROOM ? "full" : end);
    };
    measure();
    const sized = new ResizeObserver(measure);
    sized.observe(el);
    sized.observe(el.parentElement!);
    return () => sized.disconnect();
  });
  const chat = useTaskChat(task);
  const onTask = task && !to;
  // Words under the card the last ones were typed under go on in their conversation; another card, or none, begins a new one.
  const cardChat = talk?.said?.item && talk.said.item === begun.current.said?.item ? talk.chat : undefined;
  const reply = useReply(hands);
  // Enter again in the empty box presses the Send that June's proposal stands on, with the same wait and Undo: only for the card still shown with the question the owner saw, and not in the first moments of the proposal.
  const enterAgain = () => {
    const ready = hands.typed;
    if (!ready?.proposed || !live || card?.id !== live.id || Date.now() - proposedAt.current < DEAF_MS) return;
    hands.untype();
    reply(live, ready.words, true);
  };
  const askNow = useAskNow();
  // The same words go to June once more, as they went.
  const tryAgain = () => {
    if (!talk) return;
    dispatch(ui.workTalked({ words: talk.words, at: Date.now(), said: talk.said, chat: talk.chat }));
    void askNow(talk.chat ?? DRAFT_CHAT, { question: talk.words, conversation_id: talk.chat ?? "", said: talk.said }).then((opened) => opened === undefined && dispatch(ui.workTalkGot({ failed: true })));
  };
  const posted = usePosted(202);
  const given = async (words: string) => {
    if (!to) return;
    dispatch(ui.workAimed(undefined));
    const says = await stepTell(to.item.id, to.lacks, words, posted);
    if (says) dispatch(ui.workReturned({ to, says, words }));
  };
  // The owner's words and June's reply, under the card or over the box. Words that stand on their item are not said twice, and an item that still asks takes them by one press also after June answered in words.
  const talked = talk ? (
    <div className="flex w-full flex-col gap-3 pt-2 text-base">
      {hands.typed ? null : (
        <p dir="auto" className="max-w-[80%] self-end rounded-2xl bg-muted px-4 py-2 wrap-anywhere whitespace-pre-wrap">
          {talk.words}
        </p>
      )}
      {!hands.typed && answers(live) ? (
        <Button variant="ghost" className={`-mt-2 self-end ${QUIET}`} onClick={() => (hands.untype(), reply(live!, talk.words, true))}>
          Send to {sendName(live!)}
        </Button>
      ) : null}
      {talk.reply ? (
        <div className="flex gap-3">
          <Face state={june} className="shrink-0 self-start text-base" still />
          <div className="min-w-0 flex-1">
            <ReplyMarkdown text={talk.reply} />
          </div>
        </div>
      ) : talk.failed ? (
        <p role="status" className="flex min-h-11 items-center gap-1 text-muted-foreground">
          June could not answer that.
          <Button variant="ghost" className="h-11 px-2 text-base" onClick={tryAgain}>
            Try again
          </Button>
        </p>
      ) : run ? (
        <p className="flex min-h-8 items-center">
          <WorkingDots label="June is reading" />
        </p>
      ) : null}
    </div>
  ) : null;
  // Another thing that takes the front's place is not pressed by a click meant for the one before.
  const place = useRef<{ id?: string; at: number }>({ at: 0 });
  if (front?.id !== place.current.id) place.current = { id: front?.id, at: place.current.id ? Date.now() : 0 };
  // The waiting things in the order of their lamps, which the arrow keys step through too.
  const waits = waiting.slice(0, LAMPS).flatMap((n) => (items.get(n.id) ? [{ id: n.id, at: items.get(n.id)!.last_at, subject: shown?.page.parts.find((p) => p.item === n.id)?.text ?? items.get(n.id)!.title }] : [])).sort((a, b) => a.at.localeCompare(b.at));
  // Every waiting thing in one order: those with a lamp as the lamps stand, then the rest.
  const order = [...waits.map((w) => w.id), ...waiting.slice(LAMPS).map((n) => n.id)];
  // How many more wait besides the one in front.
  const reach = front && order.includes(front.id) ? order.length - 1 : 0;
  const step = (by: number) => void (reach > 0 && dispatch(ui.workPicked(order[(order.indexOf(front!.id) + by + order.length) % order.length])));
  // Left and Right step between waiting things on the page of one thing, never under words being typed, and Up and Down between the rows of the list, from anywhere on the page.
  const key = useRef((_e: KeyboardEvent) => {});
  key.current = (e) => {
    const by = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -1, ArrowDown: 1 }[e.key];
    if (!by || !free(e)) return;
    if (e.key === "ArrowUp" || e.key === "ArrowDown") {
      if (!all) return;
      e.preventDefault();
      stepRow(by);
    } else if (!all && !typed && !e.repeat) step(by);
  };
  useEffect(() => {
    const press = (e: KeyboardEvent) => key.current(e);
    window.addEventListener("keydown", press);
    return () => window.removeEventListener("keydown", press);
  }, []);

  /** One line of what was done. Input: its words, what Undo does, and what counts from the moment the button is pressed down, however long it is held. */
  const line = (key: string, words?: string, undo?: () => void, atOnce?: () => void) => (
    <p key={key} className="flex min-h-8 items-center gap-1">
      <span className="truncate">{words}</span>
      {undo ? (
        <Button variant="ghost" className="h-8 shrink-0 px-2 text-base" onPointerDown={(e) => e.button === 0 && atOnce?.()} onKeyDown={(e) => e.key === " " && atOnce?.()} onClick={undo}>
          Undo
        </Button>
      ) : null}
    </p>
  );
  const everything = (words: string) => (
    <Button variant="ghost" className="-ml-2 h-11 px-2 text-base font-normal" onClick={() => setAll(true)}>
      {words} ›
    </Button>
  );
  const status = (
    <div role="status" className="min-h-8 max-w-full text-base text-muted-foreground">
      {/* What did not go stays until the owner has dealt with it, also after the window was closed. */}
      {unsent.map((u, at) => (
        <div key={at} className="mb-2 max-w-[640px]">
          <p className="wrap-anywhere text-foreground">{u.says}</p>
          {u.words ? <p className="wrap-anywhere whitespace-pre-wrap">{u.words}</p> : null}
          <div className="-ml-2 flex">
            {u.words ? (
              <Button variant="ghost" className={QUIET} onClick={() => dispatch(ui.workUnsentTaken({ at, back: true }))}>
                Back to the field
              </Button>
            ) : null}
            <Button variant="ghost" className={QUIET} onClick={() => dispatch(ui.workUnsentTaken({ at, back: false }))}>
              Put away
            </Button>
          </div>
        </div>
      ))}
      {out
        .filter((o) => o.stage !== "went")
        .map((o) => {
          const back = o.stage === "held" ? () => void dispatch(ui.workTakenBack(o.item.id)) : undefined;
          return line(o.item.id, o.words, back, back);
        })}
      {notice ? null : told ? line("told", told) : last ? line("marked", last.words, () => undo(last)) : null}
    </div>
  );

  return (
    <div data-pane className="group relative flex h-full min-h-0 flex-col" {...hand}>
      {shown && !down && !all && textEnd !== "full" ? (
        <DayField
          day={shown.day ?? []}
          goals={shown.page.goals ?? []}
          waits={waits}
          more={Math.max(0, waiting.length - LAMPS)}
          onMore={() => setAll(true)}
          front={front?.id}
          open={front ? undefined : goal}
          low={!!front || goal !== undefined || !!shown?.page.parts.some((p) => p.ready)}
          onPick={setGoal}
          onFront={(id) => dispatch(ui.workPicked(id))}
          top={textEnd}
          className="bottom-20"
        />
      ) : null}
      <p role="status" className="absolute top-1 right-8 flex items-center gap-2 text-ui text-muted-foreground">
        {data?.writing && !down ? (
          <>
            June is writing <WorkingDots />
          </>
        ) : null}
      </p>
      <Scroller bodyClassName="pt-8 pb-40">
        {!shown || down ? (
          // The list is here in a moment, so "Looking…" is said only when it is not.
          <div className={`${MEASURE} ${down ? "" : "animate-in delay-700 fill-mode-backwards fade-in"}`}>
            <Blank up={!down} loading={!down} empty="Looking…" />
          </div>
        ) : (
          <>
            {/* A screen reader hears the count, and which thing is in front each time that changes. */}
            <p role="status" className="sr-only">
              {needsYou(waiting.length)}
              {part && front ? `. ${part.text}` : ""}
            </p>
            {/* With something waiting the place turns to that one thing, and otherwise June says where the day stands. */}
            {all ? (
              <Everything
                items={[...items.values()]}
                parts={shown.page.parts}
                needs={waiting.map((n) => n.id)}
                doing={doing}
                onMonth={
                  days === WEEK
                    ? () => {
                        letGo();
                        setDays(MONTH);
                      }
                    : undefined
                }
                open={row}
                onOpen={setRow}
                onClose={() => setAll(false)}
                hands={hands}
              />
            ) : (
              <div className={`${COLUMN} flex flex-col items-start gap-2 pt-[3vh]`}>
                {part && front ? (
                  <div className="contents" onClickCapture={(e) => Date.now() - place.current.at < DEAF_MS && e.stopPropagation()}>
                    <Front key={front.id} part={part} item={front} hands={hands} />
                    <div className="flex w-full flex-wrap justify-between gap-x-6 px-1">
                      {everything(reach > 0 ? `${reach} more ${reach === 1 ? "waits" : "wait"}` : "Everything")}
                      <Running items={items} doing={doing} onOpen={openRow} />
                    </div>
                  </div>
                ) : (
                  <>
                    <Face state={june} className="mb-2 text-base" still />
                    <Rest work={shown} items={items} doing={doing} open={goal} onOpen={setGoal} onRow={openRow} hands={hands} />
                    {everything("Everything")}
                  </>
                )}
                <div ref={underCard} className="flex w-full flex-col items-start gap-2">
                  {talked}
                  {status}
                </div>
              </div>
            )}
          </>
        )}
      </Scroller>
      {/* A long list would hide the way back under it. */}
      {all ? (
        <div className="mx-auto max-h-[35vh] w-full max-w-[824px] shrink-0 overflow-auto px-8">
          {talked}
          {status}
        </div>
      ) : null}
      {/* The same box as a new chat, always there. Its words go to June with what is in front, unless it names somebody else. */}
      {/* An opened task has the box to itself: the question goes to its own chat, with which task it is, and the answer shows in its row. */}
      <Composer
        draftKey={useAppSelector(workField)}
        conversationId={onTask ? chat.id : cardChat}
        start={onTask ? chat.open : undefined}
        context={onTask ? taskContext(task) : undefined}
        fresh={!onTask}
        placeholder={to ? TELL : onTask ? "Ask June about this task" : answers(card) || card?.source === "draft" ? ANSWER_OR_ASK : undefined}
        said={begun.current.said}
        instead={to ? given : undefined}
        onAsked={onTask ? undefined : (words) => dispatch(ui.workTalked(words ? { words, at: Date.now(), said: begun.current.said, chat: cardChat } : undefined))}
        onEmptyEnter={enterAgain}
        to={to}
        about={to ? undefined : begun.current.name}
        onLeave={() => dispatch(ui.workAimed(undefined))}
      />
    </div>
  );
}
