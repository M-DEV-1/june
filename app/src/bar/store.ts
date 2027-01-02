/** The hover window's one store: everything a person can see or do on June's bar. The components draw it, and the thunks in the files beside it are what a press, a key or a daemon event does. */

import { createSlice, nanoid, type PayloadAction, type ThunkAction, type UnknownAction } from "@reduxjs/toolkit";

import * as barwork from "../barwork";
import type { Need } from "../barwork";
import type { Box, Page, Said } from "../box";
import { isJobLive } from "../shared/job";
import { nameOf } from "../shared/notice";
import { readHide, type Hide } from "../shared/hide";
import { pageSeen } from "../shared/seen";
import type { DaemonEvent, Notice } from "../shared/wire";
import { placeholderMatter, type View } from "../state";
import type { Ready } from "../step";

/** The notice's place in the row of what waits, where every other thing has its item's id. */
export const NOTICE = "notice";

/** Who gets the typed words when it is not June: a person or a job through what it asked, as the owner saw it, or a step that came back lacking something. */
export type To = { name: string; need: Need } | { name: string; step: { item: string; ready: Ready } };

/** Something on its way to a person or a job. It waits HOLD_MS with Undo before it goes. */
export interface Sending {
  need: Need;
  text: string;
  by: "words" | "draft" | "approve" | "allow";
  /** The words were typed, so Undo gives them back to the line. */
  typed?: boolean;
  says: string;
  at: number;
  /** Undo is being pressed, so it does not go any more. */
  grasped?: boolean;
}

/** What could not be done, and what goes once more with Try again. */
export interface Trouble {
  says: string;
  again?: Sending;
}
/** Words that did not reach whom they were for. They stay until the owner sends them, takes them back or puts them away. */
export interface Unsent extends Trouble {
  id: string;
  text: string;
}

/** What the pill has grown by itself to ask. It is held as it came until the pill folds. */
export interface Asked {
  id: string;
  card: Box;
  notice?: Notice;
  /** The pointer has been on it. */
  touched?: boolean;
}

export interface Hover {
  /** The conversation, the field's text, the voice session, the dictation and the notice (see ../state.ts). */
  view: View;
  /** Whether the daemon answers, undefined before the first probe, and how many probes in a row it has missed. */
  up?: boolean;
  misses: number;
  canTalk?: boolean;
  items: barwork.WorkRow[];
  page: Page | null;
  jobs: barwork.Job[];
  /** The job that ended a moment ago. */
  ended?: { title: string; failed: boolean };
  call?: { name: string; startedAt: number };
  /** When the owner wants the bar off the screen. */
  hides: Hide;
  /** The recording has been announced, so a bar that hides in calls is off the screen unless the hotkey brought her back. */
  announced: boolean;
  summoned: boolean;
  open: boolean;
  /** The window has the keyboard, and the bar stays open without the pointer. */
  keys: boolean;
  held: boolean;
  over: boolean;
  /** Nobody has touched the machine for some minutes, so the light rests too. */
  alone: boolean;
  grown?: Asked;
  /** What has been in front of the owner already or was there before the bar was, so the pill does not grow for it. Undefined until the first list since June came up. */
  met?: string[];
  /** When June came up, in milliseconds. */
  since: number;
  /** The main mouse button is down, so nothing on the bar may change, and the pointer left meanwhile. */
  pressing: boolean;
  leftPressing: boolean;
  to?: To;
  /** What is in front of the owner, which stays there while it still waits. */
  front?: string;
  /** A reply the owner has changed, whose item has gone from the list. */
  kept?: Need;
  /** The replies and notes the owner has changed, by item. */
  drafts: Record<string, string>;
  /** The item whose text was just copied. */
  copied?: string;
  /** The conversation with June is on the bar until it was read. */
  talking: boolean;
  /** The questions that wait for the one being answered, in the order they were asked, and how many of the last questions are shown together. */
  next: { text: string; fresh: boolean }[];
  shown: number;
  /** What the owner's first question was asked under. */
  said: Said;
  sending?: Sending;
  /** What cannot be taken back any more and has not been answered yet. */
  going: Sending[];
  /** The items something is on its way to, which do not wait for the owner. */
  out: string[];
  told: string;
  trouble?: Trouble;
  /** What stands on a session's card while it is being opened, or after June could not open it. */
  recent?: { id: string; says: string; turns: string };
  unsent: Unsent[];
  /** The reviews whose approval the daemon refused, with the state of the pull request each was of. */
  refusals: Record<string, string>;
  /** The notices that came while the owner was busy here, oldest first. */
  waiting: Notice[];
  back: boolean;
  /** The question under way: how many were asked, the daemon's id for the last, and what came before that id did. */
  ask: { n: number; id?: string; pending: boolean; early: DaemonEvent[] };
  actId?: string;
  dictateId?: string;
  dictateStopping: boolean;
  /** Talking was asked for, and the daemon is still opening the microphone: when that was, or 0. */
  calling: number;
  /** The voice session folded the bar over half a typed question. */
  resume: boolean;
  seenAt: number;
}

