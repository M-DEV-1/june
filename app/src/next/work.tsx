/** The Work page, what the window opens on: the one thing that needs the owner, as the daemon names it (see WorkPage in api.ts), with its answer under it, and everything else behind one press. */

import { useEffect, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import { useSidebar } from "@/components/ui/sidebar";
import { useMarkWorkMutation, useWorkQuery, type PagePart, type Work, type WorkItem } from "./api";
import { Composer } from "./chat-composer";
import { Blank, Scroller, MEASURE, useOpenLink } from "./parts";
import { needs as needing } from "../barwork";
import { askedParts, needsYou, pullNumber } from "../box";
import { DayField } from "./day-field";
import { isJobLive } from "../shared/job";
import { SidebarNotice } from "./sidebar";
import { DRAFT_CHAT, ui, useAppDispatch, useAppSelector } from "./store";
import { Act, folder, Press, QUIET, Row, type Hands } from "./work-row";
import { WorkingGrid } from "./working-grid";

/** How far back the page looks at first and when asked for more, in days. */
const WEEK = 7;
const MONTH = 30;

/** How long after the pointer last moved over something that can be pressed the page may change again, in milliseconds. */
const HAND_RESTS_MS = 3000;

/** What to draw: the newest list and page, held back while the owner is typing or pointing at something, unless an item that needs them has changed. */
function useCalmWork(data: Work | undefined) {
  const [shown, setShown] = useState<Work>();
  const [typing, setTyping] = useState(false);
  const [pointing, setPointing] = useState(false);
  const rest = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(rest.current), []);
  useEffect(() => {
    if (!data || data === shown) return;
    const holds = shown?.items.every((i) => i.state !== "needs_you" || data.items.some((d) => d.id === i.id && d.state === i.state && d.question === i.question && d.draft === i.draft));
    if (holds && (typing || pointing)) return;
    setShown(data);
  }, [data, shown, typing, pointing]);
  const field = (e: { target: EventTarget }) => setTyping((e.target as HTMLInputElement).value?.length > 0);
  const hand = {
    onInput: field,
    onFocus: field,
    onBlur: () => setTyping(false),
    onPointerMove: (e: React.PointerEvent) => {
      if (!(e.target as Element).closest("button, a, input, textarea")) return;
      setPointing(true);
      clearTimeout(rest.current);
      rest.current = setTimeout(() => setPointing(false), HAND_RESTS_MS);
    },
  };
  return { shown, hand, letGo: () => setPointing(false) };
}

/** The column the page's words stand in: wide, and from the left, so the day has the rest of the window. */
const COLUMN = "w-full max-w-[1040px] px-[clamp(24px,6vw,96px)]";

/** Something the owner dealt with here: the item, what to say about it, and the way back where there is one. */
type Cleared = { item: WorkItem; words: string; undo?: () => void };

/** The page at rest: what June says about the day, what she got ready without being asked, and under them each goal, which opens to its items and each item to its session. */
function Rest({ work, items, open, onOpen, hands }: { work: Work; items: Map<string, WorkItem>; open?: number; onOpen: (goal?: number) => void; hands: Hands }) {
  const { lead, ahead, goals = [] } = work.page;
  return (
    <div className="w-full animate-in duration-500 fade-in">
      <h1 className="max-w-[34ch] text-[clamp(24px,2.5vw,36px)] leading-[1.2] font-medium tracking-[-0.02em] text-pretty">{lead || (items.size === 0 ? "Nothing has started yet today." : "")}</h1>
      {ahead ? <p className="mt-4 max-w-[52ch] text-lead text-pretty text-muted-foreground">{ahead}</p> : null}
      {lead && goals.length > 0 ? (
        <div className={`mt-6 max-w-[640px] rounded-xl ${open === undefined ? "" : "bg-background/85 backdrop-blur-sm"}`}>
          {goals.map((g, n) => (
            <div key={g.name}>
              <Press open={open === n} onPress={() => onOpen(open === n ? undefined : n)} className="text-base">
                <span className="min-w-0 flex-1">{g.text}</span>
              </Press>
              {open === n ? <div className="pl-3">{g.items.flatMap((id) => (items.has(id) ? [<Row key={id} item={items.get(id)!} hands={hands} />] : []))}</div> : null}
            </div>
          ))}
        </div>
      ) : null}
    </div>
  );
}

/** One thing that needs the owner: its project and pull request, its subject, what it is about, its question in its own words with a fold only for what is too long, and the answer given right here. */
function Front({ part, item, hands }: { part: PagePart; item: WorkItem; hands: Hands }) {
  const openLink = useOpenLink();
  const pull = pullNumber(item.pr);
  const [asked, rest] = askedParts(item.question ?? "");
  return (
    <article className="w-full animate-in duration-300 fade-in slide-in-from-right-8">
      <p className="flex gap-2 text-base text-muted-foreground">
        <span className="font-medium text-foreground">{folder(item.dir) || item.title}</span>
        {pull && item.pr ? (
          <button type="button" className="rounded-sm underline underline-offset-2 outline-none focus-visible:ring-2 focus-visible:ring-ring" onClick={() => openLink(item.pr!)}>
            pull request {pull}
          </button>
        ) : null}
      </p>
      <h1 className="my-2 text-title text-pretty wrap-anywhere">{part.text}</h1>
      {part.about ? <p className="text-lead text-pretty wrap-anywhere">{part.about}</p> : null}
      {asked ? <blockquote className="my-3 border-l-2 border-hairline-strong pl-3 text-base text-pretty wrap-anywhere text-muted-foreground">{asked}</blockquote> : null}
      {rest ? (
        <details className="mb-3 text-base text-muted-foreground">
          <summary className="w-fit cursor-pointer rounded-sm">The rest of what it asked</summary>
          <p className="pt-2 text-pretty wrap-anywhere">{rest}</p>
        </details>
      ) : null}
      <Act item={item} replies={part.replies} hands={hands} />
    </article>
  );
}

