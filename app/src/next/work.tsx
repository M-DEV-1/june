/** The Work page, what the window opens on: the one thing that needs the owner, as the daemon names it (see WorkPage in api.ts), with its answer under it, and everything else behind one press. */

import { useEffect, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import { useSidebar } from "@/components/ui/sidebar";
import { useMarkWorkMutation, useWorkQuery, type PagePart, type Work, type WorkItem } from "./api";
import { Composer } from "./chat-composer";
import { Blank, Scroller, MEASURE, useOpenLink } from "./parts";
import { needs as needing } from "../barwork";
import { askedParts, needsYou, pullNumber } from "../box";
import { D, paint } from "../pixels";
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

/** Something the owner dealt with here: the item, what to say about it, and the way back where there is one. */
type Cleared = { item: WorkItem; words: string; undo?: () => void };

/** How often the field is drawn while a square forms, leaves or moves and while it only ripples, and how long after the last pointer move, key or change it stops being drawn, in milliseconds. */
const [MOVING_MS, RESTING_MS, STILL_AFTER_MS] = [50, 160, 20_000];
/** The dot field in dots, the square one waiting item has in it, how far apart the squares start, and how far apart the dots are in pixels. */
const [COLS, ROWS, SQUARE, STEP, PITCH] = [61, 9, 7, 9, 7];
/** How long a square takes to form, and how long one dealt with takes to draw in to its middle dot and go, in seconds. */
const [FORMS, LEAVES] = [0.4, 0.9];
/** How many squares the field has room for. With more waiting, the words under it give the number. */
const FIT = Math.floor((COLS + STEP - SQUARE) / STEP);

/** One waiting item's square: where it is now in columns, when it formed, and when it was dealt with. */
type Square = { id: string; x: number; born: number; gone?: number };

/** The page's picture: one rippling square of the bar's dots for each thing that waits, the first one brightest. One dealt with draws in to its middle dot and goes out, then the rest move up, and with none waiting a slow wave crosses the field. It stands still for a reader who asked for less motion, while the page is hidden, and once nothing has moved for a while. The count is said in words for a screen reader, once each time it changes. */
function Field({ needs }: { needs: string[] }) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const squares = useRef<Square[]>([]);
  const waiting = useRef(needs);
  waiting.current = needs;
  const listed = needs.join(" ");
  useEffect(() => {
    const still = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    const draw = () => {
      if (!canvas.current || document.hidden) return false;
      const t = Date.now() / 1000;
      const ids = waiting.current.slice(0, FIT);
      const kept = squares.current.filter((s) => (s.gone === undefined ? true : !still && t - s.gone < LEAVES));
      for (const s of kept) if (s.gone === undefined && !ids.includes(s.id)) s.gone = t;
      ids.forEach((id, n) => kept.some((s) => s.id === id && s.gone === undefined) || kept.push({ id, x: (n + kept.filter((s) => s.gone !== undefined).length) * STEP, born: still ? 0 : t }));
      // The rest keep their places until the one dealt with has gone, then move up.
      const leaving = kept.filter((s) => s.gone !== undefined).length;
      for (const s of kept) if (s.gone === undefined) s.x = still ? ids.indexOf(s.id) * STEP : s.x + ((ids.indexOf(s.id) + leaving) * STEP - s.x) * 0.2;
      squares.current = still ? kept.filter((s) => s.gone === undefined) : kept;
      const at = still ? 1.2 : t;
      paint(canvas.current, COLS, ROWS, (c, r) => {
        for (const s of squares.current) {
          const [x, y] = [c - Math.round(s.x), r - 1];
          if (x < 0 || x >= SQUARE || y < 0 || y >= SQUARE) continue;
          const left = s.gone === undefined ? 1 : 1 - (t - s.gone) / LEAVES;
          if (left < 1) return [Math.max(0, 1 - Math.abs(Math.hypot(x - 3, y - 3) - 3.2 * left) * 0.85) * (0.3 + 0.7 * left), "a"];
          const first = ids[0] === s.id;
          return [D.wait[2](x, y, first ? at : 1.2)[0] * (first ? 1 : 0.45) * Math.min(1, (t - s.born) / FORMS), "a"];
        }
        return squares.current.length > 0 ? [0, "v"] : [0.1 + 0.5 * Math.max(0, Math.sin(c * 0.3 - at * 0.8 + Math.sin(r * 0.7 + at * 0.4))) ** 2, "v"];
      }, PITCH);
      return squares.current.some((s) => s.gone !== undefined || t - s.born < FORMS || Math.abs((ids.indexOf(s.id) + leaving) * STEP - s.x) > 0.05);
    };
    let timer: ReturnType<typeof setTimeout> | undefined;
    let woke = Date.now();
    const tick = () => {
      const moving = draw();
      timer = still || (!moving && Date.now() - woke > STILL_AFTER_MS) ? undefined : setTimeout(tick, moving ? MOVING_MS : RESTING_MS);
    };
    const wake = () => {
      woke = Date.now();
      if (timer === undefined && !still) tick();
    };
    tick();
    const signs = ["pointermove", "keydown", "visibilitychange"];
    for (const sign of signs) document.addEventListener(sign, wake);
    return () => {
      clearTimeout(timer);
      for (const sign of signs) document.removeEventListener(sign, wake);
    };
  }, [listed]);
  return (
    <>
      <canvas ref={canvas} aria-hidden="true" className="max-w-full" />
      <p role="status" className={needs.length > FIT ? "text-base text-muted-foreground" : "sr-only"}>
        {needsYou(needs.length)}
      </p>
    </>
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
  const waiting = needing([...items.values()], shown?.page);
  // What was picked in the bar is in front, and otherwise the first that needs the owner.
  const need = waiting.find((n) => n.id === picked) ?? waiting[0];
  const part = shown?.page.parts.find((p) => p.item === need?.id);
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
      <Scroller bodyClassName="pt-8 pb-40">
        {!shown || down ? (
          <div className={MEASURE}>
            <Blank up={!down} loading={!down} empty="Looking…" />
          </div>
        ) : (
          <>
            <div className="mx-auto flex w-full max-w-[640px] flex-col items-start gap-4 px-6 pt-[8vh]">
              <Field needs={waiting.map((n) => n.id)} />
              {/* With nothing waiting the dots say so, and June's own sentence stands if she wrote one. */}
              {part && front ? <Front key={front.id} part={part} item={front} hands={hands} /> : shown.page.lead ? <h1 className="line-clamp-2 animate-in text-title text-pretty duration-500 fade-in">{shown.page.lead}</h1> : null}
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
