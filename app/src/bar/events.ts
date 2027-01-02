/** What comes in from outside, the daemon's events, the window, the pointer and the keys, and what follows by itself. */

import { configureStore, createListenerMiddleware, isAnyOf, type UnknownAction } from "@reduxjs/toolkit";

import * as daemon from "../daemon";
import { nameOf } from "../shared/notice";
import type { DaemonEvent } from "../shared/wire";
import { LINE_KEEPS_MS, NOTICE_MS } from "../state";
import { renderLevelEvent } from "../waveform";
import { askNext, close, connect, desk, open, send, sync } from "./june";
import { bring, catchUp, dropNotice, msLeft, noticed } from "./notices";
import { letGo, type } from "./sending";
import { busy, frontOf, opensOnHover, quiet, selectAway, selectNames, selectNews, selectQueue, stays, stillAsks } from "./shown";
import { fold, h, keepUnsent, NOTICE, type Hover, type Run } from "./store";
import { dictationEnded, sound, stopVoice, syncVoice } from "./talking";

/** How long the way back is offered after "Open it". */
const BACK_MS = 10 * 60_000;
/** How long a sentence about what has just been done stays. */
const TOLD_MS = 4000;
/** How long June says she is recording before she leaves the screen for the rest of the call. */
const ANNOUNCE_MS = 4000;
/** How long a look at the screen may take before the owner's hands are checked again, in milliseconds. */
const HANDS_AGAIN_MS = 1000;
/** How long the pill stays grown while nobody touches it, how long after the pointer has been on it and left, the least time from one growing to the next, and how often at most it looks whether it may grow, in milliseconds. */
const GROWN_MS = 10000;
const GROWN_LEFT_MS = 4000;
const GROW_AGAIN_MS = 3 * 60_000;
const LOOK_MS = 2000;
/** How long the pointer rests on the bar before it opens on something that waits, and is away before it closes, in milliseconds. */
const HOVER_OPEN_MS = 300;
const HOVER_CLOSE_MS = 320;
/** How often the desktop is asked whether the pointer is still on a bar or a grown pill that only the pointer keeps, in milliseconds. */
const STILL_OVER_MS = 1000;
/** How soon after a press outside the bar another window has taken the keyboard if it takes it at all, in milliseconds. */
const TAKEN_MS = 200;

/* The daemon. */

/** Whether the daemon's stream is being read. */
let streaming = false;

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

/** How many reads of the running recording were begun, and the newest of them that was answered. */
let [callAsked, callAnswered] = [0, 0];
/** Reads the running recording. A daemon that is up and did not answer says nothing about the call, and neither does a read that a later one was answered before. */
export const syncCall = (): Run<Promise<void>> => async (dispatch, get) => {
  const read = ++callAsked;
  const live = await daemon.meetingLive();
  if (read < callAnswered) return;
  if (live !== undefined) callAnswered = read;
  if (live === undefined && get().up && get().call) return;
  dispatch(h.called(live ? { name: live.window, startedAt: Date.parse(live.started_at) } : undefined));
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
      return dispatch(dictationEnded(ev));
    case "act":
      return void (s.actId && ev.id === s.actId && dispatch(send({ kind: "daemonEvent", ev })));
  }
  const talks = !!s.view.voice && ev.id === s.view.voice;
  // The levels of a recorded call have an id of their own (see StreamMeetingLevels in internal/ipc).
  if (ev.type === "level") return void ((talks || (ev.id === "meeting" ? !s.view.voice && s.call : s.view.dictating)) && sound.tell(renderLevelEvent(ev.detail ?? "")));
  if (talks) return dispatch(send({ kind: "voiceEvent", ev }));
  // Only the question this window waits on is answered here; until the daemon has named it, its events wait.
  if (s.view.state !== "asking") return;
  if (ev.id && s.ask.pending) return void dispatch(h.askEarly(ev));
  if (ev.id && ev.id !== s.ask.id) return;
  dispatch(send({ kind: "daemonEvent", ev }));
};

/* The window, the pointer and the keys. */