/** The localStorage key under which the words that have not arrived are kept, for a page or a June that ends before they do. */
const UNSENT_KEY = "june-unsent";
/** Keeps what has not arrived, in the words the owner reads if June ends now. What was still held never went and can be sent with a press; of what had left nobody knows. */
export function keepUnsent({ unsent, going, sending }: Hover): void {
  const name = (s: Sending) => s.need.title || s.need.line;
  const kept: Unsent[] = [
    ...unsent,
    ...going.map((s) => ({ id: nanoid(), text: s.text, says: s.text ? `June closed while sending to ${name(s)}. Look there before you send it again.` : `June closed during this, so look whether it went: ${s.says}.` })),
    ...(sending ? [{ id: nanoid(), text: sending.text, says: sending.text ? `Not sent to ${name(sending)}, since June closed first.` : `June closed before this was done: ${sending.says}.`, again: sending.text ? { ...sending, grasped: false } : undefined }] : []),
  ];
  try {
    if (kept.length) localStorage.setItem(UNSENT_KEY, JSON.stringify(kept));
    else localStorage.removeItem(UNSENT_KEY);
  } catch {
    /* storage blocked */
  }
}
function keptUnsent(): Unsent[] {
  try {
    const kept: unknown = JSON.parse(localStorage.getItem(UNSENT_KEY) ?? "[]");
    return Array.isArray(kept) ? kept.filter((u) => u?.id && typeof u.says === "string" && typeof u.text === "string") : [];
  } catch {
    return [];
  }
}

const initialState = (): Hover => ({
  view: { matters: [placeholderMatter()], current: 0, input: "", state: "empty", dictating: false, hint: "", voice: "", voiceState: "idle" },
  hides: readHide(), misses: 0, items: [], page: null, jobs: [], announced: false, summoned: false, open: false, keys: false, held: false, over: false, alone: false, since: 0, pressing: false, leftPressing: false,
  drafts: {}, talking: false, next: [], shown: 1, said: { text: "", item: "", question: "" }, out: [], told: "", going: [], unsent: keptUnsent(), refusals: {}, waiting: [], back: false,
  ask: { n: 0, pending: false, early: [] }, dictateStopping: false, calling: 0, resume: false, seenAt: pageSeen(),
});

export const headOf = (n: Need): string => (n.review?.verdict as { head?: string } | undefined)?.head ?? "";
/** The last question of the conversation. */
export const lastTurn = (s: Hover) => s.view.matters[s.view.current]?.turns.slice(-1)[0];
/** June has said all she has to say to the last question. */
export const answered = (s: Hover) => {
  const turn = lastTurn(s);
  return s.talking && s.view.state !== "asking" && !!turn?.a && !(turn.job && isJobLive(turn.job.state));
};

const without = (list: string[], id: string) => list.filter((x) => x !== id);

