/** The History page: every chat, call and day in one list by date on the left, and the picked one on the right. */

import { memo, useDeferredValue, useEffect, useMemo, useRef, useState } from "react";
import { MoreHorizontal } from "lucide-react";

import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { juneApi, useConversationsQuery, useDaysQuery, useMeetingsQuery } from "./api";
import { ChatPane } from "./chats";
import { DayPane, dayPicked } from "./days";
import { groupBy, groupLabel, historyRows, step, type HistoryRow } from "./format";
import { MeetingPane, meetingPicked } from "./meetings";
import { Nothing, useFollowSelection } from "./parts";
import { conversationsUi, ui, useAppDispatch, useAppSelector, type HistoryKind } from "./store";

const FILTERS: { only?: HistoryKind; label: string }[] = [{ label: "All" }, { only: "chats", label: "Chats" }, { only: "meetings", label: "Calls" }, { only: "days", label: "Days" }];

/** How many rows are drawn at first, and how many more each time the list is scrolled near its end, so a list of thousands opens as fast as a short one. */
const ROWS = 60;

/** What opens each kind of row, here and in the palette. */
export const OPEN_KEPT = { chats: ui.conversationOpened, meetings: ui.meetingOpened, days: ui.dayOpened };

/** One row: a title, the line under it, and for a chat the menu that renames or deletes it. */
const Row = memo(function Row({ row, open }: { row: HistoryRow; open: boolean }) {
  const dispatch = useAppDispatch();
  const prefetchChat = juneApi.usePrefetch("conversation");
  const prefetchDay = juneApi.usePrefetch("day");
  const ahead = row.kind === "chats" ? () => prefetchChat(row.id) : row.kind === "days" ? () => prefetchDay(row.id) : undefined;
  return (
    <li className="group/row relative">
      <button
        type="button"
        data-row-id={`${row.kind}:${row.id}`}
        aria-current={open ? "true" : undefined}
        onPointerEnter={ahead}
        onClick={() => dispatch(OPEN_KEPT[row.kind](row.id))}
        className={`flex min-h-[54px] w-full flex-col justify-center gap-0.5 rounded-lg px-3 py-1.5 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset ${open ? "bg-selected" : "hover:bg-hover"}`}
      >
        <span className={`w-full truncate text-read ${open ? "font-semibold" : ""}`} title={row.title}>
          {row.title}
        </span>
        <span className="w-full truncate text-ui text-muted-foreground" title={row.line}>
          {row.line}
        </span>
      </button>
      {row.kind === "chats" ? (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="icon-sm" aria-label={`More for ${row.title}`} className="absolute top-1.5 right-1.5 bg-selected text-muted-foreground opacity-0 group-hover/row:opacity-100 focus-visible:opacity-100 data-open:opacity-100">
              <MoreHorizontal />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem onClick={() => dispatch(conversationsUi.renameStarted({ id: row.id, title: row.title }))}>Rename</DropdownMenuItem>
            <DropdownMenuItem variant="destructive" onClick={() => dispatch(conversationsUi.deleteConfirmed(row.id))}>
              Delete
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ) : null}
    </li>
  );
});

/** The left side: the search, the filters, New chat and the rows. Input: the rows a search and filter have left, the open one's key, and how the three lists stand. */
function List({ rows, picked, up, loading }: { rows: HistoryRow[]; picked: string; up: boolean; loading: boolean }) {
  const dispatch = useAppDispatch();
  const query = useAppSelector((s) => s.ui.search);
  const only = useAppSelector((s) => s.ui.historyOnly);
  const list = useRef<HTMLDivElement>(null);
  const [drawn, setDrawn] = useState(ROWS);
  const at = rows.findIndex((r) => `${r.kind}:${r.id}` === picked);
  // A row picked further down, by the arrows or from the bar, is always among those drawn.
  const groups = useMemo(() => groupBy(rows.slice(0, Math.max(drawn, at + ROWS / 2)), (r) => groupLabel(r.at)), [rows, drawn, at]);
  useFollowSelection(list, picked);
  useEffect(() => {
    list.current?.querySelector(`[data-row-id="${CSS.escape(picked)}"]`)?.scrollIntoView({ block: "nearest" });
  }, [picked]);

  return (
    <section aria-label="Everything kept" data-history className="flex min-h-0 flex-col max-lg:row-span-2">
      <Input type="search" value={query} onChange={(e) => dispatch(ui.searched(e.target.value))} placeholder="Search" aria-label="Search" className="h-11 shrink-0 rounded-lg border-transparent bg-muted px-3.5 text-read" />
      <div className="flex shrink-0 items-center gap-x-4 px-3 pt-1 text-ui whitespace-nowrap max-lg:gap-x-3">
        {FILTERS.map((f) => (
          <button
            key={f.label}
            type="button"
            aria-pressed={only === f.only}
            onClick={() => dispatch(ui.historyNarrowed(f.only))}
            className="min-h-10 rounded-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring aria-pressed:font-semibold aria-pressed:text-foreground"
          >
            {f.label}
          </button>
        ))}
        <button type="button" onClick={() => dispatch(ui.chatDraftOpened())} className="ml-auto min-h-10 rounded-sm text-foreground outline-none hover:text-primary focus-visible:ring-2 focus-visible:ring-ring">
          New chat
        </button>
      </div>
      <div
        ref={list}
        className="min-h-0 flex-1 overflow-y-auto pb-6 [scrollbar-width:thin]"
        onScroll={(e) => {
          const el = e.currentTarget;
          if (drawn < rows.length && el.scrollHeight - el.scrollTop - el.clientHeight < el.clientHeight) setDrawn(drawn + ROWS);
        }}
      >
        {groups.map((g) => (
          <section key={g.label} aria-label={g.label}>
            <h2 className="px-3 pt-4 pb-1 text-ui font-medium text-muted-foreground">{g.label}</h2>
            <ul>
              {g.items.map((r) => (
                <Row key={`${r.kind}:${r.id}`} row={r} open={`${r.kind}:${r.id}` === picked} />
              ))}
            </ul>
          </section>
        ))}
        {rows.length ? null : <Nothing up={up} loading={loading} empty={query ? `Nothing matches “${query}”.` : "Nothing here yet."} />}
      </div>
    </section>
  );
}

