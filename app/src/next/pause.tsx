/** Pausing what June watches, and saying so wherever the person looks: June's face and state at the right of the top row, which opens the menu of pauses, and the strip under it on every page while June is paused. */

import { useEffect } from "react";

import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { usePauseForMutation, useSetCaptureMutation, useTrackerQuery } from "./api";
import type { JuneState } from "../shared/faces";
import { Face } from "./face";
import { hhmm } from "./format";
import { ui, useAppDispatch } from "./store";

/** How often the window asks whether June is paused. The tray pauses and resumes too, and nothing on the event stream says so; a minute is soon enough for a line that says what June is doing. */
const STATUS_POLL_MS = 60_000;

/** The pauses on offer, in minutes, 0 for one that lasts until resumed. A pause with an end is the one that cannot be forgotten about for days. */
const PAUSES = [
  { minutes: 15, label: "Pause for 15 minutes" },
  { minutes: 60, label: "Pause for 1 hour" },
  { minutes: 0, label: "Pause until I resume" },
];

/** The longest delay setTimeout honours; a longer one fires straight away. */
const MAX_TIMER_MS = 2 ** 31 - 1;

/** Whether June is paused, and until when. Input: none. Output: paused, and the RFC3339 moment a timed pause ends ("" for one that lasts until resumed, and while watching). */
export function usePaused(): { paused: boolean; until: string } {
  const { data, refetch } = useTrackerQuery(undefined, { pollingInterval: STATUS_POLL_MS });
  const paused = Boolean(data?.paused);
  const until = paused ? (data?.paused_until ?? "") : "";
  // A timed pause ends on the daemon's clock, and "paused until 14:30" should not stay up for most of a poll after 14:30.
  useEffect(() => {
    const at = Date.parse(until);
    if (Number.isNaN(at)) return;
    const id = setTimeout(() => void refetch(), Math.min(MAX_TIMER_MS, Math.max(0, at - Date.now()) + 1000));
    return () => clearTimeout(id);
  }, [until, refetch]);
  return { paused, until };
}

/** The words for a pause. Input: when it ends, "" for one that lasts until resumed. Output: "paused until 14:30", or "paused". */
export function pausedWords(until: string): string {
  return until ? `paused until ${hhmm(until)}` : "paused";
}

/** June's face and what June is doing, in the top row. A press opens the pauses, and Resume while paused. Input: the state to show, whether the daemon answers (without it there is nothing to pause), whether June is paused, and when a timed pause ends. */
export function PauseControl({ june, up, paused, until }: { june: JuneState; up: boolean; paused: boolean; until: string }) {
  const dispatch = useAppDispatch();
  const [pauseFor] = usePauseForMutation();
  const [setCapture] = useSetCaptureMutation();
  const said = (text: string) => () => dispatch(ui.noticed({ text, kind: "error" }));
  const words = june === "paused" ? pausedWords(until) : june;
  const shown = (
    <>
      <Face state={june} still className="border-0! bg-transparent! px-0! text-ui" />
      <span className="first-letter:uppercase">{words}</span>
    </>
  );
  const look = "flex min-h-11 shrink-0 items-center gap-2.5 rounded-sm text-ui text-muted-foreground";
  if (!up) return <div className={look}>{shown}</div>;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" aria-label={paused ? `June is ${pausedWords(until)}. Resume watching` : "June is watching. Pause watching"} className={`${look} outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring`}>
          {shown}
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-auto">
        {paused ? <DropdownMenuItem onClick={() => void setCapture(true).unwrap().catch(said("Could not start watching"))}>Resume watching</DropdownMenuItem> : null}
        {PAUSES.map((p) => (
          <DropdownMenuItem key={p.minutes} onClick={() => void pauseFor(p.minutes).unwrap().catch(said("Could not pause watching"))}>
            {p.label}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** The strip across the top of every screen while June is paused, so a pause is never mistaken for June remembering nothing. Input: none. Output: the strip, or nothing while June watches. */
export function PausedBanner() {
  const dispatch = useAppDispatch();
  const { paused, until } = usePaused();
  const [setCapture, { isLoading }] = useSetCaptureMutation();
  if (!paused) return null;
  return (
    <div role="status" className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1.5 bg-muted px-8 py-2 text-ui">
      <span>
        June is {pausedWords(until)}
        <span className="text-muted-foreground">
          {until ? ". It isn't watching your screen, and starts again by itself." : ". It isn't watching your screen, so it won't remember what you do until you resume."}
        </span>
      </span>
      <Button size="sm" className="ml-auto" disabled={isLoading} onClick={() => void setCapture(true).unwrap().catch(() => dispatch(ui.noticed({ text: "Could not start watching", kind: "error" })))}>
        Resume now
      </Button>
    </div>
  );
}
