/** What the box says, worked out from the notice, June's page and the work list, and drawn by box-view.ts. */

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
  running: number;
  /** The coding jobs, for the running ones to be shown by name. */
  jobs?: { id: string; state: string; title?: string; doing?: string }[];
  /** A call is being recorded. */
  recording?: boolean;
  talk?: Talk;
  voice?: Voice;
  /** What the field says while it is listening or has something to report. */
  hint?: string;
  /** Why June could not do what was just asked of her, when no question is waiting for it. */
  refused?: string;
  /** That the owner's typed answer was sent, in the words to say. */
  sent?: string;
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
  /** The conversation has more than one question, so it can be taken to the main window. */
  long?: boolean;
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
  /** `text` is the subject, `about` June's one or two sentences on it, `asked` the item's question in its own words, with what is too long to show in `rest`, and `where` its project and pull request. */
  question?: { need?: Need; text: string; about?: string; /** What a review says must be fixed, one line each. */ points?: string[]; asked?: string; rest?: string; where: string; replies: Reply[]; draft?: string };
  /** The first step on the page, with its item and where it stands. */
  step?: { item: string; stage: Stage };
  quiet: string;
  /** Up to JOBS_NAMED running jobs by name, with what each does now, each with its own Stop. */
  jobs?: { id: string; title: string; doing: string }[];
  recording?: boolean;
  /** The field is the answer to the question shown. */
  answers: boolean;
  /** The owner's own question takes the box, and what needs them waits behind one line. */
  talk?: Talk;
  waiting: string;
  /** A live voice session takes the whole box. */
  voice?: Voice;
  hint: string;
  canTalk: boolean;
}

/** How long a press is ignored after another thing took the place of the one shown, in milliseconds. */
export const DEAF_MS = 400;

/** How long a question may be before the rest of it goes behind a fold, in characters. */
const ASKED_MOST = 240;

/** The letters and digits of a line, for telling whether two lines say the same. */
const plain = (line: string) => line.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, " ").trim();

/** A question as it is shown: nothing when the subject above it says it already, all of it, or its last sentences that fit in ASKED_MOST with what came before them for a fold. What the owner is about to allow is never left out: its start shows, and all of it is in the fold when it is long. */
export function askedParts(question: string, subject = "", allow = false): [shown: string, rest: string] {
  if (allow) return question.length <= ASKED_MOST ? [question, ""] : [`${question.slice(0, ASKED_MOST).trim()}…`, question];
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

/** How many need the owner, in the same words in the bar and the app. Input: the length of the list barwork.needs gives, and the notices held back. */
export function needsYou(waiting: number, held = 0): string {
  return COUNTED[waiting + held] ?? `${waiting + held} need you`;
}

/** How many running jobs the box shows by name before it only counts them. */
const JOBS_NAMED = 3;

export function boxModel({ notice, pressed, needs, page, running, jobs = [], recording, talk, voice, hint = "", canTalk = false, down = false, refused = "", sent = "", held = 0 }: Facts): Box {
  const need = needs[0];
  const about = need && page?.parts?.find((p) => p.item === need.id);
  // One thing that needs the owner is named by its own subject, so only a count of more than one stands over it.
  const counted = needs.length === 1 ? "" : `${needsYou(needs.length)}.`;
  // What could not be done stands in the head row when that is free, and otherwise under what is shown.
  const under = notice || pressed || need;
  // A running job is shown by its name where that is known, and the rest are counted.
  const named = jobs.filter((j) => j.state === "running" && j.title).slice(0, JOBS_NAMED).map((j) => ({ id: j.id, title: j.title ?? "", doing: j.doing ?? "" }));
  const rest = running - named.length;
  const box: Box = { lead: notice || pressed ? "" : refused && !under ? refused : down ? "June is not running. Start June, then ask again." : counted, quiet: refused && under ? refused : sent ? sent : rest > 0 ? `${rest} ${named.length ? "more " : ""}${rest === 1 ? "job is" : "jobs are"} running.` : "", jobs: named, answers: false, recording, waiting: "", hint, canTalk };
  if (voice) return { ...box, lead: "", quiet: "", voice };
  // A notice still to be answered comes first; anything else waits behind the conversation.
  // A refusal is said under the answer, and the Done line counts the notices that wait with what needs the owner.
  if (talk && (pressed || !notice)) return { ...box, lead: "", quiet: refused, talk, waiting: held || need ? needsYou(needs.length, held) : "" };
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
    box.question = { need, text: need.line, about: verdict?.says ?? need.about, points: verdict?.points, asked: verdict ? "" : asked, rest: verdict ? verdict.rest : rest, where: [whereOf(need.dir, need.pr), need.review?.author].filter(Boolean).join(" · "), replies: actions, draft: need.draft || note || undefined };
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
      // The head names the item the step is for; what could not be done goes under it.
      if (stage) return { ...box, lead: p.text || box.lead, quiet: refused || box.quiet, step: { item: p.item, stage } };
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

/** Whether the box shows one of the things the pill's lit dot is for: a step's result, a prepared reply or a finished review. Opening it for anything else leaves the dot lit. */
export const boxShowsToRead = (box: Box): boolean => box.step?.stage.at === "ready" || !!box.question?.draft || box.question?.need?.source === "review";

export const boxSaid = (box: Box): Said => ({ text: boxText(box), item: box.question?.need?.id ?? box.step?.item ?? "", question: box.question?.need?.question ?? "" });

/** What comes before the question in what the box said. */
const SHOWN_QUESTION = "Question: ";

/** The question in what the box said, which is all of it a reader of the chat is shown. Input: the text boxText made. Output: the question, or "" when it had none. */
export const shownQuestion = (said: string): string => said.split("\n").find((line) => line.startsWith(SHOWN_QUESTION))?.slice(SHOWN_QUESTION.length) ?? "";

/** What the box says in plain text, sent with what the owner types so June knows what they answer. Input: the box. Output: its sentence, question with where it is from and its item, choices, draft and offer, or "" while it holds a conversation or voice. */
export function boxText({ lead, question, step, talk, voice }: Box): string {
  if (talk || voice) return "";
  const q = question && [`${SHOWN_QUESTION}${question.text}`, question.where && `From: ${question.where}`, question.need && `Item: ${question.need.id}`, question.about && `About: ${question.about}`, question.points?.length && `Must fix: ${question.points.join("; ")}`, question.replies.length && `Choices: ${question.replies.map((r) => r.label).join(" / ")}`, question.draft && `${question.need?.review ? "Note" : "Draft reply"}: ${question.draft}`];
  return [lead, ...(q || []), step && (step.stage.at === "ready" ? [`Step: ${step.stage.ready.label}`, step.stage.ready.note && `June said: ${step.stage.ready.note}`, step.stage.ready.text && `Made: ${step.stage.ready.text}`].filter(Boolean).join("\n") : `Offer: ${step.stage.label}`)].filter(Boolean).join("\n");
}