const slice = createSlice({
  name: "hover",
  initialState,
  reducers: {
    viewed: (s, a: PayloadAction<View>) => void (s.view = a.payload),
    /** A daemon that is busy can miss one probe and still be there, so it takes two in a row to call it gone. */
    probed(s, { payload: { ok, at } }: PayloadAction<{ ok: boolean; at: number }>) {
      if (ok && !s.up) [s.since, s.met] = [at, undefined];
      s.misses = ok ? 0 : s.misses + 1;
      if (ok || s.misses >= 2 || s.up === undefined) s.up = ok;
    },
    talkable: (s, a: PayloadAction<boolean | undefined>) => void (s.canTalk = a.payload),
    listed(s, { payload: p }: PayloadAction<{ items: barwork.WorkRow[]; page: Page | null; jobs?: barwork.Job[]; kept?: Need }>) {
      s.items = p.items;
      s.page = p.page;
      s.kept = p.kept;
      if (p.jobs) s.jobs = p.jobs;
    },
    jobMoved(s, { payload: j }: PayloadAction<{ id: string; state: string; goal?: string; last?: string }>) {
      s.jobs = barwork.jobMoved(s.jobs, j);
      if (j.state === "done" || j.state === "failed") s.ended = { title: barwork.titleOf(j.goal), failed: j.state === "failed" };
    },
    endedShown: (s) => void (s.ended = undefined),
    called(s, a: PayloadAction<Hover["call"]>) {
      if (!a.payload || !s.call) s.announced = s.summoned = false;
      s.call = a.payload;
    },
    announced: (s) => void (s.announced = true),
    hideChosen: (s, a: PayloadAction<Hide>) => void (s.hides = a.payload),
    /** Input: whether the hotkey brought June back during a call. */
    opened(s, { payload: summoned }: PayloadAction<boolean>) {
      s.open = true;
      s.back = false;
      s.recent = undefined;
      if (s.grown) s.front = s.grown.id;
      s.grown = undefined;
      if (!s.view.voice) s.resume = false;
      s.summoned ||= summoned;
    },
    /** A conversation that was read is over with the closing; one June still owes an answer to stays. Words begun for somebody stay with whom they are for. */
    closed(s) {
      if (answered(s)) s.talking = false;
      s.open = s.keys = s.held = s.over = s.pressing = s.leftPressing = s.summoned = false;
      s.kept = s.trouble = undefined;
      if (!s.view.input.trim()) s.to = undefined;
      s.jobs = barwork.seen(s.jobs);
      if (s.ended?.failed) s.ended = undefined;
    },
    keyed: (s) => void (s.keys = s.held = true),
    keysLost: (s) => void (s.keys = s.held = false),
    entered(s) {
      s.over = true;
      if (s.grown) s.grown.touched = true;
      s.leftPressing = false;
    },
    left(s) {
      if (s.pressing) s.leftPressing = true;
      else s.over = false;
    },
    leftAlone: (s, a: PayloadAction<boolean>) => void (s.alone = a.payload),
    /** It grows by itself only where the pointer was just seen elsewhere, so an earlier leaving that was never told ends here. */
    grew(s, a: PayloadAction<Asked | undefined>) {
      s.grown = a.payload && { ...a.payload, touched: false };
      if (a.payload) s.over = s.leftPressing = false;
    },
    /** Input: the names of what the owner has had in front of them. */
    metAll: (s, a: PayloadAction<string[]>) => void (s.met = [...new Set([...(s.met ?? []), ...a.payload])]),
    pressed: (s) => void (s.pressing = true),
    released: (s) => void (s.pressing = s.leftPressing = false),
    aimed: (s, a: PayloadAction<To | undefined>) => void (s.to = a.payload),
    fronted: (s, a: PayloadAction<string | undefined>) => void (s.front = a.payload),
    drafted(s, { payload: p }: PayloadAction<{ id: string; text: string }>) {
      s.drafts[p.id] = p.text;
      s.held = s.open;
      if (s.kept?.id === p.id && s.kept.draft === p.text) s.kept = undefined;
    },
    copied: (s, a: PayloadAction<string | undefined>) => void (s.copied = a.payload),
    recalled: (s, a: PayloadAction<Hover["recent"]>) => void (s.recent = a.payload),
    /** A step was pressed, which step.ts keeps, so the page is worked out again. */
    stepped: (s) => void (s.page &&= { ...s.page }),
    /** The owner asks June; what stood in front goes with the first question only. */
    asks(s, { payload: { said, follows } }: PayloadAction<{ said?: Said; follows: boolean }>) {
      if (said) s.said = said;
      s.shown = follows ? s.shown + 1 : 1;
      s.talking = true;
      s.trouble = undefined;
      s.told = "";
    },
    queued: (s, a: PayloadAction<Hover["next"][number]>) => void s.next.push(a.payload),
    unqueued: (s) => void s.next.shift(),
    talked: (s) => void (s.talking = false),
    askSent(s) {
      s.ask = { n: s.ask.n + 1, pending: true, early: [] };
      s.said.text = "";
    },
    askNamed: (s, a: PayloadAction<string | undefined>) => void (s.ask = { n: s.ask.n, id: a.payload, pending: false, early: [] }),
    askEarly: (s, a: PayloadAction<DaemonEvent>) => void s.ask.early.push(a.payload),
    actNamed: (s, a: PayloadAction<string | undefined>) => void (s.actId = a.payload),
    /** Something was pressed that goes to a person or a job: it leaves the list and waits on the line. */
    holding(s, a: PayloadAction<Sending>) {
      s.sending = a.payload;
      s.out.push(a.payload.need.id);
      s.trouble = s.to = undefined;
      s.told = "";
    },
    grasped: (s) => void (s.sending && (s.sending.grasped = true)),
    undone(s) {
      if (s.sending) s.out = without(s.out, s.sending.need.id);
      s.sending = undefined;
    },
    /** From here it cannot be taken back. */
    leaves(s) {
      if (s.sending) s.going.push(s.sending);
      s.sending = undefined;
    },
    arrived: (s, a: PayloadAction<string>) => void (s.going = s.going.filter((x) => x.need.id !== a.payload)),
    /** The daemon took it, or the owner put it off. */
    settled(s, { payload: p }: PayloadAction<{ id: string; told?: string }>) {
      if (s.page) s.page.needs = without(s.page.needs ?? [], p.id);
      delete s.drafts[p.id];
      s.told = p.told ?? "";
    },
    came: (s, a: PayloadAction<string>) => void (s.out = without(s.out, a.payload)),
    refused: (s, { payload: n }: PayloadAction<Need>) => void (s.refusals[n.id] = headOf(n)),
    toldShown: (s) => void (s.told = ""),
    troubled: (s, a: PayloadAction<Trouble | undefined>) => void (s.trouble = a.payload),
    unsentCame: (s, a: PayloadAction<Unsent>) => void s.unsent.push(a.payload),
    putAway: (s, a: PayloadAction<string>) => void (s.unsent = s.unsent.filter((u) => u.id !== a.payload)),
    waits: (s, { payload: p }: PayloadAction<{ notice: Notice; first?: boolean }>) => void (p.first ? s.waiting.unshift(p.notice) : s.waiting.push(p.notice)),
    unwaited: (s, a: PayloadAction<string[]>) => void (s.waiting = s.waiting.filter((n) => !a.payload.includes(nameOf(n)))),
    backOffered: (s, a: PayloadAction<boolean>) => void (s.back = a.payload),
    dictateNamed: (s, a: PayloadAction<string | undefined>) => void (s.dictateId = a.payload),
    dictateStops: (s, a: PayloadAction<boolean>) => void (s.dictateStopping = a.payload),
    calls: (s, a: PayloadAction<number>) => void (s.calling = a.payload),
    resumes: (s) => void (s.resume = true),
    summoned: (s) => void (s.summoned = true),
    pageShown: (s, a: PayloadAction<number>) => void (s.seenAt = a.payload),
  },
});
export const h = slice.actions;
export const fold = slice.reducer;

export type Run<R = void> = ThunkAction<R, Hover, unknown, UnknownAction>;
