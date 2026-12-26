/** The Work page drawn as a pile: a block for every item in the colour of its reason, and the one in front as a card. */

import { useEffect, useRef, useState, type KeyboardEvent } from "react";

import { Button } from "@/components/ui/button";
import { useCodeJobQuery, type PagePart, type WorkItem, type WorkPage } from "./api";
import { waited } from "./format";
import { Act, Detail, jobId, Offer, prepared, type Hands } from "./work-row";

/** Something the owner dealt with here: the item, what to say about it, and the way back where there is one. */
export type Cleared = { item: WorkItem; words: string; undo?: () => void };

/** The colour of each reason, and its sign of five by five dots. */
const REASONS: Record<PagePart["why"][0], [colour: string, sign: string]> = {
  blocks: ["text-destructive", "11100 11100 00111 00111 00111"],
  failed: ["text-destructive", "10000 11000 11100 11110 11111"],
  time: ["text-primary", "01110 10101 10111 10001 01110"],
  waits: ["text-work", "11111 11111 11111 01100 01000"],
  june: ["text-muted-foreground", "00000 10101 00000 10101 00000"],
  later: ["text-foreground", "00000 00000 10101 00000 00000"],
};

const BLOCKS: Record<PagePart["tier"], string> = {
  now: "size-9.5 bg-current",
  next: "size-9.5 shadow-[inset_0_0_0_5px_currentColor]",
  mine: "size-9.5 bg-[radial-gradient(currentColor_2px,transparent_2.5px)] bg-size-[9.5px_9.5px]",
  later: "size-[17px] rounded-[2px] bg-current opacity-[.13] hover:opacity-40 focus-visible:opacity-100",
};

/** How many finished blocks are drawn under the line. The words beside them say the whole number. */
const GROUND = 80;

const CARD = "shadow-[0_0_0_1.5px_var(--foreground)]";
/** How many things are for now, in words. The daemon puts at most three there. */
const NEED = ["Nothing urgent", "One needs you", "Two need you", "Three need you"];

const DECK = "shadow-[0_0_0_1.5px_var(--foreground),6px_6px_0_-1.5px_var(--background),6px_6px_0_0_var(--muted-foreground),12px_12px_0_-1.5px_var(--background),12px_12px_0_0_var(--border-strong)]";

/** Why a part is where it is, with how long it has waited or how long is left. */
function Why({ part, item }: { part: PagePart; item: WorkItem }) {
  const [kind, words] = part.why;
  const now = new Date();
  const left = part.when && Date.parse(part.when) > now.getTime() ? `, in ${waited(now.toISOString(), new Date(part.when))}` : "";
  return (
    <span className="flex items-center gap-2 text-base text-muted-foreground">
      <svg width="12" height="12" viewBox="0 0 5 5" fill="currentColor" aria-hidden="true" className={`shrink-0 ${REASONS[kind][0]}`}>
        {[...REASONS[kind][1].split(" ").join("")].map((on, n) => (on === "1" ? <rect key={n} x={n % 5} y={Math.floor(n / 5)} width=".86" height=".86" /> : null))}
      </svg>
      {words}
      {kind === "waits" ? `, ${waited(item.last_at)}` : left}
    </span>
  );
}

/** Moves the focus along the blocks with the arrow keys, so the pile is one stop for Tab. */
function walk(e: KeyboardEvent<HTMLElement>) {
  const step = { ArrowRight: 1, ArrowUp: 1, ArrowLeft: -1, ArrowDown: -1 }[e.key];
  if (!step) return;
  e.preventDefault();
  const blocks = [...e.currentTarget.querySelectorAll("button")];
  blocks[blocks.indexOf(e.target as HTMLButtonElement) + step]?.focus();
}

