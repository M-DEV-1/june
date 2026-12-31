/** The small pieces more than one page draws: the column text is set in, the scrolling region that keeps its scrollbar out of the way, what an empty list and an empty pane say, the heading that opens a section, the card a group of settings rows sits in, and the picker of who answers. The rules these follow are in DESIGN.md. */

import { Fragment, useEffect, useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { ChevronDown } from "lucide-react";

import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { ScrollArea } from "@/components/ui/scroll-area";
import { AUTOMATIC_BRAIN, hotkeyFailed, useOpenUrlMutation, usePickBrainMutation, type Brain, type UsageLimit } from "./api";
import { atBottom, hhmm, windowLabel } from "./format";
import { Face } from "./face";
import { ui, useAppDispatch, useAppSelector } from "./store";
import { DAEMON_HOST_PORT } from "./daemon-url";

/** Where the daemon listens, named once so what the offline pane says cannot drift from what the window actually calls. */
export const DAEMON_ADDRESS = DAEMON_HOST_PORT;

/** The one reading column the whole window sets its text in: 68 characters at 15px, centred, with the same margins at every window width. A wider window gets wider margins rather than bigger text, which is why nothing here changes with a breakpoint. Defined in index.css so the rule lives with the other tokens. */
export const MEASURE = "measure";

/** The room under the last block of a scrolling page, so the final line is never hard against the bottom edge. 96px, the same on every screen. */
export const TAIL = "pb-24";

/** The room above the first block of a scrolling page. 32px, the same on every screen. */
export const HEAD = "pt-8";

/** The pane width past which a page takes the wider measure, 72 characters at 16px. 1500px, measured on the pane rather than on the window. */
export const WIDE = 1500;

/** How long a newly opened window has for the page it opens on before anything else is made ready, in milliseconds. */
export const OPENED_MS = 1000;

/** Whether the pane this screen is drawn in is wide enough for the wider measure. Input: none. Output: the answer, and the ref to put on the screen's own root element so there is something to measure. Measured on every resize of that element, so dragging the window changes the layout without a reload. */
export function useWide(): [boolean, RefObject<HTMLDivElement | null>] {
  const pane = useRef<HTMLDivElement>(null);
  const [wide, setWide] = useState(false);

  useLayoutEffect(() => {
    const el = pane.current;
    if (!el) return;
    const check = () => setWide(el.getBoundingClientRect().width >= WIDE);
    check();
    const watch = new ResizeObserver(check);
    watch.observe(el);
    window.addEventListener("resize", check);
    return () => {
      watch.disconnect();
      window.removeEventListener("resize", check);
    };
  }, []);

  return [wide, pane];
}

/** Keeps the keyboard's own focus on whichever row is selected, in a list where the arrow keys walk the selection through the store rather than through the row itself (App.tsx's `step`). Without this, pressing an arrow moves which row is highlighted but leaves the visible ring behind on the row that happened to be focused before — a mismatch a sighted keyboard user notices at once and a screen reader user is told nothing about, since nothing actually moved. Input: the list's own root element and the id selected now. Output: nothing; as a side effect, once a keypress changes which id is selected, the row carrying that id is focused in turn — but only when the keyboard was already inside this list, so a selection that changed for some other reason (a click elsewhere, a row being deleted) does not reach out and steal the focus of whatever the user is doing next. Each row must carry `data-row-id` set to its own id for this to find it. */
export function useFollowSelection(container: RefObject<HTMLElement | null>, id?: string) {
  useEffect(() => {
    if (!id) return;
    const root = container.current;
    if (!root || !root.contains(document.activeElement)) return;
    root.querySelector<HTMLElement>(`[data-row-id="${CSS.escape(id)}"]`)?.focus();
  }, [container, id]);
}

/** Whether this window runs on Windows, for the sentences that name the tray, the Start menu or Windows' own settings. */
export const ON_WINDOWS = typeof navigator !== "undefined" && /windows/i.test(navigator.userAgent);

/** What the window says in place of the shortcut's keys when another program holds them. Windows 11 tucks a new tray icon behind the ^ by the clock, so there the sentence says where to look. */
export const NO_SHORTCUT = `Shortcut unavailable — open June from the tray${ON_WINDOWS ? " (the June icon by the clock; click ^ if you don't see it)" : ""}.`;

/** Whether the shortcut that opens June is unavailable because another program already holds it. Input: none. Output: true once the window has said so. Asked once per mount: the window registers the shortcut only when it starts, so the answer cannot change while it runs. */
export function useHotkeyUnavailable(): boolean {
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    void hotkeyFailed().then((f) => {
      if (live) setFailed(f);
    });
    return () => {
      live = false;
    };
  }, []);
  return failed;
}