/** The window lost the keyboard to another one. */
export const blurred = (): Run => (dispatch, get) => {
  dispatch(released(false));
  dispatch(h.keysLost());
  if (!get().over && !stays(get())) dispatch(close());
};
/** The mouse went down outside the bar. Where that gave the keyboard to nobody, as on the bare desktop, the bar gives it back and has lost it like to any window. */
export const pressedOutside = (): Run => (dispatch, get) =>
  void setTimeout(() => {
    if (!get().held) return;
    desk.release();
    dispatch(blurred());
  }, TAKEN_MS);
/** The mouse button came up, or the press ended without saying so. Input: whether the pointer is over the bar then. */
export const released = (inside: boolean): Run => (dispatch, get) => {
  dispatch(letGo());
  const { pressing, leftPressing } = get();
  if (!pressing) return;
  dispatch(h.released());
  if (leftPressing && !inside) dispatch(h.left());
};

/** Escape: words on the line go first, then the line is June's again, then the notice is closed, then the bar. */
export const escape = (): Run => (dispatch, get) => {
  const { to, view, front, calling, grown } = get();
  if (view.voice || calling) return void dispatch(stopVoice());
  if (grown) return void dispatch(h.grew(undefined));
  if (view.input) return dispatch(type(""));
  if (to) return void dispatch(h.aimed(undefined));
  if (view.notice && front === NOTICE && !get().talking) dispatch(dropNotice(view.notice));
  dispatch(close());
};
/** Puts the next waiting thing in front, around to the first. */
export const next = (): Run => (dispatch, get) => {
  const s = get();
  const queue = selectQueue(s);
  const at = queue.indexOf(s.front ?? "");
  // Notices held back come after the last thing on the list.
  if (at === queue.length - 1 && s.waiting.length) {
    if (s.view.notice) dispatch(h.waits({ notice: s.view.notice }));
    return dispatch(bring(s.waiting[0]));
  }
  dispatch(h.fronted(queue[(at + 1) % queue.length]));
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
  after((s) => s.grown && [s.grown.id, s.over, s.pressing].join(), (s) => (!s.grown || s.over || s.pressing ? undefined : s.grown.touched ? GROWN_LEFT_MS : GROWN_MS), () => h.grew(undefined));
  after((s) => s.back, (s) => (s.back ? BACK_MS : undefined), () => h.backOffered(false));
  after((s) => s.copied, (s) => (s.copied ? TOLD_MS : undefined), () => h.copied(undefined));
  after((s) => s.call?.startedAt, (s) => (s.call ? ANNOUNCE_MS : undefined), h.announced);
  after((s) => s.view.voiceLine, (s) => (s.view.voiceLine === "reconnecting" ? LINE_KEEPS_MS : undefined), () => send({ kind: "voiceLineLate" }));
  // A question's card lives as long as its answer window, whatever the pointer does. Any other goes by itself, but not under the pointer, not while the pill asks about it and not while the bar is off the screen.
  after((s) => [s.view.notice && nameOf(s.view.notice), s.view.notice?.action, s.over, selectAway(s), !!s.grown].join(), (s) => (!s.view.notice || selectAway(s) || (s.grown && !s.view.notice.expires) ? undefined : s.view.notice.expires ? msLeft(s.view.notice) : s.over ? undefined : NOTICE_MS), () => send({ kind: "noticeGone" }));

  auto.startListening({
    matcher: isAnyOf(h.entered, h.left, h.closed),
    effect: async (action, api: Api) => {
      const get = api.getState;
      if (get().leftPressing) return;
      api.cancelActiveListeners();
      if (h.entered.match(action)) {
        await api.delay(HOVER_OPEN_MS);
        // A pointer that only passed by may have left without the page being told.
        if ((await api.pause(desk.over().catch(() => undefined))) === false) return void api.dispatch(h.left());
        // At rest the bar takes a press or the hotkey; the pointer alone opens it only on something that waits.
        if (opensOnHover(get()) && !get().open) api.dispatch(open(false));
      }
      if (h.left.match(action) && get().open) {
        await api.delay(HOVER_CLOSE_MS);
        if (!get().held && !stays(get())) api.dispatch(close());
      }
    },
  });
  // The page is not always told that the pointer has left, so the desktop is asked while the pointer alone keeps the bar open or the pill grown, for as long as it can say. A change meanwhile makes the answer worthless.
  const byPointer = (s: Hover) => s.over && !s.held && (!!s.grown || (s.open && !stays(s)));
  auto.startListening({
    predicate: (_a, now, was) => byPointer(now) !== byPointer(was),
    effect: async (_a, api: Api) => {
      api.cancelActiveListeners();
      while (byPointer(api.getState())) {
        await api.delay(STILL_OVER_MS);
        const on = await api.pause(desk.over().catch(() => undefined));
        if (on === undefined) return;
        if (!on) api.dispatch(h.left());
      }
    },
  });
  // What was there before the bar listened is not news, and neither is what the owner has had open.
  auto.startListening({ predicate: (_a, s, was) => (h.listed.match(_a) && !s.met && !!s.page) || (s.open && (!was.open || selectNames(s) !== selectNames(was))), effect: (_a, api: Api) => void api.dispatch(h.metAll(selectNames(api.getState()))) });
  // Something new that can be settled from the pill makes it grow, once and by itself, as soon as nothing else has it and the owner's hands are still. What came with it, or soon after another, or where nobody can tell what the owner is doing, waits as the light in the thread.
  let [grew, looked] = [-Infinity, -Infinity];
  auto.startListening({
    predicate: (_a, now, was) => selectNews(now).length > 0 && quiet(now) && !now.grown && (selectNews(now) !== selectNews(was) || !quiet(was) || !!was.grown),
    effect: async (_a, api: Api) => {
      api.cancelActiveListeners();
      const news = () => (quiet(api.getState()) && !api.getState().grown ? selectNews(api.getState())[0] : undefined);
      while (news()) {
        let clear: boolean | undefined;
        if (Date.now() - grew >= GROW_AGAIN_MS) {
          await api.delay(Math.max(0, looked + LOOK_MS - Date.now()));
          if (!news()) return;
          looked = Date.now();
          clear = await api.pause(desk.clear());
        }
        const first = news();
        if (clear === false || !first) continue;
        if (clear && !first.notice) {
          const asked = Date.now();
          if (await api.pause(desk.hush(first.id))) {
            api.dispatch(h.metAll(selectNames(api.getState()).filter((_n, i) => selectQueue(api.getState())[i] === first.id)));
            continue;
          }
          // The owner can have gone on typing while the screen was read.
          if (Date.now() - asked > HANDS_AGAIN_MS && (await api.pause(desk.clear())) === false) continue;
        }
        if (!news()) return;
        if (clear) {
          grew = Date.now();
          api.dispatch(h.grew(first));
        }
        api.dispatch(h.metAll(selectNames(api.getState())));
      }
    },
  });
  // An opened bar connects again and reads what it shows.
  auto.startListening({ actionCreator: h.opened, effect: (_a, api: Api) => void api.dispatch(refresh()) });
  auto.startListening({ predicate: (_a, now, was) => now.sending !== was.sending || now.going !== was.going || now.unsent !== was.unsent, effect: (_a, api: Api) => keepUnsent(api.getState()) });
  auto.startListening({ predicate: (_a, now, was) => was.view.state === "asking" && now.view.state !== "asking", effect: (_a, api: Api) => void api.dispatch(askNext()) });
  // News that waited shows once the owner is done here.
  auto.startListening({ predicate: (_a, s) => s.waiting.length > 0 && !s.view.notice && !busy(s), effect: (_a, api: Api) => void api.dispatch(catchUp()) });
  // June leaves the screen for the rest of a call.
  auto.startListening({ predicate: (_a, now, was) => selectAway(now) && !selectAway(was), effect: (_a, api: Api) => void api.dispatch(close()) });
  // A daemon that dies says nothing of a call it was recording.
  auto.startListening({ predicate: (_a, now, was) => now.up === false && was.up !== false && !!now.call, effect: (_a, api: Api) => void api.dispatch(h.called(undefined)) });

  // What is in front stays there while it still waits, so nothing takes the place of what the owner is reading.
  const reducer: typeof fold = (was, action) => {
    let s = fold(was, action);
    if (s.grown && !stillAsks(s, s.grown)) s = { ...s, grown: undefined };
    const front = s.open ? frontOf(s) : undefined;
    return front === s.front ? s : { ...s, front };
  };
  return configureStore({ reducer, middleware: (all) => all().prepend(auto.middleware) });
}

export type HoverStore = ReturnType<typeof createHover>;
