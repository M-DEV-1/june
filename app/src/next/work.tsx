/** The Work page, what the window opens on: the one thing that needs the owner, as the daemon names it (see WorkPage in api.ts), with its answer under it, and everything else behind one press. */

import { actionsFor, notWaiting, verdictOf, YOUR_REPLY } from "../actions";
import { useEffect, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import { useSidebar } from "@/components/ui/sidebar";
import { useChangeHabitMutation, useHabitsQuery, useMarkWorkMutation, useNameGoalMutation, useWorkQuery, type PageGoal, type PagePart, type Work, type WorkItem } from "./api";
import { Composer } from "./chat-composer";
import { Blank, Scroller, MEASURE, useOpenLink } from "./parts";
import { needs as needing } from "../barwork";
import { askedParts, boxModel, boxSaid, DEAF_MS, needsYou, pullNumber, type Said } from "../box";
import { DayField } from "./day-field";
import { markPageSeen } from "../shared/seen";
import { Step } from "./step";
import { stageLacks, stepStage, stepTell, TELL } from "../step";
import { Face, useJuneState } from "./face";
import { isJobLive } from "../shared/job";
import { SidebarNotice } from "./sidebar";
import { sendWork, ui, useAppDispatch, useAppSelector, workField } from "./store";
import { Act, folder, MAIN, QUIET, Row, usePosted, useReply, type Hands } from "./work-row";
import { WorkingDots } from "./working-dots";

/** How far back the page looks at first and when asked for more, in days. */
export const WEEK = 7;
const MONTH = 30;

/** How long a line that says what just happened stays on the page, in milliseconds. */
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

/** The column the page's words stand in: wide, and from the left, so the day has the rest of the window. */
const COLUMN = "w-full max-w-[1040px] px-[clamp(24px,6vw,96px)]";

/** Something the owner marked here: the item, and what to say about it. */
type Marked = { item: WorkItem; words: string };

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
        <Button variant="secondary" className={`h-10 rounded-full px-4 text-base ${MAIN}`} disabled={isLoading} onClick={() => answer("yes")}>
          Yes
        </Button>
        <Button variant="ghost" className="h-10 px-2 text-base font-normal text-muted-foreground" disabled={isLoading} onClick={() => answer("no")}>
          No
        </Button>
      </div>
    </section>
  );
}

/** The page at rest: one sentence from June on what the owner is getting done, one quiet line on the jobs of hers that run, one on what she has ready, and under them the items of the goal that was opened from the sentence or from its hill. */
function Rest({ work, items, open, onOpen, onAll, hands }: { work: Work; items: Map<string, WorkItem>; open?: string; onOpen: (goal?: string) => void; onAll: () => void; hands: Hands }) {
  const { lead, ahead, goals = [] } = work.page;
  // June's own jobs that run now, never the owner's sessions: two by name, the rest as a count.
  const running = [...items.values()].filter((i) => i.source === "job" && i.running);
  const names = [...running.slice(0, 2).map((i) => i.title), ...(running.length > 2 ? [`${running.length - 2} more`] : [])].join(" · ");
  const goal = goals.find((g) => g.id === open);
  const step = work.page.parts.find((p) => stepStage(p));
  const [nameGoal] = useNameGoalMutation();
  return (
    <div className="w-full">
      <h1 className="max-w-[30ch] text-[clamp(26px,2.7vw,40px)] leading-[1.18] font-medium tracking-[-0.02em] text-pretty">{lead ? <Said text={lead} goals={goals} open={open} onOpen={onOpen} /> : work.page.at ? "Nothing needs you." : ""}</h1>
      {ahead ? <p className="mt-3 max-w-[60ch] text-lead text-pretty text-muted-foreground">{ahead}</p> : null}
      {running.length > 0 ? (
        <button type="button" onClick={onAll} aria-label={`June is running ${names}. Opens Everything.`} className="mt-3 flex max-w-full items-center gap-2 rounded-sm text-left text-base text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring">
          <WorkingDots />
          <span className="truncate">{names}</span>
        </button>
      ) : null}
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
          {goal.items.flatMap((id) => (items.has(id) ? [<Row key={id} item={items.get(id)!} hands={hands} />] : []))}
        </div>
      ) : null}
      <HabitOffer />
    </div>
  );
}

