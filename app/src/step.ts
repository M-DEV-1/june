/** A step June can take on an item when the owner presses it. The hover box and the main page both read what to show and what a press does here, so the two never differ. The daemon decides what the step is and carries it out; the app only presses. */

/** The step as the daemon offers it: its kind, the label on its button, the goal June is given, and the item's project folder. Mirrors work.Offer. */
export type Offer = { kind: string; label: string; goal: string; dir: string };

/** What a finished step made: a label for it, the text to read or send exactly as it is, a note of at most two sentences to the owner, and when it was made. */
export type Ready = { label: string; text: string; note: string; at: string };

/** The part of a page's part that a step reads: its item, the step offered (null while it runs or stands ready), whether that step is "running" or "failed" with the one sentence that says why, and what it made. */
export type StepPart = { item: string; offer?: Offer | null; step_state?: string; step_note?: string; ready?: Ready | null };

/** Where a step stands, as a surface shows it: offered with its button, running with June's dots and the step's words, failed with one sentence and a way to try again, or ready with what it made. A running step's label is the one that was pressed here, or "" after a reload. */
export type Stage = { at: "offer"; label: string; goal: string } | { at: "running"; label: string } | { at: "failed"; label: string; says: string } | { at: "ready"; ready: Ready };

/** How long a step counts as running on the press alone, in milliseconds. By then the page has been read again and says itself how the step stands. */
const SETTLES_MS = 5000;

/** The label of each step pressed in this window, by item, with the time until which the press alone makes it running. The page gives a running step no label of its own. */
const pressed = new Map<string, { label: string; until: number }>();

/** What a surface says beside the dots when a running step has no label left. */
export const AT_WORK = "June is working on it";

/** Where the step of a part stands. Input: the part. Output: the stage to show, or undefined when it has no step. A step pressed here counts as running until the page says how it stands. */
export function stepStage(part: StepPart): Stage | undefined {
  const running = part.step_state === "running" || ((pressed.get(part.item)?.until ?? 0) > Date.now() && !part.ready && part.step_state !== "failed");
  const label = pressed.get(part.item)?.label ?? part.offer?.label ?? "";
  if (!running) pressed.delete(part.item);
  if (part.ready) return { at: "ready", ready: part.ready };
  if (part.step_state === "failed") return { at: "failed", label: part.offer?.label ?? "", says: part.step_note || "June could not do that." };
  if (running) return { at: "running", label };
  return part.offer ? { at: "offer", label, goal: part.offer.goal } : undefined;
}

/** What a press on a step does: asks the daemon to start the item's step, naming the label the owner saw, once however often it is pressed. Input: the item's id, the label that was pressed, and the surface's way to POST a path with a body, which gives the status it got or 0 when nothing answered. Output: true when there is nothing to complain of, which is a 202, or a 409 from a step that runs already, is done or has changed since, after which the surface reads the list again and shows what is there; false otherwise, when the button stands again. */
export async function stepPress(item: string, label: string, post: (path: string, body: { label: string }) => Promise<number>): Promise<boolean> {
  if ((pressed.get(item)?.until ?? 0) > Date.now()) return true;
  pressed.set(item, { label, until: Infinity });
  const status = await post(`/work/${encodeURIComponent(item)}/step`, { label }).catch(() => 0);
  if (status === 202) pressed.set(item, { label, until: Date.now() + SETTLES_MS });
  else pressed.delete(item);
  return status === 202 || status === 409;
}