/** The whole drawing. Input: the page, its items by id, the part in front if any, what was dealt with here, and what a press does. */
export function Pile({ page, items, front, onPick, cleared, hands }: { page: WorkPage; items: Map<string, WorkItem>; front?: PagePart; onPick: (id: string) => void; cleared: Cleared[]; hands: Hands }) {
  const heading = useRef<HTMLHeadingElement>(null);
  const item = front && items.get(front.item);
  const { data: job } = useCodeJobQuery(item ? jobId(item) : "", { skip: !item?.running || !/^job:(?!act-)/.test(item.id) });
  // The button that was pressed goes with its card, so the keyboard goes on from the next one.
  useEffect(() => {
    if (cleared.length > 0 && document.activeElement === document.body) heading.current?.focus({ preventScroll: true });
  }, [cleared.length, front?.item]);
  const tier = (...of: PagePart["tier"][]) => page.parts.filter((p) => of.includes(p.tier));
  const yours = tier("now", "next");
  const next = yours.find((p) => p !== front);
  const done = [...items.values()].filter((i) => i.state === "done");
  const answered = cleared.filter((c) => !c.undo && !done.some((i) => i.id === c.item.id));
  const last = cleared[cleared.length - 1];
  // The line under the pile names the block that is pointed at or focused, and otherwise says what is for now.
  const [at, setAt] = useState<string>();
  const told = page.parts.find((p) => p.item === at);
  const tell = (e: { target: EventTarget }) => setAt((e.target as HTMLElement).dataset.item);
  const stop = front ?? page.parts[0];
  const pile = (parts: PagePart[], className: string) => (
    <div className={`flex flex-row-reverse flex-wrap-reverse justify-end gap-1 @2xl:flex-row ${className}`}>
      {[...parts].reverse().map((p) => (
        <button key={p.item} type="button" data-item={p.item} aria-label={`${p.text} ${p.why[1]}`} aria-pressed={p === front} tabIndex={p === stop ? 0 : -1} onClick={() => onPick(p.item)} className={`rounded-[3px] outline-offset-2 outline-foreground focus-visible:outline-3 focus-visible:outline-ring ${BLOCKS[p.tier]} ${p.tier === "later" ? "text-foreground" : REASONS[p.why[0]][0]} ${p === front ? "opacity-100 outline-3" : ""}`} />
      ))}
    </div>
  );
  return (
    <div className="@container mx-auto w-full max-w-[900px] px-6">
      <div className="grid gap-x-14 gap-y-6 @2xl:grid-cols-[164px_minmax(0,1fr)]">
        <div>
          <div role="group" aria-label="Everything on your list" onKeyDown={walk} onPointerOver={tell} onPointerLeave={() => setAt(undefined)} onFocus={tell} onBlur={() => setAt(undefined)}>
            {pile(tier("now", "next", "mine"), "")}
            {pile(tier("later"), "mt-1.5")}
          </div>
          <div aria-hidden="true" className="mt-1.5 flex flex-wrap gap-[3px] border-t-3 border-foreground pt-2">
            {[...done.map((i) => i.id), ...answered.map((c) => c.item.id)].slice(-GROUND).map((id, n) => (
              <i key={`${id} ${n}`} className={`size-2.5 rounded-[1px] bg-done ${cleared.some((c) => c.item.id === id) ? "animate-in duration-300 slide-in-from-top-16 zoom-in-400" : ""}`} />
            ))}
          </div>
          <p className="mt-2 line-clamp-3 min-h-6 text-base wrap-anywhere text-muted-foreground @2xl:min-h-18">{told ? `${told.why[1]}: ${told.text}` : yours.length > 0 ? NEED[tier("now").length] : ""}</p>
        </div>
        <div className="min-w-0">
          {front && item ? (
            <>
              {page.lead ? <p className="mb-5 text-base text-pretty break-words text-muted-foreground">{page.lead}</p> : null}
              <article key={front.item} className={`animate-in rounded-xl bg-background p-5 duration-300 slide-in-from-right-3 slide-in-from-bottom-3 @2xl:p-6 ${next ? `mr-3 mb-3 ${DECK}` : CARD}`}>
                <Why part={front} item={item} />
                <h1 ref={heading} tabIndex={-1} className="my-2 text-title text-pretty wrap-anywhere outline-none">
                  {front.text}
                </h1>
                {front.more && front.more !== front.text ? <p className="mb-2 text-base text-pretty wrap-anywhere text-muted-foreground">{front.more}</p> : null}
                {job?.last ? <p className="text-base text-muted-foreground">{job.last}</p> : null}
                <Act item={item} replies={front.replies} hands={hands} />
                {front.offer ? <Offer offer={front.offer} at={page.at} main={!item.asks} /> : null}
                {prepared(item) ? null : (
                  <details className="group pt-1 text-base">
                    <summary className="w-fit cursor-pointer rounded-sm text-muted-foreground group-open:pb-1">More</summary>
                    <Detail item={item} hands={hands} />
                  </details>
                )}
              </article>
            </>
          ) : (
            <h1 className="text-title text-pretty break-words">{page.lead}</h1>
          )}
          {next && items.has(next.item) ? (
            <button type="button" onClick={() => onPick(next.item)} className="mt-7 flex w-full flex-col gap-1 border-t border-hairline-strong py-3 text-left outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">
              <span className="text-lead wrap-anywhere">{next.text}</span>
              <Why part={next} item={items.get(next.item)!} />
            </button>
          ) : null}
          <p role="status" className="mt-3 flex items-center gap-1 text-base text-muted-foreground">
            {last ? <span className="truncate">{last.words}</span> : null}
            {last?.undo ? (
              <Button variant="ghost" className="h-8 px-2 text-base" onClick={last.undo}>
                Undo
              </Button>
            ) : null}
          </p>
        </div>
      </div>
    </div>
  );
}
