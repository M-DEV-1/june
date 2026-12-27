/** The hover window's one store. Everything a person can see or do on June's bar lives here; the components draw it, and the thunks below are what a press, a key or a daemon event does. */

import { configureStore, createListenerMiddleware, createSelector, createSlice, isAnyOf, nanoid, type PayloadAction, type ThunkAction, type UnknownAction } from "@reduxjs/toolkit";

import { allow, approve, approving, HOLD_MS, say, sentTo, type Posted } from "../actions";
import { OPEN_AT_KEY } from "../app/state";
import * as barwork from "../barwork";
import type { Need } from "../barwork";
import { boxStep } from "../box-step";
import { boxModel, boxSaid, boxShowsToRead, type Box, type Page, type Said } from "../box";
import * as daemon from "../daemon";
import { markPageSeen, pageSeen } from "../shared/seen";
import { isJobLive } from "../shared/job";
import { closeNotice, nameOf } from "../shared/notice";
import type { JuneState } from "../shared/faces";
import type { DaemonEvent, Notice } from "../shared/wire";
import { LINE_KEEPS_MS, NOTICE_MS, noticeActionLine, placeholderMatter, step, stepLabel, type Event, type View } from "../state";
import { stageLacks, stepStage, stepTell, type Ready, type Stage } from "../step";
import { renderLevelEvent } from "../waveform";
import { createLevels } from "./wave";

/** How long the pointer rests on the bar before it says what is going on, before it opens on something that waits, and is away before it closes, in milliseconds. */
const PEEK_MS = 60;
const HOVER_OPEN_MS = 120;
const HOVER_CLOSE_MS = 320;
/** How long June says she is recording before she leaves the screen for the rest of the call. */
const ANNOUNCE_MS = 4000;
/** How long a sentence about what has just been done stays. */
const TOLD_MS = 4000;
/** How long the way back is offered after "Open it". */
const BACK_MS = 10 * 60_000;
/** How long the field shows why a dictation gave nothing. */
const HINT_MS = 6000;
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
  /** The recording has been announced, so June is off the screen unless the hotkey brought her back. */
  announced: boolean;
  summoned: boolean;
  open: boolean;
  /** The window has the keyboard, and the bar stays open without the pointer. */
  keys: boolean;
  held: boolean;
  over: boolean;
  peek: boolean;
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
  /** How often a step was pressed: step.ts keeps the press itself. */
  steps: number;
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
function keepUnsent({ unsent, going, sending }: Hover): void {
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
  misses: 0, items: [], page: null, jobs: [], announced: false, summoned: false, open: false, keys: false, held: false, over: false, peek: false, pressing: false, leftPressing: false,
  drafts: {}, steps: 0, talking: false, next: [], shown: 1, said: { text: "", item: "", question: "" }, out: [], told: "", going: [], unsent: keptUnsent(), refusals: {}, waiting: [], back: false,
  ask: { n: 0, pending: false, early: [] }, dictateStopping: false, calling: 0, resume: false, seenAt: pageSeen(),
});

const headOf = (n: Need): string => (n.review?.verdict as { head?: string } | undefined)?.head ?? "";
const without = (list: string[], id: string) => list.filter((x) => x !== id);

