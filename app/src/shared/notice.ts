import { clockTime } from "./clock";

/** The Done/snooze suffix a notice's action turns into, shared by the hover's own noticeActionLine (state.ts) and the React window's noticeActionMessage (next/format.ts), which each put the same suffix in a different place in their own line.
 * Input: the action and until fields off a notice, and the moment to compare until against. Output: "Done", "Snoozed until " plus the clock time when until falls on the same day as now, "Snoozed until tomorrow " plus the clock time otherwise, "Snoozed" when until does not parse, or undefined when the notice carries no action yet. */
export function noticeActionSuffix(
  n: { action?: string; until?: string },
  now: Date,
): string | undefined {
  if (n.action === "done") return "Done";
  if (n.action !== "snoozed" || !n.until) return undefined;
  const until = new Date(n.until);
  if (Number.isNaN(until.getTime())) return "Snoozed";
  const sameDay = until.toDateString() === now.toDateString();
  return `Snoozed until ${sameDay ? clockTime(until) : `tomorrow ${clockTime(until)}`}`;
}

/** The localStorage key one window leaves a closed notice under for the other. */
const CLOSED_KEY = "june-notice-closed";

type Named = { kind: string; id: string; title: string };
/** What a notice is told apart by: a press on it comes back as a copy with the same name. */
export const nameOf = (n: Named) => [n.kind, n.id, n.title].join(" ");

/** Tells June's other window that the owner closed this notice. The time makes the same notice news again another day. */
export function closeNotice(n: Named): void {
  try {
    localStorage.setItem(CLOSED_KEY, JSON.stringify([nameOf(n), Date.now()]));
  } catch {
    /* storage blocked */
  }
}

/** Runs `run` whenever the other window closed a notice, with a check for whether a notice is that one. Output: what stops it. */
export function onNoticeClosed(run: (closed: (n: Named) => boolean) => void): () => void {
  const heard = (e: StorageEvent) => {
    if (e.key === CLOSED_KEY && e.newValue) run((n) => nameOf(n) === JSON.parse(e.newValue!)[0]);
  };
  window.addEventListener("storage", heard);
  return () => window.removeEventListener("storage", heard);
}