/** Opens one of the pages inside Settings, for the actions that fix a problem the window says somewhere else. Output: the function, taking the page. */
export function useOpenSettingsAt(): (page: "models" | "local") => void {
  const dispatch = useAppDispatch();
  return (page) => {
    dispatch(ui.placeShown("settings"));
    dispatch(ui.settingsPageShown(page));
  };
}

/** Opens a link in the person's own browser. Input: none. Output: the function that opens one. The daemon's POST /open is what reliably reaches the browser from the desktop window, which is why the reply markdown's links use it too; a plain browser tab with no daemon route to ask — the mock page — opens a tab of its own instead. */
export function useOpenLink(): (href: string) => void {
  const [openUrl] = useOpenUrlMutation();
  return (href) => {
    void openUrl(href)
      .unwrap()
      .catch(() => window.open(href, "_blank", "noopener"));
  };
}

/** What an empty list says where there is room for one short line, with June's own face above it — the hero of the empty state, sized a step up from the page's own heading. Input: whether the daemon answered, the sentence for an answer with nothing in it, and whether the list is still on its first fetch. While loading, the real empty sentence is held back and a "thinking" face shows instead, so "Nothing to do." never flashes before the data it describes has actually arrived. Output: the block. */
export function Nothing({ up, empty, loading }: { up: boolean; empty: string; loading?: boolean }) {
  const refused = useAppSelector((s) => s.progress.refused);
  const state = loading ? "thinking" : up ? "watching" : refused ? "refused" : "asleep";
  const line = loading ? "Looking…" : up ? empty : refused ? "The daemon refused this window's key." : "Not connected.";
  return (
    <div className="flex flex-col items-center gap-2 px-2 py-6 text-center">
      <Face state={state} className="text-title" />
      <p className="text-ui text-muted-foreground">{line}</p>
    </div>
  );
}

/** What an empty pane says, which is the whole reading side of the window and so gets the four parts an empty state is made of: June's own face as its hero, one line in the text colour naming what is not there, one muted sentence saying what to do about it, and the action itself when there is one to offer. Input: whether the daemon answered, the line for an answer with nothing in it, the sentence under it, the action, and whether the pane is still on its first fetch. While loading, the hint and action are held back and the face shows "thinking" with a short "Looking…" in place of the real empty line, so the real copy never flashes before data arrives. A daemon that answered but refused this window's key (progress.refused) says that rather than that nothing is answering, since the fix is the opposite one: the daemon is up, and it is the window that needs the new key. Output: a centred block. */
export function Blank({ up, empty, hint, action, loading }: { up: boolean; empty: string; hint?: string; action?: ReactNode; loading?: boolean }) {
  const refused = useAppSelector((s) => s.progress.refused);
  const state = loading ? "thinking" : up ? "watching" : refused ? "refused" : "asleep";
  const title = loading ? "Looking…" : up ? empty : refused ? "June's daemon refused this window's key" : "Nothing is answering";
  const under = loading
    ? undefined
    : up
      ? hint
      : refused
        ? "The daemon is running, but on a different key from the one this window holds. Reopen the window, or restart June, so it reads the current one."
        : `June's daemon should be listening on ${DAEMON_ADDRESS}. The window keeps trying and fills in on its own once it is back.`;
  return (
    <div className="m-auto flex max-w-[46ch] flex-col items-center gap-3 px-8 py-12 text-center">
      <Face state={state} className="text-title" />
      <p className="text-doc text-foreground">{title}</p>
      {under ? <p className="text-read text-muted-foreground">{under}</p> : null}
      {up && !loading && action ? <div className="mt-2">{action}</div> : null}
    </div>
  );
}

