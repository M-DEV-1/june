/** The bar and June: opening and closing it, whether the daemon is there, and asking her something. */

import { OPEN_AT_KEY } from "../app/state";
import * as barwork from "../barwork";
import { boxModel, boxSaid, boxShowsToRead } from "../box";
import * as daemon from "../daemon";
import { markPageSeen, pageSeen } from "../shared/seen";
import type { DaemonEvent, Notice } from "../shared/wire";
import { step, type Event } from "../state";
import { blurred } from "./events";
import { selectCard, selectNeeds } from "./shown";
import { h, lastTurn, type Run } from "./store";

/* What the desktop shell does for the page. wireWindow fills it in; in a plain browser nothing happens. */
export const desk = {
  raise: async (): Promise<void> => {},
  release: (): void => {},
  remember: async (): Promise<boolean> => false,
  back: (): void => {},
  chime: (): void => {},
  /** Whether the pointer really is on the bar, which the page can be told wrongly. Undefined where that cannot be told. */
  over: async (): Promise<boolean | undefined> => undefined,
  /** Whether the pill may grow by itself now: the owner is there, their hands are still, and neither the pointer nor a full-screen window is in the way. Undefined where that cannot be told. */
  clear: async (): Promise<boolean | undefined> => true,
  /** Whether June should not raise an item by herself: the owner has it in front of them, or paused her, or no answer came in time to tell. */
  hush: async (item: string): Promise<boolean> => {
    const owner = await daemon.presence(item);
    return !owner || owner.hush === true;
  },
  /** The page's own read of the daemon's stream, which the shell takes over. */
  events: (run: (ev: DaemonEvent) => void): void => void daemon.events(run),
  token: async (): Promise<string | undefined> => undefined,
};

/* Opening and closing. */

/** How soon after it was asked for the keyboard the desktop has given it, in milliseconds. */
const GIVEN_MS = 1000;

export const open = (keys: boolean, summoned = false): Run => (dispatch, get) => {
  dispatch(h.opened(summoned));
  if (keys) void dispatch(takeKeys());
  if (selectCard(get()) && boxShowsToRead(selectCard(get())!)) dispatch(markSeen());
};
/** Takes the keyboard for the line. A bar that was closed while the window came up gives it back. */
export const takeKeys = (): Run<Promise<void>> => async (dispatch, get) => {
  if (get().keys) return;
  dispatch(h.keyed());
  const heard = new AbortController();
  // One that comes after the bar has closed is given back.
  const given = new Promise<boolean>((done) => window.addEventListener("focus", () => (get().open || desk.release(), done(true)), { once: true, signal: heard.signal }));
  await desk.raise();
  if (!get().keys) return desk.release();
  if (document.hasFocus()) return heard.abort();
  // A desktop that does not give the keyboard does not take it away either.
  if (!(await Promise.race([given, new Promise((done) => setTimeout(() => done(false), GIVEN_MS))])) && get().keys) dispatch(blurred());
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
export const setUpTalking = (): Run => showIn("settings", "voice");
export const continueInJune = (): Run => (dispatch, get) => {
  const id = get().view.conversationId;
  dispatch(h.talked());
  dispatch(showIn("chats", id));
};

/* The daemon: whether it runs, and what it says. */

/** The last read of the token and the daemon's state, which a question waits for. */
let connecting: Promise<void> | undefined;

/** Reads the token again, since it changes on every daemon restart, and asks whether the daemon is there. */
export const connect = (): Run<Promise<void>> => (dispatch) =>
  (connecting = (async () => {
    daemon.setToken(await desk.token());
    dispatch(h.probed({ ok: await daemon.probe(), at: Date.now() }));
  })());

/** The read of the work list under way, whether another has been asked for since, and whether the running jobs are still to be read from it. */
let reading: Promise<void> | undefined;
let wanted = false;
let jobsToo = false;
/** Reads the work list and June's page about it, one read at a time. What changes during a read asks for one more after it, so the last one shown is never older than the last change. Input: whether the running jobs are read from it too, for a bar that has only just started listening. Output: done once the last read is on the bar. */
export const sync = (jobs = false): Run<Promise<void>> => (dispatch, get) => {
  wanted = true;
  jobsToo ||= jobs;
  return (reading ??= (async () => {
    while (wanted) {
      wanted = false;
      const list = await daemon.workList();
      if (!list) continue;
      // A reply the owner has changed is not taken from under them.
      const s = get();
      const edited = s.open ? selectNeeds(s).find((n) => n.id === s.front && n.draft !== undefined && (s.drafts[n.id] ?? n.draft) !== n.draft) : undefined;
      dispatch(h.listed({ items: list.items, page: list.page ?? null, jobs: jobsToo ? barwork.jobsOn(list.items) : undefined, kept: edited }));
      jobsToo = false;
    }
  })().finally(() => (reading = undefined)));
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
  // A talk during a call leaves June on the screen, where the call and its stop are.
  if (before.voice && !view.voice && get().call) dispatch(h.summoned());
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
    early.filter((ev) => ev.id === r.id).forEach((ev) => dispatch(send({ kind: "daemonEvent", ev })));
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
export const tell = (says: string): Run => (dispatch, get) => {
  dispatch(h.troubled({ says }));
  if (!get().open) dispatch(open(false));
};
/** Says a sentence as the failed answer of the question that waits, or as trouble when none does. */
const offline = (says: string): Run => (dispatch, get) => dispatch(get().view.state === "asking" ? send({ kind: "daemonEvent", ev: { id: "", type: "error", text: says, evidence: [] } }) : tell(says));

/** Tells the daemon what was pressed on a notice. */
export const tellOf = (n: Notice, act: string) => daemon.post(`/notices/${encodeURIComponent(n.kind)}/${encodeURIComponent(n.id || "-")}/action`, { title: n.title, body: n.body, action: act });