/** One thing that needs the owner: its project and pull request, its subject, what it is about, its question in its own words with a fold only for what is too long, and the answer given right here. */
function Front({ part, item, hands }: { part: PagePart; item: WorkItem; hands: Hands }) {
  const openLink = useOpenLink();
  const pull = pullNumber(item.pr);
  const [asked, rest] = askedParts(item.question ?? "", part.text, item.allow);
  // A review shows its verdict and what must be fixed where another item shows what it is about and its question.
  const verdict = item.review ? verdictOf(item.review) : undefined;
  return (
    <article className="w-full max-w-[640px] rounded-2xl border border-hairline-strong bg-card px-5 pt-4 pb-4">
      <h1 className="text-title text-pretty wrap-anywhere">{part.text}</h1>
      {asked && !verdict ? <blockquote className="mt-2 border-l-2 border-hairline-strong pl-3 text-base text-pretty wrap-anywhere whitespace-pre-wrap text-muted-foreground">{asked}</blockquote> : null}
      {(verdict?.says ?? part.about) ? <p className="mt-2 text-base text-pretty wrap-anywhere whitespace-pre-line">{verdict?.says ?? part.about}</p> : null}
      {verdict?.points.length ? (
        <ul className="mt-2 list-disc pl-5 text-base text-pretty wrap-anywhere">
          {verdict.points.map((p) => (
            <li key={p}>{p}</li>
          ))}
        </ul>
      ) : null}
      {item.message && !verdict ? (
        // It stands open when it holds the answer to their question, or June has written nothing about it yet.
        <details className="mt-2 text-base text-muted-foreground" open={item.answered || !part.about}>
          <summary className="w-fit cursor-pointer rounded-sm">The whole message</summary>
          <p className="pt-2 text-pretty wrap-anywhere whitespace-pre-wrap">{item.message}</p>
        </details>
      ) : (verdict ? verdict.rest : rest) ? (
        <details className="mt-2 text-base text-muted-foreground">
          <summary className="w-fit cursor-pointer rounded-sm">{verdict ? "Where and how to fix them" : "The rest of what it asked"}</summary>
          <p className="pt-2 text-pretty wrap-anywhere whitespace-pre-line">{verdict ? verdict.rest : rest}</p>
        </details>
      ) : null}
      {stepStage(part) ? (
        <div className="mt-3">
          <Step part={part} shown={!!item.message} second onDone={() => hands.mark(item, "done")} onTell={(lacks) => hands.aim(item, lacks)} />
        </div>
      ) : null}
      {/* The answers on the left, the project and pull request small on the right. */}
      <div className={`mt-3 flex gap-3 ${item.review ? "flex-col items-stretch" : "items-end justify-between"}`}>
        <div className="min-w-0 flex-1">
          <Act item={item} replies={part.replies} hands={hands} />
        </div>
        <p className={`flex shrink-0 gap-2 truncate pb-2 text-ui text-muted-foreground ${item.review ? "" : "max-w-[45%]"}`}>
          <span>{folder(item.dir) || (item.title === part.text ? "" : item.title)}</span>
          {item.review?.author ? <span>{item.review.author}</span> : null}
          {pull && item.pr ? (
            <button type="button" className="rounded-sm underline underline-offset-2 outline-none focus-visible:ring-2 focus-visible:ring-ring" onClick={() => openLink(item.pr!)}>
              pull request {pull}
            </button>
          ) : null}
        </p>
      </div>
    </article>
  );
}

