/** What can be pressed on a work item, and what each press sends. The hover box and the main page both read this, so an item has the same buttons and the same field on both. */

/** One point a review says must be fixed. */
export type MustFix = { breaks: string; where?: string; fix?: string; checked?: string };

/** A finished review of a pull request, as GET /work gives it on a "review" item. */
export type Review = { id: number; number: number; url: string; author?: string; verdict: { verdict: string; why: string; must_fix?: MustFix[] | null; note?: string } };

/** The part of an item that decides what can be pressed on it. `say` means an answer can be sent into the session from here, `say_later` that it can be once the session has ended, `allow` that its question is something it was refused, which a press can allow once, and `resume` with `dir` that June can open it. A list of only what needs the owner gives no `state`. */
export type Actable = { id: string; title?: string; source?: string; question?: string; asks?: boolean; say?: boolean; say_later?: boolean; allow?: boolean; state?: string; resume?: string; dir?: string; review?: Review | null; /** The daemon refused to approve this review as it stands, so approving is not offered. */ refused?: boolean };

/** One button: the key its press carries, its words, and whether it is the filled one, a plain one, or the quiet way to put the item off. */
export type Action = { key: string; label: string; look: "yes" | "" | "later" };

/** What a surface's POST gives back: the status, or 0 when nothing answered, and the answer's text. */
export type Posted = { status: number; text: string };
type Post = (path: string, body?: object) => Promise<Posted>;

/** What a surface says when words are sent to something that no longer asks what they answer. */
export const notWaiting = (name: string): string => `${name} is not waiting for this any more, so nothing was sent.`;

/** The button that gives the field to the thing in front, and what the empty field says then. */
export const IN_WORDS = "Answer in words";
export const YOUR_REPLY = "Your reply, or Esc for June";

/** What comes before a suggested answer's words in its button's key. */
const REPLY = "reply:";

/** The words of a suggested answer's button, or undefined for any other button. */
export const replyOf = (key: string): string | undefined => (key.startsWith(REPLY) ? key.slice(REPLY.length) : undefined);

/** What a surface says, where the answer field would be, for a session June cannot send an answer into. */
export const cannotReach = (item: Actable): string => `June cannot reach this session.${item.say_later ? " You can answer from here once it ends." : ""}`;

/** What can be pressed on an item. Input: the item and the answers June suggests for it. Output: its buttons in order with the first one filled, then "Not now", then the quiet way to open it elsewhere where there is one, whether the field under it is the answer, and the note to show and change before it is copied, "" when there is none. */
export function actionsFor(item: Actable, replies: string[] = []): { actions: Action[]; answers: boolean; note: string } {
  const row = (list: [string, string][], ...away: [string, string][]): Action[] => [...list.map(([key, label], i): Action => ({ key, label, look: i === 0 ? "yes" : "" })), ...[["", "Not now"], ...away].map(([key, label]): Action => ({ key, label, look: "later" }))];
  const said = replies.map((r): [string, string] => [REPLY + r, r]);
  if (item.review) {
    const ready = item.review.verdict.verdict === "ready" && !item.refused;
    const note = ready ? "" : (item.review.verdict.note ?? "").trim();
    // Without a note there is nothing to copy, and the pull request itself is the thing to open.
    const first: [string, string][] = ready ? [["approve", `Approve #${item.review.number}`]] : note ? [["copy", "Copy note"]] : [];
    return { actions: row(first, ["link", "Open pull request"]), answers: false, note };
  }
  if (item.source === "draft") return { actions: row([["send", "Send"]]), answers: false, note: "" };
  if (item.source === "session") {
    // A session takes an answer from here only while it waits and says it can, and can be opened only when June knows how to resume it and in which folder.
    const takes = item.say === true && (item.state ?? "needs_you") === "needs_you";
    const open: [string, string][] = item.resume && item.dir ? [["open", "Open it"]] : [];
    return { actions: row(takes ? (item.allow ? [["allow", "Allow"]] : said) : [], ...open), answers: takes, note: "" };
  }
  // A job that asks takes typed words as its answer, with choices to press or without.
  return { actions: row(said), answers: item.asks === true, note: "" };
}

/** A review's verdict in plain words. */
const VERDICTS: Record<string, string> = { ready: "Ready to approve", not_ready: "Not ready to approve" };

