/** The Work page, what the window opens on. June writes it (see WorkPage in api.ts), compose in work-page.ts keeps it true, and this file draws it. */

import { useEffect, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import { useSidebar } from "@/components/ui/sidebar";
import { useMarkWorkMutation, useStartCodeMutation, useWorkQuery, type WorkItem, type WorkPage } from "./api";
import { Composer } from "./chat-composer";
import { keyed } from "./format";
import { Blank, Scroller, MEASURE } from "./parts";
import { isJobLive } from "../shared/job";
import { SidebarNotice } from "./sidebar";
import { DRAFT_CHAT, ui, useAppDispatch, useAppSelector } from "./store";
import { compose, plainLines, standings, type Line, type Standings } from "./work-page";
import { Act, Detail, folder, Press, QUIET, Row, type Hands } from "./work-row";
import { WorkingGrid } from "./working-grid";

/** How far back the page looks at first and when asked for more, in days. */
const WEEK = 7;
const MONTH = 30;

/** The largest of the page's three sizes. The others are text-lead for a sentence and text-base for the rest. */
const LEAD = "text-title font-medium";

/** How long after the pointer last moved over something that can be pressed the page may change again, in milliseconds. */
const HAND_RESTS_MS = 3000;

/** The page to draw: the newest one June wrote, held back while the owner is typing or pointing at something, with how the items stood when it was first shown. */
function useCalmPage(page: WorkPage | null | undefined, items: WorkItem[] | undefined) {
  const [shown, setShown] = useState<{ page: WorkPage | null; then: Standings }>();
  const [typing, setTyping] = useState(false);
  const [pointing, setPointing] = useState(false);
  const rest = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(rest.current), []);
  useEffect(() => {
    if (page === undefined || !items || (shown && shown.page?.at === page?.at)) return;
    if (shown && (typing || pointing)) return;
    setShown({ page, then: standings(items) });
  }, [page, items, shown, typing, pointing]);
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
  return { shown, hand };
}

/** The thing June offers to do now, with what she would do under it, because words from outside can shape it. The page's time and the offer name the press, so it stays pressed when the owner comes back. */
function Offer({ offer, at }: { offer: NonNullable<Line["offer"]>; at?: string }) {
  const dispatch = useAppDispatch();
  const [start, { isLoading, isSuccess }] = useStartCodeMutation({ fixedCacheKey: `${at} ${offer.dir} ${offer.goal}` });
  return (
    <div className="py-1 text-base">
      <Button className="h-auto min-h-10 max-w-full shrink px-4 py-2 text-base wrap-anywhere whitespace-normal" disabled={isLoading || isSuccess} onClick={() => void start({ goal: offer.goal, dir: offer.dir }).unwrap().catch(() => dispatch(ui.noticed({ text: "Could not start that job", kind: "error" })))}>
        {isSuccess ? "Started" : offer.label}
      </Button>
      <p className="py-2 wrap-anywhere text-muted-foreground" title={offer.dir}>
        In {folder(offer.dir)}: {offer.goal}
      </p>
    </div>
  );
}

/** One sentence of the page. About one item it opens what is behind that item, and about several it opens them as a list. An open one shows what can be done at once. */
function Part({ line, leads, hands }: { line: Line; leads?: boolean; hands: Hands }) {
  const [pressed, setPressed] = useState(false);
  const one = line.items.length === 1 ? line.items[0] : undefined;
  const size = `text-pretty ${leads ? LEAD : "text-lead"}`;
  const sentence =
    one || (line.items.length > 0 && !line.open) ? (
      <Press open={pressed} onPress={() => setPressed(!pressed)} running={line.items.some((i) => i.running)} className={size}>
        <span className="min-w-0 flex-1 break-words">{line.text}</span>
      </Press>
    ) : (
      <span className={`block py-2 break-words ${size}`}>{line.text}</span>
    );
  return (
    <section>
      {leads ? <h1>{sentence}</h1> : sentence}
      {one && pressed ? <Detail item={one} said={line.text} hands={hands} /> : null}
      {!line.open && !pressed ? null : one ? <Act item={one} replies={line.replies} hands={hands} /> : line.items.map((i) => <Row key={i.id} item={i} hands={hands} />)}
      {line.offer ? <Offer offer={line.offer} at={line.at} /> : null}
    </section>
  );
}