const slice = createSlice({
  name: "hover",
  initialState,
  reducers: {
    viewed: (s, a: PayloadAction<View>) => void (s.view = a.payload),
    /** A daemon that is busy can miss one probe and still be there, so it takes two in a row to call it gone. */
    probed(s, { payload: ok }: PayloadAction<boolean>) {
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
    /** Input: whether the hotkey brought June back during a call. */
    opened(s, { payload: summoned }: PayloadAction<boolean>) {
      s.open = true;
      s.back = false;
      if (!s.view.voice) s.resume = false;
      s.summoned ||= summoned;
    },
    /** A conversation that was read is over with the closing; one June still owes an answer to stays. Words begun for somebody stay with whom they are for. */
    closed(s) {
      if (answered(s)) s.talking = false;
      s.open = s.keys = s.held = s.over = s.peek = s.pressing = s.leftPressing = s.summoned = false;
      s.front = s.kept = s.trouble = undefined;
      if (!s.view.input.trim()) s.to = undefined;
      s.jobs = barwork.seen(s.jobs);
      if (s.ended?.failed) s.ended = undefined;
    },
    keyed: (s) => void (s.keys = s.held = true),
    keysLost: (s) => void (s.keys = s.held = false),
    entered(s) {
      s.over = true;
      s.leftPressing = false;
    },
    left(s) {
      if (s.pressing) s.leftPressing = true;
      else s.over = s.peek = false;
    },
    peeked: (s) => void (s.peek = true),
    pressed: (s) => void (s.pressing = true),
    released: (s) => void (s.pressing = s.leftPressing = false),
    aimed: (s, a: PayloadAction<To | undefined>) => void (s.to = a.payload),
    fronted: (s, a: PayloadAction<string | undefined>) => void (s.front = a.payload),
    drafted(s, { payload: p }: PayloadAction<{ id: string; text: string }>) {
      s.drafts[p.id] = p.text;
      s.held = true;
      if (s.kept?.id === p.id && s.kept.draft === p.text) s.kept = undefined;
    },
    copied: (s, a: PayloadAction<string | undefined>) => void (s.copied = a.payload),
    stepped: (s) => void (s.steps += 1),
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
    pageShown: (s, a: PayloadAction<number>) => void (s.seenAt = a.payload),
  },
});
export const h = slice.actions;

type Run<R = void> = ThunkAction<R, Hover, unknown, UnknownAction>;

/* What is drawn, worked out from the store. */

export const lastTurn = (s: Hover) => s.view.matters[s.view.current]?.turns.slice(-1)[0];
/** June has said all she has to say to the last question. */
export const answered = (s: Hover) => {
  const turn = lastTurn(s);
  return s.talking && s.view.state !== "asking" && !!turn?.a && !(turn.job && isJobLive(turn.job.state));
};
/** The bar holds something of the owner's own, which stays until they end it. */
const mine = (s: Hover) => s.talking || onAir(s);
/** A talk or a dictation has the line. */
export const onAir = (s: Hover) => s.calling > 0 || !!s.view.voice || !!s.view.dictating;
export const selectAway = (s: Hover) => !!s.call && s.announced && !s.summoned && !s.sending && !s.going.length && !onAir(s);

/** What needs the owner, in the daemon's order, without what they have just dealt with. */
export const selectNeeds = createSelector([(s: Hover) => s.items, (s: Hover) => s.page, (s: Hover) => s.out, (s: Hover) => s.refusals, (s: Hover) => s.kept], (items, page, out, refusals, kept) => {
  const listed = barwork.needs(items, page).filter((n) => !out.includes(n.id)).map((n) => (n.review && refusals[n.id] === headOf(n) ? { ...n, refused: true } : n));
  return kept && !listed.some((n) => n.id === kept.id) ? [kept, ...listed] : listed;
});
/** Every thing that waits, the notice first. Its length and `waiting` are the one count. */
const selectQueue = createSelector([selectNeeds, (s: Hover) => !!s.view.notice], (needs, notice) => [...(notice ? [NOTICE] : []), ...needs.map((n) => n.id)]);
/** The steps on the page that something can be done about. */
const selectSteps = createSelector([(s: Hover) => s.page, (s: Hover) => s.steps], (page) => (page?.parts ?? []).filter((p) => stepStage(p)).map((p) => p.item));
/** What is in front: what was there while it still waits, else the first thing that does, else the first step June offers. */
export const selectFront = createSelector([selectQueue, selectSteps, (s: Hover) => s.front], (queue, steps, front) => (front !== undefined && (queue.includes(front) || steps.includes(front)) ? front : (queue[0] ?? steps[0])));

/** The card under the line, worked out by the rules the main page has too. */
export const selectCard = createSelector([selectFront, selectNeeds, (s: Hover) => s.view.notice, (s: Hover) => s.page, (s: Hover) => s.steps], (front, needs, notice, page): Box | undefined => {
  if (front === undefined) return undefined;
  if (front === NOTICE) return boxModel({ notice, pressed: notice && noticeActionLine(notice, new Date()), needs: [] });
  const need = needs.find((n) => n.id === front);
  return need ? boxModel({ needs: [need], page }) : boxModel({ needs: [], page: page && { ...page, parts: page.parts?.filter((p) => p.item === front) ?? null } });
});
/** Where the front one stands in the row of what waits, 0 for a step that waits for nobody, and how many wait. */
export const selectPlace = createSelector([selectQueue, selectFront, (s: Hover) => s.waiting.length], (queue, front, held) => ({ at: queue.indexOf(front ?? "") + 1, of: queue.length + held }));

/** Whether the owner is at the bar with something, so that news waits. */
const busy = (s: Hover) => s.open && (mine(s) || s.over || s.view.input !== "" || s.kept !== undefined);

/** The bar while it is closed: one line. */
export interface Line {
  id: "sending" | "trouble" | "told" | "voice" | "down" | "thinking" | "notice" | "record" | "ended" | "waits" | "answer" | "acting" | "jobs" | "rest";
  face: JuneState;
  words: string;
  mute: boolean;
  lamp: "" | "a" | "r";
  more: number;
}

/** The sound of the talk or the dictation, 20 readings a second, which go past the store straight to the picture. */
export const sound = createLevels();

/** The lines on which the pointer resting opens what waits. */
const OPENS = ["trouble", "notice", "waits", "answer"];

/** What the closed bar says, the most pressing first. A job and a question never hide a call or a voice session. */
export function selectLine(s: Hover): Line {
  const line = (id: Line["id"], face: JuneState, words = "", over: Partial<Line> = {}): Line => ({ id, face, words, mute: false, lamp: "", more: 0, ...over });
  const turn = lastTurn(s);
  const doing = turn?.steps?.filter((x) => !x.error).slice(-1)[0];
  const now = doing ? stepLabel(doing.name, doing.detail) : (turn?.q ?? "");
  const needs = selectNeeds(s);
  if (onAir(s)) return line("voice", "listening");
  const going = s.sending ?? s.going[0];
  if (going) return line("sending", "thinking", going.says);
  if (s.trouble) return line("trouble", "refused", s.trouble.says, { lamp: "a" });
  if (s.told) return line("told", "done", s.told);
  if (s.up === false) return line("down", "asleep", "June stopped.", { mute: true });
  if (s.view.state === "asking") return line("thinking", "thinking", now, { more: s.next.length });
  if (s.view.notice) return line("notice", "noticed", noticeActionLine(s.view.notice, new Date()) ?? s.view.notice.title, { lamp: "a", more: selectPlace(s).of - 1 });
  if (s.call) return line("record", "recording", s.call.name ? `Recording ${s.call.name}` : "Recording a call", { lamp: "r" });
  // What the owner has just asked for comes before everything that was here already.
  if (answered(s)) return line("answer", "speaking", turn?.failed ? "June could not answer." : "June has your answer.");
  const unsent = s.unsent[s.unsent.length - 1];
  if (unsent) return line("trouble", "refused", unsent.says, { lamp: "a" });
  if (s.ended) return s.ended.failed ? line("ended", "refused", `Stopped: ${s.ended.title}`, { lamp: "a" }) : line("ended", "done", `Finished: ${s.ended.title}`);
  if (needs.length) return line("waits", "noticed", needs[0].line, { lamp: "a", more: selectPlace(s).of - 1 });
  if (s.talking && turn?.job) return line("acting", "thinking", now);
  const running = s.jobs.filter((j) => j.state === "running");
  if (s.jobs.length) return line("jobs", "watching", s.peek ? [running[0]?.title ?? s.jobs[0].title, running.length > 1 && `${running.length - 1} more running`].filter(Boolean).join(" · ") : "", { mute: true });
  const news = barwork.toRead(s.items, s.page, s.seenAt);
  return line("rest", news ? "noticed" : "watching", s.peek ? (news ? "Something new to read" : "Nothing needs you") : "", { mute: true });
}

/* What the desktop shell does for the page. wireWindow fills it in; in a plain browser nothing happens. */
export const desk = {
  raise: async (): Promise<void> => {},
  release: (): void => {},
  remember: async (): Promise<boolean> => false,
  back: (): void => {},
  chime: (): void => {},
  /** The page's own read of the daemon's stream, which the shell takes over. */
  events: (run: (ev: DaemonEvent) => void): void => void daemon.events(run),
  token: async (): Promise<string | undefined> => undefined,
};

/** Posts to the daemon and gives the status and the answer's text, or status 0 when nothing answered. */
const posted = (path: string, body?: object): Promise<Posted> => daemon.post(path, body).then(async (r) => ({ status: r?.status ?? 0, text: (await r?.text().catch(() => "")) ?? "" }));

/* Opening and closing. */

export const open = (keys: boolean, summoned = false): Run => (dispatch, get) => {
  dispatch(h.opened(summoned));
  void dispatch(refresh());
  if (keys) void dispatch(takeKeys());
  if (selectCard(get()) && boxShowsToRead(selectCard(get())!)) dispatch(markSeen());
};
/** Takes the keyboard for the line. A bar that was closed while the window came up gives it back. */
export const takeKeys = (): Run<Promise<void>> => async (dispatch, get) => {
  if (get().keys) return;
  dispatch(h.keyed());
  await desk.raise();
  if (!get().keys) desk.release();
};
/** Closes the bar to its line. `handing` means the main window is about to take the keyboard, so it is not given back to the window that had it before. */
export const close = (handing = false): Run => (dispatch, get) => {
  const { open: was, keys } = get();
  if (!was) return;
  dispatch(h.closed());
  if (keys && !handing) desk.release();
};
/** The hotkey opens the bar with the keyboard, gives the keyboard to one that is open without it, and closes one that has it. */
export const hotkey = (): Run => (dispatch, get) => {
  const { open: opened, keys, call } = get();
  if (opened && !keys) return void dispatch(takeKeys());
  dispatch(opened ? close() : open(true, call !== undefined));
};
/** The window lost the keyboard to another one. */
export const blurred = (): Run => (dispatch, get) => {
  dispatch(released(false));
  dispatch(h.keysLost());
  if (!get().over && !mine(get())) dispatch(close());
};
/** The mouse button came up, or the press ended without saying so. Input: whether the pointer is over the bar then. */
export const released = (inside: boolean): Run => (dispatch, get) => {
  dispatch(letGo());
  const { pressing, leftPressing } = get();
  if (!pressing) return;
  dispatch(h.released());
  if (leftPressing && !inside) dispatch(h.left());
};
const markSeen = (): Run => (dispatch) => {
  markPageSeen();
  dispatch(h.pageShown(pageSeen()));
};
/** Opens the main window at a place and a row, which are left in the localStorage both windows share. */
const showIn = (place: string, id = ""): Run => (dispatch) => {
  dispatch(close(true));
  try {
    localStorage.setItem(OPEN_AT_KEY, JSON.stringify({ place, id }));
  } catch {
    /* storage blocked */
  }
  void daemon.post("/window?action=open");
};
export const setUpTalking = (): Run => showIn("settings");
export const continueInJune = (): Run => (dispatch, get) => {
  const id = get().view.conversationId;
  dispatch(h.talked());
  dispatch(showIn("chats", id));
};

/* The daemon: whether it runs, and what it says. */

/** The last read of the token and the daemon's state, which a question waits for. */
let connecting: Promise<void> | undefined;
let streaming = false;

/** Reads the token again, since it changes on every daemon restart, and asks whether the daemon is there. */
export const connect = (): Run<Promise<void>> => (dispatch) =>
  (connecting = (async () => {
    daemon.setToken(await desk.token());
    dispatch(h.probed(await daemon.probe()));
  })());

/** Connects again and reads what the bar shows. Nothing waits for it. */
export const refresh = (): Run<Promise<void>> => async (dispatch, get) => {
  await dispatch(connect());
  if (!get().up) return;
  if (!streaming) {
    streaming = true;
    desk.events((ev) => void dispatch(onEvent(ev)));
  }
  void dispatch(syncCall());
  void dispatch(sync(true));
  void dispatch(syncVoice());
  void daemon.canTalk().then((can) => dispatch(h.talkable(can)));
};

/** Reads the work list and June's page about it. Input: whether the running jobs are read from it too, for a bar that has only just started listening. */
const sync = (jobs = false): Run<Promise<void>> => async (dispatch, get) => {
  const list = await daemon.workList();
  if (!list) return;
  // A reply the owner has changed is not taken from under them.
  const s = get();
  const edited = s.open ? selectNeeds(s).find((n) => n.id === s.front && n.draft !== undefined && (s.drafts[n.id] ?? n.draft) !== n.draft) : undefined;
  dispatch(h.listed({ items: list.items, page: list.page ?? null, jobs: jobs ? barwork.jobsOn(list.items) : undefined, kept: edited }));
};

/** Reads the running recording. A daemon that is up and did not answer says nothing about the call. */
export const syncCall = (): Run<Promise<void>> => async (dispatch, get) => {
  const live = await daemon.meetingLive();
  if (live === undefined && get().up && get().call) return;
  dispatch(h.called(live ? { name: live.window, startedAt: Date.parse(live.started_at) } : undefined));
};

/** Joins the live session the daemon is running, or drops one that has ended while nothing was told here. */
const syncVoice = (): Run<Promise<void>> => async (dispatch, get) => {
  const live = await daemon.voiceStatus();
  if (!live) return;
  if (!live.active) return void (get().view.voice && dispatch(send({ kind: "voiceOff" })));
  if (live.id !== get().view.voice) dispatch(send({ kind: "voiceOn", id: live.id }));
  for (const type of ["state", "line", "mic"] as const) {
    const text = live[type];
    if (text) dispatch(send({ kind: "voiceEvent", ev: { id: live.id, type, text } }));
  }
};

/** Applies one event off the daemon's stream. */
export const onEvent = (ev: DaemonEvent): Run => (dispatch, get) => {
  const s = get();
  switch (ev.type) {
    case "connected":
      return void dispatch(refresh());
    case "notice":
      return ev.notice && dispatch(noticed(ev.notice));
    case "code":
      return void dispatch(h.jobMoved(JSON.parse(ev.detail ?? "{}")));
    case "work":
      if (JSON.parse(ev.detail ?? "{}").ping && !s.call && !s.view.voice) desk.chime();
      return void dispatch(sync());
    case "recording":
      return void dispatch(syncCall());
    case "dictation":
      // Its own silence ends a dictation, and the words come here. A failed one carries no words.
      if (ev.id === s.dictateId) void dispatch(dictated(starting, ev.failed ? undefined : (ev.text ?? "")));
      return;
    case "act":
      return void (s.actId && ev.id === s.actId && dispatch(send({ kind: "daemonEvent", ev })));
  }
  const talks = !!s.view.voice && ev.id === s.view.voice;
  if (ev.type === "level") return void ((talks || s.view.dictating) && sound.tell(renderLevelEvent(ev.detail ?? "")));
  if (talks) return dispatch(send({ kind: "voiceEvent", ev }));
  // Only the question this window waits on is answered here; until the daemon has named it, its events wait.
  if (s.view.state !== "asking") return;
  if (ev.id && s.ask.pending) return void dispatch(h.askEarly(ev));
  if (ev.id && ev.id !== s.ask.id) return;
  dispatch(send({ kind: "daemonEvent", ev }));
};

/** Puts one event through the reducer in ../state.ts and does what it asks for. */
export const send = (event: Event): Run => (dispatch, get) => {
  const before = get().view;
  const { view, effect } = step(before, event);
  if (view !== before) dispatch(h.viewed(view));
  if (view.voice && !before.voice) {
    // Talking takes the line; half a typed question comes back with the keyboard after it.
    const resume = get().keys && view.input.trim() !== "";
    dispatch(close());
    if (resume) dispatch(h.resumes());
  }
  if (before.voice && !view.voice && (get().resume || view.hint)) dispatch(open(get().resume));
  if (effect?.kind === "close") dispatch(close());
  if (effect?.kind === "openNotice") dispatch(showIn(effect.place, effect.id));
  if (effect?.kind === "noticeAct") void tellOf(effect.notice, effect.act).then((r) => r?.ok || dispatch(h.troubled({ says: "June could not do that." })));
  if (effect?.kind === "ask") void dispatch(askDaemon(effect.question, effect.conversation));
  if (effect?.kind === "startJob") void dispatch(startJob(effect.goal));
  if (effect?.kind === "answerJob") void daemon.jobAnswer(effect.id, effect.text);
};

/* Asking June. */

/** What is on the owner's screen now, to go with a question; "" when June may not say or could not read it. */
async function onScreen(): Promise<string> {
  const now = await daemon.context();
  return now ? [[now.app, now.title].filter(Boolean).join(" · "), now.text].filter(Boolean).join("\n") : "";
}

/** Asks June, with what stands in front as what the words are about. A card that is up comes back after the answer. A question asked while June answers another waits for it. Input: the words, whether they open a new conversation, and whether they had waited. */
export const askJune = (text: string, fresh = false, follows = false): Run => (dispatch, get) => {
  const s = get();
  // What a job of June's has asked is answered at once.
  if (s.view.state === "asking" && !follows && !lastTurn(s)?.job?.question) {
    dispatch(h.queued({ text, fresh }));
    return dispatch(send({ kind: "type", value: "" }));
  }
  dispatch(h.asks({ said: s.talking ? undefined : boxSaid(selectCard(s) ?? boxModel({ needs: [] })), follows }));
  if (s.view.notice) {
    dispatch(h.waits({ notice: s.view.notice, first: true }));
    dispatch(send({ kind: "noticeGone" }));
  }
  dispatch(send({ kind: "type", value: text }));
  dispatch(send({ kind: "enter", fresh }));
  if (follows) dispatch(send({ kind: "type", value: s.view.input }));
};
/** Asks the question that has waited longest. */
export const askNext = (): Run => (dispatch, get) => {
  const [first] = get().next;
  if (!first) return;
  dispatch(h.unqueued());
  dispatch(askJune(first.text, first.fresh, true));
};

const askDaemon = (q: string, conversation?: string): Run<Promise<void>> => async (dispatch, get) => {
  if (!get().up) return dispatch(offline("June is not running."));
  const { said } = get();
  dispatch(h.askSent());
  // Only the newest question may name itself, so a late reply to an older one changes nothing.
  const { n } = get().ask;
  try {
    const [screen] = await Promise.all([onScreen(), connecting]);
    const r = await daemon.ask(q, screen, conversation, said.text, said.item, said.question);
    if (get().ask.n !== n) return;
    const { early } = get().ask;
    dispatch(h.askNamed(r.id));
    early.filter((ev) => ev.id === r.id).forEach((ev) => dispatch(onEvent(ev)));
    if (r.conversationId) dispatch(send({ kind: "asked", conversationId: r.conversationId }));
  } catch {
    if (get().ask.n !== n) return;
    dispatch(h.askNamed(undefined));
    dispatch(offline("June did not take the question."));
  }
};

/** Starts a job on the computer for a goal typed after "do:". */
const startJob = (goal: string): Run<Promise<void>> => async (dispatch) => {
  // A question still under way must not write on the job's turn.
  dispatch(h.askSent());
  dispatch(h.askNamed(undefined));
  dispatch(h.actNamed(undefined));
  const id = await daemon.actStart(goal);
  if (!id) return dispatch(offline("June would not start that job."));
  dispatch(h.actNamed(id));
  dispatch(send({ kind: "jobStarted", id }));
};

/** Says what could not be done, on an open bar so it is seen. */
const tell = (says: string): Run => (dispatch, get) => {
  dispatch(h.troubled({ says }));
  if (!get().open) dispatch(open(false));
};
/** Says a sentence as the failed answer of the question that waits, or as trouble when none does. */
const offline = (says: string): Run => (dispatch, get) => dispatch(get().view.state === "asking" ? send({ kind: "daemonEvent", ev: { id: "", type: "error", text: says, evidence: [] } }) : tell(says));

/** The conversation is done with: what waits comes back. */
export const doneTalking = (): Run => (dispatch) => {
  dispatch(h.talked());
  dispatch(catchUp());
};

/* The line: who gets the words. */

/** What a person or a job is called on the line. */
const called = (need: Need) => need.title || need.line;
/** Enter. Words go to June unless "Answer in words" named somebody else, and then only while that still waits. */
export const submit = (fresh = false): Run => (dispatch, get) => {
  const s = get();
  const text = s.view.input.trim();
  if (!text) return;
  // With June not running the words stay on the line while she is looked for again.
  if (s.up === false) return void dispatch(connect());
  const { to } = s;
  if (fresh || !to) return dispatch(askJune(text, fresh));
  // The words stay on the line for whom they were typed.
  if ("need" in to && !selectNeeds(s).some((n) => n.id === to.need.id)) return void dispatch(h.troubled({ says: `${to.name} is not waiting for this any more, so nothing was sent.` }));
  dispatch(send({ kind: "type", value: "" }));
  if ("need" in to) return dispatch(holdSend(to.need, text, "words", true));
  dispatch(h.aimed(undefined));
  void stepTell(to.step.item, to.step.ready, text, posted).then((says) => {
    dispatch(h.stepped());
    if (says) dispatch(notSent(says, text));
    void dispatch(sync());
  });
};
export const type = (value: string): Run => (dispatch, get) => {
  if (!get().keys) dispatch(h.keyed());
  if (get().view.hint) dispatch(send({ kind: "hint", text: "" }));
  dispatch(send({ kind: "type", value }));
};
/** Escape: words on the line go first, then the line is June's again, then the notice is closed, then the bar. */
export const escape = (): Run => (dispatch, get) => {
  const { to, view, front, calling } = get();
  if (view.voice || calling) return void dispatch(stopVoice());
  if (view.input) return dispatch(type(""));
  if (to) return void dispatch(h.aimed(undefined));
  if (view.notice && front === NOTICE && !get().talking) dispatch(dropNotice(view.notice));
  dispatch(close());
};
/** Puts the next waiting thing in front, around to the first. */
export const next = (): Run => (dispatch, get) => {
  const s = get();
  const queue = selectQueue(s);
  const at = queue.indexOf(selectFront(s) ?? "");
  // Notices held back come after the last thing on the list.
  if (at === queue.length - 1 && s.waiting.length) {
    if (s.view.notice) dispatch(h.waits({ notice: s.view.notice }));
    return dispatch(bring(s.waiting[0]));
  }
  dispatch(h.fronted(queue[(at + 1) % queue.length]));
};

/* What goes to a person or a job. */

/** Holds something for HOLD_MS on the line, where it can be taken back; one press sends once. One already held is not held any longer. */
const holdSend = (need: Need, text: string, by: Sending["by"], typed = false): Run => (dispatch, get) => {
  if (get().out.includes(need.id)) return;
  dispatch(letGo());
  if (get().sending) void dispatch(sendNow());
  const at = Date.now();
  const says = by === "approve" ? approving(need.review!) : by === "allow" ? `Allowing it for ${called(need)}` : sentTo(need, text, "Sending");
  dispatch(h.holding({ need, text, by, typed, says, at }));
  dispatch(close());
  // The page may go away meanwhile, and then nothing is sent.
  setTimeout(() => get().sending?.at === at && get().sending?.need.id === need.id && !get().sending?.grasped && void dispatch(sendNow()), HOLD_MS);
};

/** Takes it back: nothing went, and the bar shows it again as it was. */
export const undo = (): Run => (dispatch, get) => {
  const { sending, view } = get();
  if (!sending) return;
  dispatch(h.undone());
  if (sending.by === "draft") dispatch(h.drafted({ id: sending.need.id, text: sending.text }));
  if (sending.typed && view.input) dispatch(notSent(`Not sent to ${called(sending.need)}.`, sending.text, sending));
  else if (sending.typed) {
    dispatch(h.aimed({ name: called(sending.need), need: sending.need }));
    dispatch(send({ kind: "type", value: sending.text }));
  }
  dispatch(h.fronted(sending.need.id));
  dispatch(open(true));
};

/** A press on Undo is over, wherever it ended, and nothing of what it was on goes. */
export const letGo = (): Run => (dispatch, get) => void (get().sending?.grasped && dispatch(undo()));

/** Gives it to the daemon. Output: whether it went, the sentence to say, and whether it may be tried again as it was. */
async function deliver({ need, text, by }: Sending): Promise<{ done: boolean; says: string; back?: boolean; refused?: boolean }> {
  if (by === "approve") return approve(need.review!, posted);
  if (by === "allow") return allow(need, posted);
  if (by === "draft") return (await daemon.draftPress(need.id, "send", text)) !== undefined ? { done: true, says: "" } : { done: false, says: "Could not send it. It may have changed." };
  if (need.source === "session") return say(need, text, posted);
  return (await daemon.jobAnswer(barwork.jobOf(need), text, need.question)) ? { done: true, says: "" } : { done: false, says: `Could not send to ${called(need)}.`, back: true };
}

const sendNow = (): Run<Promise<void>> => async (dispatch, get) => {
  const { sending } = get();
  if (!sending) return;
  const { need } = sending;
  dispatch(h.leaves());
  const r = await deliver(sending);
  dispatch(h.arrived(need.id));
  if (r.refused) dispatch(h.refused(need));
  if (r.done) dispatch(h.settled({ id: need.id, told: r.says || sentTo(need, sending.text) }));
  await dispatch(sync());
  dispatch(h.came(need.id));
  if (r.done) return;
  // An answer to a question that is no longer asked is not offered again.
  const asked = selectNeeds(get()).find((n) => n.id === need.id);
  const stale = need.source === "job" && sending.by === "words" && asked?.question !== need.question;
  dispatch(notSent(stale ? `${called(need)} is not asking that any more, so nothing was sent.` : r.says, sending.text, r.back && !stale ? sending : undefined));
};

/** Says why something did not go, and keeps its words. */
const notSent = (says: string, text: string, again?: Sending): Run => (dispatch) => void dispatch(text ? h.unsentCame({ id: nanoid(), says, text, again }) : h.troubled({ says, again }));

/** Sends what did not go once more, with the same words under the same question. */
export const again = ({ again: sending, id }: Partial<Unsent>): Run => (dispatch, get) => {
  if (!sending || get().out.includes(sending.need.id)) return;
  if (id) dispatch(h.putAway(id));
  dispatch(holdSend(sending.need, sending.text, sending.by, sending.typed));
};

/* The buttons of a card. Each is given what was on the screen, so an answer goes with the question the owner saw. */

export const pressNeed = (need: Need, key: string, reply: string | undefined, draft: string): Run => (dispatch) => {
  dispatch(h.troubled(undefined));
  if (reply !== undefined) return dispatch(holdSend(need, reply, "words"));
  if (key === "") return dispatch(notNow(need));
  if (key === "approve" || key === "allow") return dispatch(holdSend(need, "", key));
  if (key === "send") return void dispatch(sendDraft(need, draft));
  if (key === "copy") return void dispatch(copy(need.id, draft));
  if (key === "open") return void dispatch(openSession(need));
  if (key === "link") void daemon.post("/open", { url: need.review?.url ?? need.pr ?? "" });
};
/** "Not now": off the list at once, and the daemon keeps it off for every window. */
const notNow = (need: Need): Run => (dispatch) => {
  dispatch(h.settled({ id: need.id }));
  void daemon.post(`/work/${encodeURIComponent(need.id)}/mark`, { mark: "hidden" }).then(() => dispatch(sync()));
};
/** Sends a prepared reply. Send takes the stored reply only, so a changed one is stored first, and one the daemon stored differently is shown and waits for another press. */
const sendDraft = (need: Need, text: string): Run<Promise<void>> => async (dispatch) => {
  const stored = text === need.draft ? text : await daemon.draftPress(need.id, "reply", text);
  if (stored === text) return dispatch(holdSend(need, text, "draft"));
  await dispatch(sync());
  if (stored !== undefined) dispatch(h.drafted({ id: need.id, text: stored }));
  dispatch(h.troubled({ says: stored === undefined ? "Could not send it. It may have changed." : "It goes out on one line. Read it once more, then press Send." }));
};
const copy = (id: string, text: string): Run<Promise<void>> => async (dispatch) => {
  const took = text.trim() !== "" && (await navigator.clipboard.writeText(text.trim()).then(() => true, () => false));
  dispatch(took ? h.copied(id) : h.troubled({ says: "Could not copy it." }));
};
/** Brings a session to the front, with the way back on the line. */
const openSession = (need: Need): Run<Promise<void>> => async (dispatch) => {
  const known = await desk.remember();
  const r = await daemon.post(`/work/${encodeURIComponent(need.id)}/open`);
  if (!r?.ok) return void dispatch(h.troubled({ says: r?.status === 409 ? `It is open in a terminal in ${need.dir.split("/").pop()}, and June could not bring that window forward.` : "Could not open it." }));
  dispatch(notNow(need));
  dispatch(h.backOffered(known));
};
export const goBack = (): Run => (dispatch) => {
  dispatch(h.backOffered(false));
  desk.back();
};
export const answerInWords = (to: To): Run => (dispatch) => {
  dispatch(h.troubled(undefined));
  dispatch(h.aimed(to));
  void dispatch(takeKeys());
};
/** Whom the field would answer for the card in front, or undefined when it takes no words. */
export function answersTo(card: Box | undefined): To | undefined {
  if (card?.answers && card.question?.need) return { name: called(card.question.need), need: card.question.need };
  const stage = card?.step?.stage;
  return card?.step && stageLacks(stage) ? { name: "June", step: { item: card.step.item, ready: stage.ready } } : undefined;
}
export const pressStep = (act: string, item: string, stage: Stage): Run<Promise<void>> => async (dispatch) => {
  dispatch(h.troubled(undefined));
  const going = boxStep(act, item, stage);
  // A press shows at once.
  dispatch(h.stepped());
  const ok = await going;
  dispatch(h.stepped());
  if (!ok) return void dispatch(h.troubled({ says: act === "copy" ? "Could not copy it." : "June could not do that." }));
  if (act === "copy") return void dispatch(h.copied(item));
  await dispatch(sync());
};
export const stopCall = (): Run<Promise<void>> => async (dispatch) => {
  if (!(await daemon.meetingStop())) dispatch(h.troubled({ says: "Could not stop the recording." }));
};
export const stopJob = (id: string): Run => () => void daemon.jobStop(id);
export const pauseJob = (id: string, pause: boolean): Run => () => void daemon.actPauseResume(id, pause);

/* Notices: June speaking first. */

const msLeft = (n: Notice) => (n.expires ? Math.max(0, Date.parse(n.expires) - Date.now()) : Infinity);
const tellOf = (n: Notice, act: string) => daemon.post(`/notices/${encodeURIComponent(n.kind)}/${encodeURIComponent(n.id || "-")}/action`, { title: n.title, body: n.body, action: act });

/** One that asks for an answer in time is shown at once and nothing takes its place; another waits while the owner is at the bar. */
const noticed = (n: Notice): Run => (dispatch, get) => {
  const s = get();
  const up = s.view.notice;
  if (n.action) {
    dispatch(h.unwaited([nameOf(n)]));
    return dispatch(send({ kind: "notice", notice: n }));
  }
  if (up?.expires || (busy(s) && !n.expires)) return void dispatch(h.waits({ notice: n }));
  if (n.expires && up && !up.action) dispatch(h.waits({ notice: up, first: true }));
  dispatch(bring(n));
};
const bring = (n: Notice): Run => (dispatch) => {
  dispatch(send({ kind: "notice", notice: n }));
  dispatch(h.unwaited([nameOf(n)]));
  dispatch(h.fronted(NOTICE));
};
/** Shows the next notice that waited, a question in time first. */
const catchUp = (): Run => (dispatch, get) => {
  const { waiting, view } = get();
  if (view.notice) return;
  const left = waiting.filter((n) => msLeft(n) > 0);
  const n = left.find((x) => x.expires) ?? left[0];
  if (n) dispatch(bring(n));
  if (left.length < waiting.length) dispatch(h.unwaited(waiting.filter((x) => msLeft(x) === 0).map(nameOf)));
};
const dropNotice = (n: Notice): Run => (dispatch) => {
  closeNotice(n);
  dispatch(send({ kind: "noticeGone" }));
  dispatch(h.fronted(undefined));
};
export const pressNotice = (n: Notice, act: string): Run => (dispatch) => {
  dispatch(h.troubled(undefined));
  if (act === "dismiss") {
    void tellOf(n, "dismissed");
    dispatch(dropNotice(n));
    return dispatch(catchUp());
  }
  if (act !== "open" && act !== "default") return dispatch(send({ kind: "noticeAct", act }));
  void tellOf(n, act === "open" && n.kind === "card" ? act : "opened");
  closeNotice(n);
  dispatch(send({ kind: "noticeAct", act }));
};
/** The main window closed a notice, so it goes here too. */
export const closedElsewhere = (closed: (n: Notice) => boolean): Run => (dispatch, get) => {
  const { waiting, view } = get();
  dispatch(h.unwaited(waiting.filter(closed).map(nameOf)));
  if (view.notice && closed(view.notice)) dispatch(send({ kind: "noticeGone" }));
};

/* Talking and dictating. */

/** Says why a press to talk or to dictate did nothing, and looks for June again. */
const unheard = (): Run => (dispatch) => {
  dispatch(tell("June is not running, so she cannot hear you."));
  void dispatch(connect());
};
/** Starts a live voice session, or ends the one that runs. */
export const toggleVoice = (): Run<Promise<void>> => async (dispatch, get) => {
  if (get().view.voice || get().calling) return dispatch(stopVoice());
  if (!get().up) return dispatch(unheard());
  const at = Date.now();
  dispatch(h.calls(at));
  try {
    const id = await daemon.voiceStart();
    if (get().calling !== at) return;
    if (!id) return dispatch(unheard());
    dispatch(send({ kind: "voiceOn", id }));
    // What the session said before its id came is read once.
    await dispatch(syncVoice());
  } catch (e) {
    // Stopping it before it had begun is also told as an error.
    if (get().calling !== at) return;
    dispatch(tell(e instanceof Error ? e.message : String(e)));
  } finally {
    if (get().calling === at) dispatch(h.calls(0));
  }
};
/** A June that cannot be reached is not listening either. */
export const stopVoice = (): Run<Promise<void>> => async (dispatch) => {
  dispatch(h.calls(0));
  await daemon.voiceStop().catch(() => {});
  dispatch(send({ kind: "voiceOff" }));
};

/** The open dictation's start, which a stop waits for, and which tells one dictation from the next. */
let starting: Promise<string> | undefined;
const VOICE_TYPING: Record<string, string> = {
  not_installed: "Voice typing isn't set up. Add it in June's Settings, under Local features.",
  failed: "Voice typing's set-up didn't finish. Try it again in June's Settings, under Local features.",
  queued: "Voice typing is still downloading. Try again once it's done.",
  installing: "Voice typing is still downloading. Try again once it's done.",
};

/** Opens the microphone for typed words, once the daemon has said that voice typing is there at all. */
export const dictate = (): Run => (dispatch, get) => {
  if (get().view.voice || starting) return;
  if (!get().up) return dispatch(unheard());
  dispatch(send({ kind: "dictating" }));
  const mine = (starting = daemon.voiceTypingState().then((state) => {
    if (state === "not_installed") throw new daemon.DictationRefused(VOICE_TYPING.not_installed);
    return daemon.startDictation();
  }));
  mine.then((id) => dispatch(h.dictateNamed(id)), (e) => dispatch(dictated(mine, undefined, e)));
};
export const endDictation = (): Run<Promise<void>> => async (dispatch, get) => {
  const mine = starting;
  if (!mine || get().dictateStopping) return;
  dispatch(h.dictateStops(true));
  try {
    dispatch(dictated(mine, await daemon.stopDictation(await mine)));
  } catch (e) {
    dispatch(dictated(mine, undefined, e));
  } finally {
    dispatch(h.dictateStops(false));
  }
};
/** Puts the words on the line, once, whichever way they came. Input: the dictation, its words, and without any why it failed. */
const dictated = (of: Promise<string> | undefined, text?: string, problem?: unknown): Run<Promise<void>> => async (dispatch, get) => {
  if (!of || starting !== of) return;
  starting = undefined;
  dispatch(h.dictateNamed(undefined));
  const why = text !== undefined ? "" : problem instanceof daemon.DictationRefused && problem.message ? problem.message : (VOICE_TYPING[await daemon.voiceTypingState()] ?? "");
  dispatch(send(text !== undefined ? { kind: "dictated", text } : { kind: "dictationFailed", text: why }));
  if (!get().open) dispatch(open(false));
  const { hint } = get().view;
  if (hint) setTimeout(() => get().view.hint === hint && dispatch(send({ kind: "hint", text: "" })), HINT_MS);
};

/* What follows by itself, after a time or when something else changes. */

export function createHover() {
  const auto = createListenerMiddleware<Hover>();
  type Api = Parameters<Parameters<typeof auto.startListening>[0]["effect"]>[1];
  /** Runs `then` once `what` has changed and then stayed as it is for the time `ms` gives; undefined for never. */
  const after = (what: (s: Hover) => unknown, ms: (s: Hover) => number | undefined, then: () => UnknownAction | Run) =>
    auto.startListening({
      predicate: (_a, now, was) => what(now) !== what(was),
      effect: async (_a, api: Api) => {
        api.cancelActiveListeners();
        const wait = ms(api.getState());
        if (wait === undefined || wait === Infinity) return;
        await api.delay(wait);
        api.dispatch(then() as UnknownAction);
      },
    });
  after((s) => s.told, (s) => (s.told ? TOLD_MS : undefined), h.toldShown);
  after((s) => s.ended, (s) => (s.ended ? TOLD_MS : undefined), h.endedShown);
  after((s) => s.back, (s) => (s.back ? BACK_MS : undefined), () => h.backOffered(false));
  after((s) => s.copied, (s) => (s.copied ? TOLD_MS : undefined), () => h.copied(undefined));
  after((s) => s.call?.startedAt, (s) => (s.call ? ANNOUNCE_MS : undefined), h.announced);
  after((s) => s.view.voiceLine, (s) => (s.view.voiceLine === "reconnecting" ? LINE_KEEPS_MS : undefined), () => send({ kind: "voiceLineLate" }));
  // A question's card lives as long as its answer window, whatever the pointer does. Any other goes by itself, but not under the pointer and not during a call.
  after((s) => [s.view.notice && nameOf(s.view.notice), s.view.notice?.action, s.over, !!s.call].join(), ({ view: { notice }, over, call }) => (!notice || call ? undefined : notice.expires ? msLeft(notice) : over ? undefined : NOTICE_MS), () => send({ kind: "noticeGone" }));

  auto.startListening({
    matcher: isAnyOf(h.entered, h.left, h.closed),
    effect: async (action, api: Api) => {
      const get = api.getState;
      if (get().leftPressing) return;
      api.cancelActiveListeners();
      if (h.entered.match(action) && !get().open) {
        await api.delay(PEEK_MS);
        api.dispatch(h.peeked());
        await api.delay(HOVER_OPEN_MS - PEEK_MS);
        // At rest the bar takes a press or the hotkey; the pointer alone opens it only on something that waits.
        if (OPENS.includes(selectLine(get()).id) && !get().open) api.dispatch(open(false));
      }
      if (h.left.match(action) && get().open) {
        await api.delay(HOVER_CLOSE_MS);
        if (!get().held && !mine(get())) api.dispatch(close());
      }
    },
  });
  auto.startListening({ predicate: (_a, now, was) => now.sending !== was.sending || now.going !== was.going || now.unsent !== was.unsent, effect: (_a, api: Api) => keepUnsent(api.getState()) });
  auto.startListening({ predicate: (_a, now, was) => was.view.state === "asking" && now.view.state !== "asking", effect: (_a, api: Api) => void api.dispatch(askNext()) });
  // What is in front stays in front, so nothing takes the place of what the owner is reading.
  auto.startListening({ predicate: (_a, s) => s.open && s.front !== selectFront(s), effect: (_a, api: Api) => void api.dispatch(h.fronted(selectFront(api.getState()))) });
  // News that waited shows once the owner is done here.
  auto.startListening({ predicate: (_a, s) => s.waiting.length > 0 && !s.view.notice && !busy(s), effect: (_a, api: Api) => void api.dispatch(catchUp()) });
  // June leaves the screen for the rest of a call.
  auto.startListening({ predicate: (_a, now, was) => selectAway(now) && !selectAway(was), effect: (_a, api: Api) => void api.dispatch(close()) });
  // A daemon that dies says nothing of a call it was recording.
  auto.startListening({ predicate: (_a, now, was) => now.up === false && was.up !== false && !!now.call, effect: (_a, api: Api) => void api.dispatch(h.called(undefined)) });

  return configureStore({ reducer: slice.reducer, middleware: (all) => all().prepend(auto.middleware) });
}

export type HoverStore = ReturnType<typeof createHover>;