/** Every item as a line of text, one press away, with the way to look further back. */
function Everything({ items, days, onMonth, hands }: { items: WorkItem[]; days: number; onMonth: () => void; hands: Hands }) {
  const [open, setOpen] = useState(false);
  return (
    <section aria-label="Everything" className={`${COLUMN} mt-1`}>
      {items.length > 0 ? (
        <Press open={open} onPress={() => setOpen(!open)} className="max-w-[640px] text-base text-muted-foreground">
          <span className="min-w-0 flex-1">Everything</span>
        </Press>
      ) : null}
      {open ? <div className="max-w-[640px] rounded-xl bg-background/85 backdrop-blur-sm">{items.map((i) => <Row key={i.id} item={i} hands={hands} />)}</div> : null}
      {days === WEEK && (open || items.length === 0) ? (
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
  const [cleared, setCleared] = useState<Cleared[]>([]);
  const [drafts, setDrafts] = useState<Hands["drafts"]>({});
  const [goal, setGoal] = useState<number>();
  const { notice, liveNotice, workId: picked } = useAppSelector((s) => s.ui);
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
  const clear = (c: Cleared) => {
    setCleared((all) => [...all.filter((o) => o.item.id !== c.item.id), c]);
    dispatch(ui.workPicked(undefined));
  };
  const restore = (item: WorkItem) => void send(item.id, "").then((ok) => ok && setCleared((all) => all.filter((c) => c.item.id !== item.id)));
  const hands: Hands = {
    mark: (item, mark) => void send(item.id, mark).then((ok) => ok && clear({ item, words: `${mark === "done" ? "Marked done" : "Not now"}: ${item.title}`, undo: () => restore(item) })),
    answered: (item, words) => {
      // The job goes on, so its next question should show again.
      if (item.state === "set_aside") void send(item.id, "");
      clear({ item, words });
    },
    drafts,
    draft: (id, text) => setDrafts((d) => ({ ...d, [id]: text })),
  };

  const items = new Map([...(shown?.items ?? []), ...deskJobs].map((i) => [i.id, i]));
  const waiting = needing([...items.values()], shown?.page);
  // What was picked in the bar is in front, and otherwise the first that needs the owner.
  const need = waiting.find((n) => n.id === picked) ?? waiting[0];
  const part = shown?.page.parts.find((p) => p.item === need?.id);
  const front = part && items.get(part.item);
  const last = cleared[cleared.length - 1];

  return (
    <div data-pane className="group relative flex h-full min-h-0 flex-col" {...hand}>
      {shown && !down ? <DayField day={shown.day ?? []} names={shown.page.goals?.map((g) => g.name) ?? []} waits={waiting.flatMap((n) => (items.get(n.id) ? [items.get(n.id)!.last_at] : []))} open={front ? undefined : goal} onPick={setGoal} className={front ? "opacity-70" : goal !== undefined ? "opacity-35" : "group-has-[section_[aria-expanded=true]]:opacity-35"} /> : null}
      <header className="relative flex h-12 shrink-0 items-center justify-between px-2">
        <Button variant="ghost" className={QUIET} aria-expanded={menuOpen} onClick={toggleSidebar}>
          Menu
        </Button>
        <span role="status" className="flex items-center gap-2 px-2 text-base text-muted-foreground">
          {data?.writing && !down ? (
            <>
              June is writing <WorkingGrid width={4} />
            </>
          ) : null}
        </span>
      </header>
      <Scroller bodyClassName="pt-8 pb-40">
        {!shown || down ? (
          <div className={MEASURE}>
            <Blank up={!down} loading={!down} empty="Looking…" />
          </div>
        ) : (
          <>
            <div className={`${COLUMN} flex flex-col items-start gap-4 pt-[5vh]`}>
              <p role="status" className="sr-only">
                {needsYou(waiting.length)}
              </p>
              {/* With something waiting the place turns to that one thing, and otherwise June says where the day stands. */}
              {part && front ? (
                <div className="w-full max-w-[640px] rounded-xl bg-background/80 backdrop-blur-sm">
                  <Front key={front.id} part={part} item={front} hands={hands} />
                </div>
              ) : (
                <Rest work={shown} items={items} open={goal} onOpen={setGoal} hands={hands} />
              )}
              <p role="status" className="flex min-h-8 items-center gap-1 text-base text-muted-foreground">
                {last ? <span className="truncate">{last.words}</span> : null}
                {last?.undo ? (
                  <Button variant="ghost" className="h-8 px-2 text-base" onClick={last.undo}>
                    Undo
                  </Button>
                ) : null}
              </p>
            </div>
            <Everything
              items={[...items.values()]}
              days={days}
              onMonth={() => {
                letGo();
                setDays(MONTH);
              }}
              hands={hands}
            />
          </>
        )}
      </Scroller>
      {/* The rail says these itself while it is open. */}
      {!menuOpen && (liveNotice || notice) ? (
        <div className="mx-auto w-full max-w-sm shrink-0 p-2">
          <SidebarNotice live={liveNotice} notice={notice} now={new Date()} />
        </div>
      ) : null}
      {/* The same box as a new chat. A job's question in front has its own answer field, which is then the only one. */}
      {front?.asks ? null : <Composer draftKey={DRAFT_CHAT} fresh wide={false} railed={false} />}
    </div>
  );
}