/** Everything June's page does not mention, as one counted line that opens into one line for each state, with the way to look further back. */
function Rest({ items, days, onMonth, hands }: { items: WorkItem[]; days: number; onMonth: () => void; hands: Hands }) {
  const [open, setOpen] = useState(false);
  const lines = plainLines(items);
  return (
    <section aria-label="Everything else">
      {items.length > 0 ? (
        <Press open={open} onPress={() => setOpen(!open)} className="text-base text-muted-foreground">
          <span className="min-w-0 flex-1">
            {items.length} more: {lines.map((l) => l.text).join(", ")}
          </span>
        </Press>
      ) : null}
      {open ? lines.map((l) => <Part key={l.text} line={l} hands={hands} />) : null}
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
  const { shown, hand } = useCalmPage(data?.page, data?.items);
  const [markWork] = useMarkWorkMutation();
  const [marked, setMarked] = useState<{ item: WorkItem; mark: "done" | "hidden" }>();
  const [drafts, setDrafts] = useState<Record<string, string>>({});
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
      .then(() => true)
      .catch(() => {
        dispatch(ui.noticed({ text: "Could not change that item", kind: "error" }));
        return false;
      });
  const hands: Hands = {
    mark: (item, mark) => void send(item.id, mark).then((ok) => ok && setMarked(mark ? { item, mark } : undefined)),
    drafts,
    draft: (id, text) => setDrafts((d) => ({ ...d, [id]: text })),
  };

  const typed = Object.keys(drafts).find((id) => drafts[id]);
  const said = data && shown ? compose(data.items, shown.page, shown.then, typed) : undefined;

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
        <div className={MEASURE}>
          {!said || down ? (
            <Blank up={!down} loading={!down} empty="Looking…" />
          ) : (
            <>
              {said.lead ? <h1 className={`mb-6 text-pretty break-words ${LEAD}`}>{said.lead}</h1> : null}
              <div className="flex flex-col gap-1">
                {keyed(said.lines, (l) => l.items[0]?.id ?? l.text).map(({ key, item: line }, n) => (
                  <Part key={key} line={line} leads={!said.lead && n === 0} hands={hands} />
                ))}
                {[...said.moved, ...deskJobs].map((i) => (
                  <Row key={i.id} item={i} quiet hands={hands} />
                ))}
                <Rest items={said.rest} days={days} onMonth={() => setDays(MONTH)} hands={hands} />
              </div>
            </>
          )}
        </div>
      </Scroller>
      <div className="pointer-events-none absolute inset-x-0 bottom-28 flex flex-col items-center gap-2 px-4">
        {/* The rail says these itself while it is open. */}
        {!menuOpen && (liveNotice || notice) ? (
          <div className="pointer-events-auto max-w-sm rounded-lg bg-popover p-2 shadow-md">
            <SidebarNotice live={liveNotice} notice={notice} now={new Date()} />
          </div>
        ) : null}
        {marked ? (
          <div role="status" className="pointer-events-auto flex max-w-full items-center gap-2 rounded-lg bg-popover py-1 pr-1 pl-4 shadow-md">
            <span className="truncate text-base" title={marked.item.title}>
              {marked.mark === "done" ? "Marked done" : "Set aside"}: {marked.item.title}
            </span>
            <Button variant="ghost" className="h-8" onClick={() => void send(marked.item.id, "").then((ok) => ok && setMarked(undefined))}>
              Undo
            </Button>
          </div>
        ) : null}
      </div>
      {/* The same box as a new chat: June answers, and starts whatever it is asked to start. */}
      <Composer draftKey={DRAFT_CHAT} fresh wide={false} railed={false} />
    </div>
  );
}
