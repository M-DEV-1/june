/** What a card on the bar and on the main page says, worked out from the notice, June's page and the work list. */

import { actionsFor, verdictOf } from "./actions";
import type { Need } from "./barwork";
import { stepStage, type Offer, type Ready, type Stage } from "./step";
import type { Notice } from "./shared/wire";

export interface Page {
  lead: string;
  /** The items that need the owner, in order. Every count and list of them is this one. */
  needs?: string[] | null;
  parts: { item: string; tier: string; text: string; about?: string; replies?: string[] | null; offer?: Offer | null; step_state?: string; step_note?: string; ready?: Ready | null }[] | null;
}

export interface Facts {
  notice?: Notice;
  /** The one line a pressed notice button leaves, which replaces the notice. */
  pressed?: string;
  /** What needs the owner, the one to show first. */
  needs: Need[];
  page?: Page | null;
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
  /** `text` is the subject, `about` June's one or two sentences on it, `asked` the item's question in its own words, with what is too long to show in `rest`, and `where` its project and pull request. */
  question?: { need?: Need; text: string; about?: string; /** What a review says must be fixed, one line each. */ points?: string[]; asked?: string; rest?: string; where: string; replies: Reply[]; draft?: string };
  /** The first step on the page, with its item and where it stands. */
  step?: { item: string; stage: Stage };
  /** The question shown can be answered in the owner's own words. */
  answers: boolean;
}

/** How long a press is ignored after another thing took the place of the one shown, in milliseconds. */
export const DEAF_MS = 400;

/** How long a question may be before the rest of it goes behind a fold, in characters. */
const ASKED_MOST = 240;

/** The letters and digits of a line, for telling whether two lines say the same. */
const plain = (line: string) => line.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, " ").trim();

/** A question as it is shown: nothing when the subject above it says it already, all of it, or its last sentences that fit in ASKED_MOST with what came before them for a fold. What the owner is about to allow always shows whole; the daemon offers it only when it is short. */
export function askedParts(question: string, subject = "", allow = false): [shown: string, rest: string] {
  if (allow) return [question, ""];
  if (plain(subject).includes(plain(question))) return ["", ""];
  if (question.length <= ASKED_MOST) return [question, ""];
  // The question itself stands at the end, so the last sentences show and what led up to them is folded.
  const from = question.length - ASKED_MOST;
  const start = question.slice(from).search(/[.!?…]\s/);
  const space = question.indexOf(" ", from);
  const cut = start >= 0 ? from + start + 1 : space >= 0 ? space : from;
  return [question.slice(cut).trim(), question.slice(0, cut).trim()];
}

/** The number at the end of a pull request's link. */
export const pullNumber = (pr = "") => /(\d+)\/?$/.exec(pr)?.[1];

/** The small line under a question: its project folder and its pull request's number. */
export function whereOf(dir = "", pr = ""): string {
  const n = pullNumber(pr);
  return [dir.split(/[\\/]/).filter(Boolean).pop(), n && `pull request ${n}`].filter(Boolean).join(" · ");
}

const COUNTED = ["Nothing needs you", "One needs you", "Two need you", "Three need you"];

/** How many need the owner, in words. Input: the length of the list barwork.needs gives. */
export function needsYou(waiting: number): string {
  return COUNTED[waiting] ?? `${waiting} need you`;
}