/** The heading that opens a section of a page. It is the same colour as the text under it and is told apart by weight and by the space above it — never small grey capitals, which read as a form's field label rather than as part of the page. Input: the words, and any control that belongs on the same line. Output: the heading. */
export function SectionHeading({ children, aside }: { children: ReactNode; aside?: ReactNode }) {
  return (
    <div className="mb-3 flex items-baseline justify-between gap-4">
      <h2 className="text-doc text-foreground">{children}</h2>
      {aside ? <div className="shrink-0 text-meta text-muted-foreground">{aside}</div> : null}
    </div>
  );
}

/** The card a group of related rows sits in, the way a desktop settings pane groups them: one surface, one hairline round it, and the rows inside told apart by an inset rule rather than by a gap. Input: the rows. Output: the card. */
export function Group({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={`overflow-hidden rounded-lg border bg-card ${className ?? ""}`}>{children}</div>;
}

/** The body of a page that is one column at the window's measure. Input: whether the pane is wide, which takes the wider measure, and the document. Output: the column. */
export function Reading({ wide, children }: { wide: boolean; children: ReactNode }) {
  return <div className={wide ? "measure-wide px-10" : MEASURE}>{children}</div>;
}

/** The line at the top of a page that has a name or a control of its own. Input: what it holds, whether the pane is wide, and whether it spans the pane in place of lining up with the column below. Output: the line. */
export function PageHeader({ children, wide = false, full = false }: { children: ReactNode; wide?: boolean; full?: boolean }) {
  const row = <div className="flex min-w-0 items-center gap-1">{children}</div>;
  return <header className="flex h-12 shrink-0 items-center">{full ? <div className="w-full px-8">{row}</div> : <Reading wide={wide}>{row}</Reading>}</header>;
}

/** A scrolling region whose scrollbar is out of the page until something is scrolled, with a fade along the bottom edge for as long as there is more below. The fade is what a hidden scrollbar would otherwise cost: with nothing drawn down the side, a page that continues past the fold looks finished, and the fade says it is not. Input: what to scroll, any classes for the region, and any for the block inside it that the page's own layout needs. Output: the region. */
export function Scroller({ children, className, bodyClassName, newest }: { children: ReactNode; className?: string; bodyClassName?: string; newest?: string }) {
  const inner = useRef<HTMLDivElement>(null);
  const [more, setMore] = useState(false);
  // Whether the reader is at the end of what is here. It starts true so a thread opens showing its newest turn, and a scroll away from the end turns it off until they come back.
  const following = useRef(true);
  // How tall the region was last time it was pulled to the bottom, so a render that added nothing to the thread is not mistaken for a new turn arriving.
  const lastHeight = useRef(0);

  // A different thread is a fresh page, so it opens at its newest turn however far up the last one had been read, measured against nothing yet.
  useLayoutEffect(() => {
    following.current = true;
    lastHeight.current = 0;
  }, [newest]);

  // After every render, because what is in the region changes when the daemon answers and again with every word it streams. Laid out before the browser paints, so the thread is never seen jumping. Only when the region has actually grown since the last check, so a render that leaves the thread's own height untouched — the active reply the rail is showing changing, for one — cannot undo a reader who has scrolled away from the end but is still within the 120px band that would otherwise pull them back for a real new turn.
  useLayoutEffect(() => {
    if (!newest) return;
    const view = inner.current?.closest("[data-slot=scroll-area-viewport]");
    if (!view) return;
    const grew = view.scrollHeight > lastHeight.current;
    lastHeight.current = view.scrollHeight;
    if (!grew || !following.current) return;
    view.scrollTop = view.scrollHeight - view.clientHeight;
  });

  // Measured after every render rather than on a timer: what is in the region changes when the daemon answers, and the answer is the thing that decides whether there is more below.
  useEffect(() => {
    const view = inner.current?.closest("[data-slot=scroll-area-viewport]");
    if (!view) return;
    const check = () => {
      setMore(view.scrollHeight - view.scrollTop - view.clientHeight > 8);
      following.current = atBottom(view);
    };
    check();
    view.addEventListener("scroll", check);
    window.addEventListener("resize", check);
    return () => {
      view.removeEventListener("scroll", check);
      window.removeEventListener("resize", check);
    };
  });

  return (
    // Radix wraps what a viewport holds in a table box of automatic height, which a percentage inside it has nothing to resolve against. Making that box a column at least as tall as the viewport, and the block inside it the thing that fills the column, is what lets a short thread sit against the composer while a long page still scrolls.
    <ScrollArea
      type="scroll"
      className={`min-h-0 flex-1 [&>[data-radix-scroll-area-viewport]>div]:flex! [&>[data-radix-scroll-area-viewport]>div]:min-h-full [&>[data-radix-scroll-area-viewport]>div]:flex-col ${className ?? ""}`}
    >
      <div ref={inner} className={`flex-1 ${bodyClassName ?? ""}`}>
        {children}
      </div>
      {more ? <div aria-hidden className="pointer-events-none absolute inset-x-0 bottom-0 h-16 bg-linear-to-t from-background via-background/70 to-transparent" /> : null}
    </ScrollArea>
  );
}

/** "Resets in 3 hr 3 min" for a window that turns over within a day, rounded to the minute; "Resets Mon 18:33" past that, naming the weekday it falls on since a person is not tracking which day it is by then. Input: the limit's own resets_at (RFC3339) and the moment to measure it from. Output: the phrase, or "" when resets_at does not parse. */
function resetLabel(resetsAt: string, now: Date): string {
  const at = new Date(resetsAt);
  if (Number.isNaN(at.getTime())) return "";
  const ms = at.getTime() - now.getTime();
  if (ms >= 86400000) return `Resets ${at.toLocaleDateString(undefined, { weekday: "short" })} ${hhmm(resetsAt)}`;
  const mins = Math.max(0, Math.round(ms / 60000));
  const h = Math.floor(mins / 60);
  const m = mins % 60;
  return h > 0 ? `Resets in ${h} hr ${m} min` : `Resets in ${m} min`;
}

/** One allowance window drawn as a row under a brain's section in the picker, the way Claude Code's own usage widget lays one out: the window's name on the left, when it resets on the right — with the percent used tacked on while the reset is still close enough to say relatively — and underneath, spanning the row, a 3px bar in the accent colour that turns the danger colour once used_fraction reaches 0.9. Input: the limit, and the moment "resets in" is measured from (now, always, except in a test). Output: the row. */
export function UsageBar({ limit, now = new Date() }: { limit: UsageLimit; now?: Date }) {
  const pct = Math.round(limit.used_fraction * 100);
  const hot = limit.used_fraction >= 0.9;
  const reset = resetLabel(limit.resets_at, now);
  const right = reset.startsWith("Resets in") ? `${reset} · ${pct}%` : reset;
  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-baseline justify-between gap-3 text-meta text-muted-foreground">
        <span>{windowLabel(limit.window)}</span>
        <span title={`${pct}%`}>{right}</span>
      </div>
      <div className="h-[3px] w-full overflow-hidden rounded-full bg-muted">
        <div className={`h-full rounded-full ${hot ? "bg-destructive" : "bg-primary"}`} style={{ width: `${Math.min(100, Math.max(0, pct))}%` }} />
      </div>
    </div>
  );
}