/** What a review found, as a surface shows it. Output: the verdict with its one reason, up to three points that must be fixed, one line each, and the rest for a fold: where and how to fix those, then any further points. */
export function verdictOf(review: Review): { says: string; points: string[]; rest: string } {
  const { verdict, why, must_fix } = review.verdict;
  const fixes = must_fix ?? [];
  const more = [...fixes.slice(0, 3).map((f) => [f.where, f.fix, f.checked].filter(Boolean).join(". ")), ...fixes.slice(3).map((f) => f.breaks)];
  return { says: [VERDICTS[verdict] ?? "The review did not finish", why].filter(Boolean).join(": "), points: fixes.slice(0, 3).map((f) => f.breaks), rest: more.filter(Boolean).join("\n") };
}

/** What is shown while words are on their way and once they have gone, which names where they go, since another card has taken the place by then. */
export const sentTo = (item: { title?: string }, text: string, verb: "Sending" | "Sent" = "Sent"): string => (item.title ? `${verb} to ${item.title}: ${text}` : `${verb}: ${text}`);

/** How long something others would see at once waits before it goes, so it can be taken back, in milliseconds. */
export const HOLD_MS = 3000;

/** What waits to go, by key. */
const held = new Set<string>();

/** Holds something others would see at once for HOLD_MS, on the main page. Input: a key for what is held, and what sends it. Output: the way to take it back, or undefined when that key already waits, so a second press cannot send twice. The wait lives here and not in a view, so what is held still goes when the view has gone, and nothing has been sent before it does. */
export function hold(key: string, go: () => void): (() => void) | undefined {
  if (held.has(key)) return undefined;
  held.add(key);
  const timer = setTimeout(() => {
    held.delete(key);
    go();
  }, HOLD_MS);
  return () => {
    clearTimeout(timer);
    held.delete(key);
  };
}

/** Whether something held under a key still waits, also after the view it was pressed in has gone. */
export const holding = (key: string): boolean => held.has(key);

/** What a surface says while an approval waits. */
export const approving = (review: Review): string => `Approving #${review.number}`;

/** What a surface says while a press on Allow waits. */
export const allowing = (name: string): string => `Allowing it for ${name}`;

/** Approves a review's pull request. Output: whether it was approved, the sentence to say either way, and whether the daemon refused it as it stands, so pressing again would not help. */
export async function approve(review: Review, post: Post): Promise<{ done: boolean; says: string; refused?: boolean }> {
  const { status, text } = await post(`/reviews/${review.id}/approve`).catch(() => ({ status: 0, text: "" }));
  if (status === 204) return { done: true, says: `Approved #${review.number}` };
  // No answer, or a failure on the way, leaves it open whether GitHub took the approval.
  if (status === 0 || status === 500) return { done: false, says: "June cannot tell whether it was approved. Look at the pull request." };
  return { done: false, refused: status === 409, says: status === 409 && text.trim() ? text.trim() : status === 404 ? "That review is no longer there." : "It did not work, so nothing was approved." };
}

/** What a session's answer came to, from the daemon's reply and the sentence for one that went. */
const wentTo = (answer: Posted, went: string): { done: boolean; says: string; back: boolean } => {
  if (answer.status === 204) return { done: true, says: went, back: false };
  if (answer.status === 500) return { done: false, says: "Look at the session before you send it again.", back: false };
  return { done: false, says: answer.status === 409 && answer.text.trim() ? answer.text.trim() : "Nothing was sent.", back: true };
};

/** Allows a session what it was refused, for one turn, with the question the owner saw. Output: as say gives it. */
export const allow = async (item: Actable, post: Post) => wentTo(await post(`/work/${encodeURIComponent(item.id)}/allow`, { question: item.question ?? "" }).catch(() => ({ status: 0, text: "" })), item.title ? `Allowed for ${item.title}` : "Allowed");

/** Sends an answer into a session, with the question the owner saw. Output: whether it was sent, the sentence to say, and whether the words go back to the field. After a failure that leaves it unknown whether they arrived, they do not, so nothing is sent twice. */
export async function say(item: Actable, text: string, post: Post): Promise<{ done: boolean; says: string; back: boolean }> {
  const answer = await post(`/work/${encodeURIComponent(item.id)}/say`, { text, question: item.question ?? "" }).catch(() => ({ status: 0, text: "" }));
  return wentTo(answer, sentTo(item, text));
}