export function boxModel({ notice, pressed, needs, page }: Facts): Box {
  const need = needs[0];
  const about = need && page?.parts?.find((p) => p.item === need.id);
  // One thing that needs the owner is named by its own subject, so only a count of more than one stands over it.
  const box: Box = { lead: notice || pressed || needs.length === 1 ? "" : `${needsYou(needs.length)}.`, answers: false };
  if (pressed) box.question = { text: pressed, where: "", replies: [] };
  else if (notice) {
    const own = notice.actions?.length ? notice.actions : [{ key: "done", label: "Done" }];
    const actions = own.map((a, i): Reply => ({ ...a, look: i === 0 ? "yes" : "" }));
    box.question = { text: notice.title, where: notice.body, replies: [...actions, { key: "dismiss", label: "Dismiss", look: "later" }] };
  } else if (need) {
    // What can be pressed is one rule for the box and the page.
    const { actions, answers, note } = actionsFor(need, about?.replies ?? []);
    box.answers = answers;
    const [asked, rest] = askedParts(need.question, need.line, need.allow);
    // A review shows its verdict and what must be fixed where another item shows what it is about and its question.
    const verdict = need.review ? verdictOf(need.review) : undefined;
    box.question = { need, text: need.line, about: verdict?.says ?? need.about, points: verdict?.points, asked: verdict ? "" : asked, rest: verdict ? verdict.rest : need.message ? undefined : rest, where: [whereOf(need.dir, need.pr), need.review?.author].filter(Boolean).join(" · "), replies: actions, draft: need.draft || note || undefined };
    // A failed job has no answer to press, so the step on it is what can be done, with its own way to put it off.
    const stage = need.source === "job" && !need.asks && about ? stepStage(about) : undefined;
    if (stage) {
      box.question.replies = [];
      // What it will do is said once, by the head when that says it already.
      box.step = { item: need.id, stage: stage.at === "offer" ? { ...stage, goal: askedParts(stage.goal, need.line)[0] && stage.goal } : stage };
    }
  } else {
    for (const p of page?.parts ?? []) {
      const stage = stepStage(p);
      // The head names the item the step is for.
      if (stage) return { ...box, lead: p.text || box.lead, step: { item: p.item, stage } };
    }
  }
  return box;
}

/** What goes with the owner's words so June knows what they are about: what was shown, and the work item with its question. */
export interface Said {
  text: string;
  item: string;
  question: string;
}

/** Whether the card is one of the things June's face says are new to read: a step's result, a prepared reply or a finished review. */
export const boxShowsToRead = (box: Box): boolean => box.step?.stage.at === "ready" || !!box.question?.draft || box.question?.need?.source === "review";

/** Whether something on the card settles it from here: an answer, in ready words or the owner's own, a text June prepared, or a step she can take. Opening it elsewhere and putting it off do not. */
export const boxSettles = ({ question, step, answers }: Box): boolean =>
  answers || !!question?.replies.some((r) => r.look !== "later" && r.key !== "open" && r.key !== "default") || (!!step && (step.stage.at === "ready" ? step.stage.ready.text !== "" : step.stage.at !== "running"));

export const boxSaid = (box: Box): Said => ({ text: boxText(box), item: box.question?.need?.id ?? box.step?.item ?? "", question: box.question?.need?.question ?? "" });

/** What comes before the question in what the box said. */
const SHOWN_QUESTION = "Question: ";

/** The question in what the box said, which is all of it a reader of the chat is shown. Input: the text boxText made. Output: the question, or "" when it had none. */
export const shownQuestion = (said: string): string => said.split("\n").find((line) => line.startsWith(SHOWN_QUESTION))?.slice(SHOWN_QUESTION.length) ?? "";

/** What the box says in plain text, sent with what the owner types so June knows what they answer. Input: the box. Output: its sentence, question with where it is from and its item, choices, draft and offer. */
export function boxText({ lead, question, step }: Box): string {
  const q = question && [`${SHOWN_QUESTION}${question.text}`, question.where && `From: ${question.where}`, question.need && `Item: ${question.need.id}`, question.about && `About: ${question.about}`, question.points?.length && `Must fix: ${question.points.join("; ")}`, question.replies.length && `Choices: ${question.replies.map((r) => r.label).join(" / ")}`, question.draft && `${question.need?.review ? "Note" : "Draft reply"}: ${question.draft}`];
  return [lead, ...(q || []), step && (step.stage.at === "ready" ? [`Step: ${step.stage.ready.label}`, step.stage.ready.note && `June said: ${step.stage.ready.note}`, step.stage.ready.text && `Made: ${step.stage.ready.text}`].filter(Boolean).join("\n") : `Offer: ${step.stage.label}`)].filter(Boolean).join("\n");
}