/** The muted line's text when a brain reports no limits but the daemon gave a reason: everything before the note's first colon, sentence-cased, so "grok exposes no usage data: ..." reads as "Grok exposes no usage data" while the full sentence stays on the row's title. A note with no colon is used whole. Input: the note, "" when the daemon sent none. Output: the clause, or "" when there is no note. */
function noteClause(note: string): string {
  if (!note) return "";
  const clause = note.split(":")[0].trim();
  return clause.charAt(0).toUpperCase() + clause.slice(1);
}

/** Where each brain's lapsed login is signed back into, by the name a person knows it under: the daemon's own notes name a terminal command ("run codex login"), which nobody who installed June from a setup program should be sent to. */
const SIGN_IN_APP: Record<string, string> = {
  codex: "the Codex app",
  claude: "Claude Code",
  antigravity: "Antigravity",
  grok: "Grok",
};

/** The line under a brain that is not signed in. Input: the row. Output: "Open {app} and sign in again" for a login its provider refused — the same reading onboarding's loginsFound makes of the note — and otherwise the note itself, unless it names a terminal or a command, in which case just "Not signed in". Not even on a title: a tooltip naming a terminal command is still the window telling someone to open a terminal. */
function signedOutLine(b: Brain): string {
  const note = b.limits_note ?? "";
  if (/expired|refused|sign in again|log in again/i.test(note)) return `Open ${SIGN_IN_APP[b.id] ?? b.name} and sign in again`;
  if (!note || /terminal|\brun\b|_API_KEY|\.env\b|config/i.test(note)) return "Not signed in";
  return note.charAt(0).toUpperCase() + note.slice(1);
}