/** Every item as a line of text, with the way to look further back. The word beside Menu opens it. */
function Everything({ items, days, onMonth, hands }: { items: WorkItem[]; days: number; onMonth: () => void; hands: Hands }) {
  return (
    <section aria-label="Everything" className="w-full max-w-[640px] rounded-xl bg-background px-3 py-1">
      {items.map((i) => (
        <Row key={i.id} item={i} hands={hands} />
      ))}
      {days === WEEK ? (
        <Button variant="ghost" className={`-ml-2 ${QUIET}`} onClick={onMonth}>
          Look back {MONTH} days
        </Button>
      ) : null}
    </section>
  );
}

export function WorkScreen() {
  const dispatch = useAppDispatch();
  const { open: railOpen, openMobile, isMobile, toggleSidebar } = useSidebar();
  const [days, setDays] = useState(WEEK);
  const { data, isError: down } = useWorkQuery(days);
  const { shown, hand, letGo } = useCalmWork(data);
  const [markWork] = useMarkWorkMutation();
  const [marked, setMarked] = useState<Marked[]>([]);
  const [drafts, setDrafts] = useState<Hands["drafts"]>({});
  // The page in front of the owner has been seen, which puts out the pill's lit dot for what was new on it: when it is drawn in a window in use, and when its window is come back to.
  useEffect(() => {
    const seen = () => shown && !document.hidden && document.hasFocus() && markPageSeen();
    seen();
    window.addEventListener("focus", seen);
    return () => window.removeEventListener("focus", seen);
  }, [shown]);
  const [goal, setGoal] = useState<string>();
  const [all, setAll] = useState(false);
  const june = useJuneState(!down);
  const notice = useAppSelector((s) => s.ui.notice);
  const liveNotice = useAppSelector((s) => s.ui.liveNotice);
  const picked = useAppSelector((s) => s.ui.workId);
  const jobs = useAppSelector((s) => s.progress.jobs);
  // A desktop job that asks something is in GET /work with its question.
  const deskJobs = Object.values(jobs)
    .filter((j) => j.id && isJobLive(j.state) && !j.question)
    .map((j): WorkItem => ({ id: `job:${j.id}`, state: "in_progress", running: true, source: "job", title: j.goal, last_at: new Date(j.startedAt).toISOString() }));
  const menuOpen = isMobile ? openMobile : railOpen;

  const send = (id: string, mark: "done" | "hidden" | "") =>
    markWork({ id, mark })
      .unwrap()
      .then(() => {
        letGo();
        return true;
      })
      .catch(() => {
        dispatch(ui.noticed({ text: "Could not change that item", kind: "error" }));
        return false;
      });
  const restore = (item: WorkItem) => void send(item.id, "").then((ok) => ok && setMarked((all) => all.filter((m) => m.item.id !== item.id)));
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
  const hands: Hands = {
    // A job that was set aside goes on once it is answered, so its next question should show again.
    send: (item, words, go, typed) => dispatch(sendWork({ item, words, typed }, () => go().then((went) => (went.done && item.state === "set_aside" && void send(item.id, ""), went)))),
    aim: (item, lacks) => dispatch(ui.workAimed({ name: lacks ? "June" : item.title, item, lacks })),
    told: (words) => dispatch(ui.workTold(words)),
    mark: (item, mark) =>
      void send(item.id, mark).then((ok) => {
        if (!ok) return;
        dispatch(ui.workTold(undefined));
        dispatch(ui.workPicked(undefined));
        setMarked((all) => [...all.filter((m) => m.item.id !== item.id), { item, words: `${mark === "done" ? "Marked done" : "Not now"}: ${item.title}` }]);
      }),
    answered: (item, words) => {
      if (item.state === "set_aside") void send(item.id, "");
      dispatch(ui.workTold(words));
      dispatch(ui.workPicked(undefined));
    },
    drafts,
    draft: (id, text) => setDrafts((d) => ({ ...d, [id]: text })),
  };

  const items = new Map([...(shown?.items ?? []), ...deskJobs].filter((i) => !out.some((o) => o.item.id === i.id)).map((i) => [i.id, i]));
  const waiting = needing([...items.values()], shown?.page);
  // What was picked in the bar is in front, and otherwise the first that needs the owner.
  // Words being typed stay with the thing they were begun under, unless another is picked.
  const typed = useAppSelector((s) => Boolean(s.ui.ask[workField(s)]));
  const begun = useRef<{ picked?: string; id?: string; said?: Said }>({});
  const under = typed && begun.current.picked === picked ? begun.current : undefined;
  const need = waiting.find((n) => n.id === (under?.id ?? picked)) ?? waiting[0];
  const part = shown?.page.parts.find((p) => p.item === need?.id);
  const front = part && items.get(part.item);
  // What is in front, as the box would say it, goes with what is typed to June, unless the list stands in its place.
  const box = shown && !all && boxModel({ needs: front && need ? [need] : [], page: shown.page });
  if (!under) begun.current = { picked, id: front?.id, said: box ? boxSaid(box) : undefined };
  // Typed words go to June, whatever is shown, unless "Answer in words" was pressed on an item. Then they go to it, and only while it still asks what the owner saw.
  const to = useAppSelector((s) => s.ui.workTo);
  const asks = to && items.get(to.item.id);
  const stillAsks = to?.lacks ? stageLacks(stepStage(shown?.page.parts.find((p) => p.item === to.item.id) ?? { item: to.item.id })) : asks && asks.question === to?.item.question && actionsFor(asks).answers;
  // With no words begun there is nothing to keep for something that has gone.
  useEffect(() => {
    if (to && shown && !typed && !stillAsks) dispatch(ui.workAimed(undefined));
  }, [to, shown, typed, stillAsks, dispatch]);
  const reply = useReply(hands);
  const posted = usePosted(202);
  const given = async (words: string) => {
    if (!to) return;
    dispatch(ui.workAimed(undefined));
    const says = to.lacks ? await stepTell(to.item.id, to.lacks, words, posted) : stillAsks ? reply(to.item, words, true) : notWaiting(to.name);
    if (says) dispatch(ui.workReturned({ to, says, words }));
  };
  // Another thing that takes the front's place is not pressed by a click meant for the one before.
  const place = useRef<{ id?: string; at: number }>({ at: 0 });
  if (front?.id !== place.current.id) place.current = { id: front?.id, at: place.current.id ? Date.now() : 0 };
  // The waiting things in the order of their lamps, which the button under the card and the arrow keys step through too.
  const waits = waiting.slice(0, LAMPS).flatMap((n) => (items.get(n.id) ? [{ id: n.id, at: items.get(n.id)!.last_at, subject: shown?.page.parts.find((p) => p.item === n.id)?.text ?? items.get(n.id)!.title }] : [])).sort((a, b) => a.at.localeCompare(b.at));
  // Every waiting thing in one order: those with a lamp as the lamps stand, then the rest.
  const order = [...waits.map((w) => w.id), ...waiting.slice(LAMPS).map((n) => n.id)];
  // How many more the button and the keys reach from the one in front.
  const reach = front && order.includes(front.id) ? order.length - 1 : 0;
  const step = useRef((_by: number) => {});
  step.current = (by) => void (reach > 0 && dispatch(ui.workPicked(order[(order.indexOf(front!.id) + by + order.length) % order.length])));
  // The keys step only on the page of one thing, and never under words that are being typed.
  const keyed = useRef(false);
  keyed.current = !typed && !all;
  // Left and Right step between waiting things from anywhere on the page, unless something else uses the key: a dialog on the page, a field with words, or a control that moves by arrows.
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if ((e.key !== "ArrowLeft" && e.key !== "ArrowRight") || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey || e.defaultPrevented || e.repeat || !keyed.current) return;
      if (document.querySelector('[role="dialog"], [role="alertdialog"]')) return;
      const on = document.activeElement as HTMLInputElement | null;
      const words = on?.matches('textarea, input:not([type]), input[type="text"], input[type="search"]');
      if (words ? on!.value !== "" : on?.closest('input, select, [contenteditable="true"], [role="menu"], [role="menubar"], [role="listbox"], [role="combobox"], [role="tablist"], [role="radiogroup"], [role="slider"], [role="tree"], [role="grid"]')) return;
      step.current(e.key === "ArrowRight" ? 1 : -1);
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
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
      {notice ? null : told ? line("told", told) : last ? line("marked", last.words, () => restore(last.item)) : null}
    </div>
  );

  return (
    <div data-pane className="group relative flex h-full min-h-0 flex-col" {...hand}>
      {shown && !down ? (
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
          className={`bottom-20 ${all ? "opacity-30" : ""}`}
        />
      ) : null}
      <header className="relative flex h-12 shrink-0 items-center justify-between px-2">
        <span className="flex">
          <Button variant="ghost" className={QUIET} aria-expanded={menuOpen} onClick={toggleSidebar}>
            Menu
          </Button>
          <Button variant="ghost" className={QUIET} aria-expanded={all} onClick={() => setAll(!all)}>
            Everything
          </Button>
        </span>
        <span role="status" className="flex items-center gap-2 px-2 text-base text-muted-foreground">
          {data?.writing && !down ? (
            <>
              June is writing <WorkingDots />
            </>
          ) : null}
        </span>
      </header>
      <Scroller bodyClassName="pt-8 pb-40">
        {!shown || down ? (
          // The list is here in a moment, so "Looking…" is said only when it is not.
          <div className={`${MEASURE} ${down ? "" : "animate-in delay-700 fill-mode-backwards fade-in"}`}>
            <Blank up={!down} loading={!down} empty="Looking…" />
          </div>
        ) : (
          <>
            <div className={`${COLUMN} flex flex-col items-start gap-4 pt-[5vh]`}>
              {/* A screen reader hears the count, and which thing is in front each time that changes. */}
              <p role="status" className="sr-only">
                {needsYou(waiting.length)}
                {part && front ? `. ${part.text}` : ""}
              </p>
              {/* With something waiting the place turns to that one thing, and otherwise June says where the day stands. */}
              {/* June's face goes with her own words: noticing when something waits, and otherwise what she is doing. */}
              {all ? null : <Face state={front ? "noticed" : june} className="text-base" still />}
              {all ? (
                <Everything
                  items={[...items.values()]}
                  days={days}
                  onMonth={() => {
                    letGo();
                    setDays(MONTH);
                  }}
                  hands={hands}
                />
              ) : part && front ? (
                <div className="contents" onClickCapture={(e) => Date.now() - place.current.at < DEAF_MS && e.stopPropagation()}>
                  <Front key={front.id} part={part} item={front} hands={hands} />
                  {/* More that waits is one press away without looking at the lamps. */}
                  {reach > 0 ? (
                    <Button variant="ghost" className={`-ml-2 ${QUIET}`} onClick={() => step.current(1)}>
                      {reach} more {reach === 1 ? "waits" : "wait"}
                    </Button>
                  ) : null}
                </div>
              ) : (
                <Rest work={shown} items={items} open={goal} onOpen={setGoal} onAll={() => setAll(true)} hands={hands} />
              )}
              {all ? null : status}
            </div>
          </>
        )}
      </Scroller>
      {/* A long list would hide the way back under it. */}
      {all ? <div className={`${COLUMN} shrink-0`}>{status}</div> : null}
      {/* The rail says these itself while it is open. */}
      {!menuOpen && (liveNotice || notice) ? (
        <div className="mx-auto w-full max-w-sm shrink-0 p-2">
          <SidebarNotice live={liveNotice} notice={notice} now={new Date()} />
        </div>
      ) : null}
      {/* The same box as a new chat, always there. Its words go to June with what is in front, unless it names somebody else. */}
      <Composer draftKey={useAppSelector(workField)} fresh wide={false} railed={false} placeholder={to ? (to.lacks ? TELL : YOUR_REPLY) : undefined} said={begun.current.said} instead={to ? given : undefined} to={to} onLeave={() => dispatch(ui.workAimed(undefined))} />
    </div>
  );
}
