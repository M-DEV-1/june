/** What Ctrl+K opens over any page: one search that goes to a page, a page inside Settings, or a recent chat, a call or a day. */

import { useState } from "react";

import { Command, CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { useConversationsQuery, useDaysQuery, useMeetingsQuery } from "./api";
import { historyRows, hits } from "./format";
import { OPEN_KEPT } from "./history";
import { ui, useAppDispatch, useAppSelector, type SettingsPage } from "./store";

const IN_SETTINGS: [string, SettingsPage][] = [
  ["Voice", "voice"],
  ["What June does on its own", "own"],
  ["Models and accounts", "models"],
  ["What runs on this computer", "local"],
  ["Use, storage and version", "use"],
];
const PAGES = [
  { label: "Work", go: [ui.placeShown("work")] },
  { label: "Everything", go: [ui.placeShown("tasks")] },
  { label: "History", go: [ui.placeShown("history")] },
  { label: "New chat", go: [ui.chatDraftOpened()] },
  { label: "Settings", go: [ui.placeShown("settings")] },
  ...IN_SETTINGS.map(([label, page]) => ({ label, go: [ui.placeShown("settings"), ui.settingsPageShown(page)] })),
];

/** How many chats, calls and days are offered at once; typing finds the others. */
const MOST = 30;

/** The search and what it finds. It is drawn only while the palette is open, so it starts empty each time. */
function Search() {
  const dispatch = useAppDispatch();
  const [query, setQuery] = useState("");
  const { data: chats = [] } = useConversationsQuery();
  const { data: meetings = [] } = useMeetingsQuery();
  const { data: days = [] } = useDaysQuery();
  const pages = PAGES.filter((p) => hits(query, p.label));
  const kept = historyRows({ chats, meetings, days }, undefined, query).slice(0, MOST);
  const go = (actions: Parameters<typeof dispatch>[0][]) => {
    actions.forEach((a) => dispatch(a));
    dispatch(ui.paletteToggled(false));
  };
  return (
    // The rows are already the ones the search left, by the same rule as History's own.
    <Command shouldFilter={false}>
      <CommandInput value={query} onValueChange={setQuery} placeholder="Pages, recent chats, calls and days" />
      <CommandList>
        <CommandEmpty>No page, recent chat, call or day has that name.</CommandEmpty>
        {pages.length ? (
          <CommandGroup heading="Go to">
            {pages.map((p) => (
              <CommandItem key={p.label} value={`page:${p.label}`} onSelect={() => go(p.go)}>
                {p.label}
              </CommandItem>
            ))}
          </CommandGroup>
        ) : null}
        {kept.length ? (
          <CommandGroup heading="History">
            {kept.map((r) => (
              <CommandItem key={`${r.kind}:${r.id}`} value={`${r.kind}:${r.id}`} onSelect={() => go([OPEN_KEPT[r.kind](r.id)])}>
                <span className="truncate" title={r.title}>
                  {r.title}
                </span>
                <span className="ml-auto max-w-[45%] shrink-0 truncate text-meta text-muted-foreground">{r.line}</span>
              </CommandItem>
            ))}
          </CommandGroup>
        ) : null}
      </CommandList>
    </Command>
  );
}

/** The palette. App puts it over every page. */
export function Palette() {
  const dispatch = useAppDispatch();
  const open = useAppSelector((s) => s.ui.paletteOpen);
  return (
    <CommandDialog open={open} onOpenChange={(on) => dispatch(ui.paletteToggled(on))} title="Go to anything" description="Go to a page, a recent chat, a call or a day by name">
      <Search />
    </CommandDialog>
  );
}
