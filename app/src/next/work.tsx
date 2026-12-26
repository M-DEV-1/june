/** The Work page, what the window opens on: the one thing that needs the owner, as the daemon names it (see WorkPage in api.ts), with its answer under it, and everything else behind one press. */

import { useEffect, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import { useSidebar } from "@/components/ui/sidebar";
import { useMarkWorkMutation, useWorkQuery, type PagePart, type Work, type WorkItem } from "./api";
import { Composer } from "./chat-composer";
import { Blank, Scroller, MEASURE } from "./parts";
import { needsYou } from "../box";
import { dots, type PixelId } from "../pixels";
import { isJobLive } from "../shared/job";
import { SidebarNotice } from "./sidebar";
import { DRAFT_CHAT, ui, useAppDispatch, useAppSelector } from "./store";
import { Act, Press, QUIET, Row, type Hands } from "./work-row";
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

/** Something the owner dealt with here: the item, what to say about it, and the way back where there is one. */
type Cleared = { item: WorkItem; words: string; undo?: () => void };

/** How often the dots are drawn again, in milliseconds. */
const DOTS_MS = 50;

/** The bar's moving dots, as the page's one picture. */
function Dots({ id }: { id: PixelId }) {
  const canvas = useRef<HTMLCanvasElement>(null);
  useEffect(() => {
    const began = Date.now();
    const draw = () => canvas.current && dots(canvas.current, id, (Date.now() - began) / 1000);
    draw();
    const timer = setInterval(draw, DOTS_MS);
    return () => clearInterval(timer);
  }, [id]);
  return <canvas ref={canvas} aria-hidden="true" />;
}

/** One thing that needs the owner: June's line, the item's own words behind a fold, and the answer given right here. */
function Front({ part, item, hands }: { part: PagePart; item: WorkItem; hands: Hands }) {
  const where = [item.title, item.dir?.split(/[\\/]/).pop()].filter(Boolean).join(" · ");
  return (
    <article key={item.id} className="w-full animate-in duration-300 fade-in slide-in-from-right-8">
      <h1 className="text-title text-pretty wrap-anywhere">{part.text}</h1>
      <details className="my-3 text-base text-muted-foreground">
        <summary className="w-fit cursor-pointer rounded-sm">What it asked</summary>
        <p className="pt-2 text-pretty wrap-anywhere text-foreground">{item.question}</p>
        <p className="pt-1 wrap-anywhere">{where}</p>
      </details>
      <Act item={item} replies={part.replies} hands={hands} />
      {item.asks ? (
        <Button variant="ghost" className={`-ml-2 ${QUIET}`} onClick={() => hands.mark(item, "hidden")}>
          Not now
        </Button>
      ) : null}
    </article>
  );
}

/** Every item as a line of text, one press away, with the way to look further back. */
function Everything({ items, days, onMonth, hands }: { items: WorkItem[]; days: number; onMonth: () => void; hands: Hands }) {
  const [open, setOpen] = useState(false);
  return (
    <section aria-label="Everything" className="mx-auto mt-10 w-full max-w-[640px] px-6">
      {items.length > 0 ? (
        <Press open={open} onPress={() => setOpen(!open)} className="text-base text-muted-foreground">
          <span className="min-w-0 flex-1">Everything</span>
        </Press>
      ) : null}
      {open ? items.map((i) => <Row key={i.id} item={i} hands={hands} />) : null}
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
  const needs = shown?.page.needs ?? [];
  // What was picked in the bar is in front, and otherwise the first that needs the owner.
  const part = shown?.page.parts.find((p) => p.item === (picked && needs.includes(picked) ? picked : needs[0]));
  const front = part && items.get(part.item);
  const last = cleared[cleared.length - 1];

  return (
    <div data-pane className="relative flex h-full min-h-0 flex-col" {...hand}>
      <header className="flex h-12 shrink-0 items-center justify-between px-2">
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
      <Scroller bodyClassName="pt-8 pb-10">
        {!shown || down ? (
          <div className={MEASURE}>
            <Blank up={!down} loading={!down} empty="Looking…" />
          </div>
        ) : (
          <>
            <div className="mx-auto flex w-full max-w-[640px] flex-col items-start gap-4 px-6 pt-[8vh]">
              <Dots id={front ? "wait" : "rest"} />
              <p role="status" className="text-base text-muted-foreground">
                {front ? needsYou(shown.page) : ""}
              </p>
              {part && front ? <Front key={front.id} part={part} item={front} hands={hands} /> : <h1 className="animate-in text-title duration-500 fade-in">Nothing needs you.</h1>}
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
      {/* The same box as a new chat: June answers, and starts whatever it is asked to start. */}
      <Composer draftKey={DRAFT_CHAT} fresh wide={false} railed={false} />
    </div>
  );
}
