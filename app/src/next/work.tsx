/** The Work page, what the window opens on. The daemon puts it in order (see WorkPage in api.ts), pile.tsx draws it, and this file keeps what the owner is doing to it. */

import { useEffect, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import { useSidebar } from "@/components/ui/sidebar";
import { useMarkWorkMutation, useWorkQuery, type PagePart, type Work, type WorkItem } from "./api";
import { Composer } from "./chat-composer";
import { Blank, Scroller, MEASURE } from "./parts";
import { Pile, type Cleared } from "./pile";
import { isJobLive } from "../shared/job";
import { SidebarNotice } from "./sidebar";
import { DRAFT_CHAT, ui, useAppDispatch, useAppSelector } from "./store";
import { Press, QUIET, Row, type Hands } from "./work-row";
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

/** Every item as a line of text, for what the pile only draws small, with the way to look further back. */
function Everything({ items, days, onMonth, hands }: { items: WorkItem[]; days: number; onMonth: () => void; hands: Hands }) {
  const [open, setOpen] = useState(false);
  return (
    <section aria-label="Everything" className="mx-auto mt-6 w-full max-w-[900px] px-6">
      {items.length > 0 ? (
        <Press open={open} onPress={() => setOpen(!open)} className="text-base text-muted-foreground">
          <span className="min-w-0 flex-1">Show as a list</span>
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
  const [picked, setPicked] = useState<string>();
  const [drafts, setDrafts] = useState<Hands["drafts"]>({});
  const { notice, liveNotice } = useAppSelector((s) => s.ui);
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
    setPicked(undefined);
  };
  const restore = (item: WorkItem) => void send(item.id, "").then((ok) => ok && setCleared((all) => all.filter((c) => c.item.id !== item.id)));
  const hands: Hands = {
    mark: (item, mark) => void send(item.id, mark).then((ok) => ok && clear({ item, words: `${mark === "done" ? "Marked done" : "Set aside"}: ${item.title}`, undo: () => restore(item) })),
    answered: (item, words) => {
      // The job goes on, so its next question should show again.
      if (item.state === "set_aside") void send(item.id, "");
      clear({ item, words });
    },
    drafts,
    draft: (id, text) => setDrafts((d) => ({ ...d, [id]: text })),
  };

  const parts = [...(shown?.page.parts ?? []), ...deskJobs.map((i): PagePart => ({ text: i.title, item: i.id, tier: "mine", why: ["june", "June is on it"] }))];
  const items = new Map([...(shown?.items ?? []), ...deskJobs].map((i) => [i.id, i]));
  // A half typed answer keeps its question in front, then what was picked, then the first that needs the owner.
  const front = parts.find((p) => drafts[p.item] && (p.tier === "now" || p.tier === "next")) ?? parts.find((p) => p.item === picked) ?? parts.find((p) => p.tier === "now" || p.tier === "next");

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
            <Pile page={{ ...shown.page, parts }} items={items} front={front} onPick={(id) => setPicked(id === picked ? undefined : id)} cleared={cleared} hands={hands} />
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
      <div className="pointer-events-none absolute inset-x-0 bottom-28 flex flex-col items-center gap-2 px-4">
        {/* The rail says these itself while it is open. */}
        {!menuOpen && (liveNotice || notice) ? (
          <div className="pointer-events-auto max-w-sm rounded-lg bg-popover p-2 shadow-md">
            <SidebarNotice live={liveNotice} notice={notice} now={new Date()} />
          </div>
        ) : null}
      </div>
      {/* The same box as a new chat: June answers, and starts whatever it is asked to start. */}
      <Composer draftKey={DRAFT_CHAT} fresh wide={false} railed={false} />
    </div>
  );
}