/** The page. The list, the picked one beside it, and that one's own box: across the foot of a wide window, and under the picked one alone in a narrow one, where the list runs to the foot. */
export function HistoryScreen() {
  const dispatch = useAppDispatch();
  const kind = useAppSelector((s) => s.ui.history);
  const only = useAppSelector((s) => s.ui.historyOnly);
  const query = useDeferredValue(useAppSelector((s) => s.ui.search));
  const conversationId = useAppSelector((s) => s.ui.conversationId);
  const chatDraft = useAppSelector((s) => s.ui.chatDraft);
  const meetingId = useAppSelector((s) => s.ui.meetingId);
  const date = useAppSelector((s) => s.ui.date);
  const chats = useConversationsQuery();
  const meetings = useMeetingsQuery();
  const days = useDaysQuery();
  const today = new Date().toDateString();
  const rows = useMemo(() => historyRows({ chats: chats.data ?? [], meetings: meetings.data ?? [], days: days.data ?? [] }, only, query, new Date(today)), [chats.data, meetings.data, days.data, only, query, today]);
  const id = kind === "chats" ? (chatDraft ? undefined : conversationId) : kind === "meetings" ? meetingPicked(meetings.data, meetingId)?.id : dayPicked(days.data, date);
  const picked = id ? `${kind}:${id}` : "";

  // With no chat opened yet the newest one is, unless there is a fresh draft.
  const newest = chats.data?.[0]?.id;
  useEffect(() => {
    if (kind === "chats" && !conversationId && !chatDraft && newest) dispatch(ui.conversationOpened(newest));
  }, [kind, conversationId, chatDraft, newest, dispatch]);

  // Up and Down walk the rows from anywhere on the page except a field with words in it; the search is not one, since the point of typing there is to pick something from the list.
  const walk = useRef((_key: string): boolean => false);
  useEffect(() => {
    walk.current = (key) => {
      const row = rows[step(rows.findIndex((r) => `${r.kind}:${r.id}` === picked), rows.length, key)];
      if (row) dispatch(OPEN_KEPT[row.kind](row.id));
      return Boolean(row);
    };
  });
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.key !== "ArrowDown" && e.key !== "ArrowUp") || e.defaultPrevented) return;
      const on = document.activeElement as HTMLElement | null;
      if ((on?.matches("textarea, input:not([type=search])") && (on as HTMLTextAreaElement).value) || on?.closest("[role=menu], [role=dialog], [role=alertdialog]")) return;
      if (walk.current(e.key)) e.preventDefault();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  return (
    <div data-pane className="mx-auto grid min-h-0 w-full max-w-[1140px] flex-1 grid-cols-[clamp(248px,30vw,320px)_minmax(0,1fr)] grid-rows-[minmax(0,1fr)_auto] gap-x-14 px-8 pt-3 max-lg:gap-x-8 max-lg:*:last:col-start-2 max-lg:*:last:px-0">
      <List rows={rows} picked={picked} up={!chats.isError} loading={chats.isLoading} />
      {kind === "chats" ? <ChatPane /> : kind === "meetings" ? <MeetingPane /> : <DayPane />}
    </div>
  );
}
