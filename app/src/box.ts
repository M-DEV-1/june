/** What the box says, worked out from the notice, June's page and the work list, and drawn by box-view.ts. */

import type { Need } from "./barwork";
import type { Notice } from "./shared/wire";

export interface Page {
  lead: string;
  bar: string;
  /** The items that need the owner, in order. Every count and list of them is this one. */
  needs?: string[] | null;
  parts: { item: string; tier: string; text: string; replies: string[] | null; offer: { label: string; goal: string; dir: string } | null }[] | null;
}

export interface Facts {
  notice?: Notice;
  /** The one line a pressed notice button leaves, which replaces the notice. */
  pressed?: string;
  /** What needs the owner, the one to show first. */
  needs: Need[];
  page?: Page | null;
  running: number;
  /** A call is being recorded. */
  recording?: boolean;
  talk?: Talk;
  voice?: Voice;
  /** What the field says while it is listening or has something to report. */
  hint?: string;
  /** Why June could not do what was just asked of her, when no question is waiting for it. */
  refused?: string;
  /** How many notices wait behind the conversation. */
  held?: number;
  /** June is not running. */
  down?: boolean;
  /** Voice can be started, so the box offers it. */
  canTalk?: boolean;
}

/** A live voice session: the wave, the state word, and the last thing heard and said. */
export interface Voice {
  state: string;
  speaking: boolean;
  you: string;
  june: string;
}

/** The question the owner asked in the box and how far June is with it. */
export interface Talk {
  q: string;
  /** What June is doing now, while there is no answer. */
  doing: string;
  /** The answer as markdown, or the reason when the question failed. */
  a: string;
  failed: boolean;
  /** The failed question was typed as an answer to a waiting job, so one button can send it there. */
  direct?: boolean;
  /** The whole of a long reason, behind a fold. */
  detail: string;
  sources: { title: string; meta: string; body: string }[];
  /** What a finished job cost. */
  spend: string;
  /** A running job can be stopped and paused, and may ask a question. */
  job?: { paused: boolean; question: string };
}

export interface Reply {
  key: string;
  label: string;
  /** A suggested answer is filled, and putting it off is quiet text. */
  look: "yes" | "" | "later";
}

export interface Box {
  lead: string;
  /** At most one question, the notice's before the work list's. */
  question?: { need?: Need; text: string; where: string; replies: Reply[]; draft?: string; /** The item's own question, behind a fold. */ asked?: string };
  offer?: { label: string; goal: string; dir: string };
  quiet: string;
  recording?: boolean;
  /** The question has no replies to press, so the field asks for an answer. */
  answers: boolean;
  /** The owner's own question takes the box, and what needs them waits behind one line. */
  talk?: Talk;
  waiting: string;
  /** A live voice session takes the whole box. */
  voice?: Voice;
  hint: string;
  canTalk: boolean;
}

const COUNTED = ["Nothing needs you", "One needs you", "Two need you", "Three need you"];

/** How much needs the owner, in the same words in the bar and the app: the length of the page's needs, and the notices held back. */
export function needsYou(page: { needs?: string[] | null } | null | undefined, held = 0): string {
  const n = held + (page?.needs?.length ?? 0);
  return COUNTED[n] ?? `${n} need you`;
}

export function boxModel({ notice, pressed, needs, page, running, recording, talk, voice, hint = "", canTalk = false, down = false, refused = "", held = 0 }: Facts): Box {
  const need = needs[0];
  const about = need && page?.parts?.find((p) => p.item === need.id);
  // June's sentence is about the first thing on her page, so it stands only while that is shown; otherwise the count stands.
  const fromPage = need && page?.parts?.[0]?.item === need.id ? page?.lead : undefined;
  // The page's sentence already speaks of the running jobs.
  const box: Box = { lead: notice || pressed ? "" : refused ? refused : down ? "June is not running. Start June, then ask again." : fromPage || `${needsYou(page)}.`, quiet: running && !fromPage ? `${running} ${running === 1 ? "job is" : "jobs are"} running.` : "", answers: false, recording, waiting: "", hint, canTalk };
  if (voice) return { ...box, lead: "", quiet: "", voice };
  // A notice still to be answered comes first; anything else waits behind the conversation.
  // A refusal is said under the answer, and the Done line counts the notices that wait with what needs the owner.
  if (talk && (pressed || !notice)) return { ...box, lead: "", quiet: refused, talk, waiting: held || need ? needsYou(page, held) : "" };
  const later: Reply = { key: "", label: "Not now", look: "later" };
  if (pressed) box.question = { text: pressed, where: "", replies: [] };
  else if (notice) {
    const own = notice.actions?.length ? notice.actions : [{ key: "done", label: "Done" }];
    const actions = own.map((a, i): Reply => ({ ...a, look: i === 0 ? "yes" : "" }));
    box.question = { text: notice.title, where: notice.body, replies: [...actions, { key: "dismiss", label: "Dismiss", look: "later" }] };
  } else if (need) {
    // A drafted reply is sent and a session is opened with one press; a job takes one of June's answers or a typed one.
    const own = { draft: ["send", "Send"], session: ["open", "Open it"] }[need.source ?? ""];
    const replies = own ? [own] : (about?.replies ?? []).map((label) => [label, label]);
    box.answers = need.asks && replies.length === 0;
    box.question = { need, text: need.line, asked: need.question, where: need.dir.split("/").pop() ?? "", replies: [...replies.map(([key, label]): Reply => ({ key, label, look: "yes" })), later], draft: need.draft };
  } else box.offer = page?.parts?.find((p) => p.offer)?.offer ?? undefined;
  return box;
}

/** What the box says in plain text, sent with what the owner types so June knows what they answer. Input: the box. Output: its sentence, question with where it is from and its item, choices, draft and offer, or "" while it holds a conversation or voice. */
export function boxText({ lead, question, offer, talk, voice }: Box): string {
  if (talk || voice) return "";
  const q = question && [`Question: ${question.text}`, question.where && `From: ${question.where}`, question.need && `Item: ${question.need.id}`, question.replies.length && `Choices: ${question.replies.map((r) => r.label).join(" / ")}`, question.draft && `Draft reply: ${question.draft}`];
  return [lead, ...(q || []), offer && `Offer: ${offer.label} (${offer.goal})`].filter(Boolean).join("\n");
}