/** The brain control in the header of Chats and Tasks, and on Settings: which backend answers this conversation, and the list to pick another from. Input: the brain the conversation names, which is "" when it was opened without one; every brain the daemon reported; and whether no brain is pinned and the daemon's router picks one per question. Output: the control. A brain that is not signed in is shown greyed and cannot be picked; picking one writes the choice through POST /brains, which is what makes it the daemon's default rather than something this window remembers, and "Automatic" at the top of the list is the way back to letting June pick. */
export function BrainPicker({ current, brains, automatic = false }: { current: string; brains: Brain[]; automatic?: boolean }) {
  const dispatch = useAppDispatch();
  const [pickBrain] = usePickBrainMutation();
  // A conversation the daemon opened without naming a brain is answered by whatever the daemon is set to: its router's own choice when nothing is pinned, and otherwise the one GET /brains marks default, which the header names rather than the word "default".
  const named = current ? brains.find((b) => b.id === current || b.name === current) : undefined;
  const auto = !current && automatic;
  const chosen = named ?? (current || auto ? undefined : brains.find((b) => b.default));

  const name = auto ? "Automatic" : (chosen?.name ?? (current || "Not set"));

  /** Picks a brain, or with none hands the choice back to the daemon's router. The brain's own model goes with it as it stands, "" included: filling in the first listed model pinned one nobody had picked and wrote it into june-config.json. */
  const pick = async (b?: Brain) => {
    try {
      await pickBrain(b ? { brain: b.id, model: b.model } : { brain: AUTOMATIC_BRAIN }).unwrap();
    } catch {
      dispatch(ui.noticed({ text: "Could not change the brain", kind: "error" }));
    }
  };

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="sm" aria-label={`Brain: ${name}`} className="shrink-0 gap-1 px-1.5 font-normal text-muted-foreground hover:text-foreground">
          {name}
          <ChevronDown className="opacity-60" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-[340px]">
        {brains.length === 0 ? (
          <DropdownMenuLabel className="font-normal text-muted-foreground">No brains reported</DropdownMenuLabel>
        ) : (
          <>
            <DropdownMenuItem onClick={() => void pick()} className="flex-col items-stretch gap-1 py-2">
              <span className={auto ? "font-medium" : undefined}>Automatic — June picks</span>
              <p className="text-meta text-muted-foreground">A signed-in brain for each question, none pinned</p>
            </DropdownMenuItem>
            {brains.map((b) => (
              <Fragment key={b.id}>
                <DropdownMenuSeparator />
                <DropdownMenuItem disabled={!b.signed_in} onClick={() => void pick(b)} className="flex-col items-stretch gap-2 py-2">
                  <div className="flex items-center justify-between gap-3">
                    <span className={chosen && b.id === chosen.id ? "font-medium" : undefined}>{b.name}</span>
                    <span className="text-meta text-muted-foreground">{b.signed_in ? b.model || "default model" : "not signed in"}</span>
                  </div>
                  {/* A brain that cannot be called has no allowance worth drawing — Gemini with no key still reports an untouched daily window — and what it does have to say is usually how to sign in. */}
                  {!b.signed_in ? (
                    <p className="text-meta text-muted-foreground">{signedOutLine(b)}</p>
                  ) : b.limits && b.limits.length > 0 ? (
                    <div className="flex flex-col gap-2">
                      {b.limits.map((l, j) => (
                        <UsageBar key={`${j}-${l.window}`} limit={l} />
                      ))}
                    </div>
                  ) : b.limits_note ? (
                    <p className="text-meta text-muted-foreground" title={b.limits_note}>
                      {noteClause(b.limits_note)}
                    </p>
                  ) : (
                    <p className="text-meta text-muted-foreground">No usage data</p>
                  )}
                </DropdownMenuItem>
              </Fragment>
            ))}
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
