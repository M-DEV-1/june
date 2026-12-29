/** Talking with June, and dictating onto the line. */

import * as daemon from "../daemon";
import type { DaemonEvent } from "../shared/wire";
import type { LevelDetail } from "../waveform";
import { close, connect, open, send, tell } from "./june";
import { h, type Run } from "./store";

/** How long the field shows why a dictation gave nothing. */
const HINT_MS = 6000;

/** The newest reading of the talk or the dictation. There are 20 a second, which go past the store straight to the dots. */
export const sound = { now: { mic: 0, speaker: 0 }, tell: (l: LevelDetail) => void (sound.now = l) };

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
/** Takes the talk off the bar with the press, then asks the daemon what it still runs, so a microphone it kept open is shown again. */
export const stopVoice = (): Run<Promise<void>> => async (dispatch, get) => {
  const { calling, view, keys, call } = get();
  dispatch(h.calls(0));
  // Stopped before the session began, the bar folds as it does for one that ran, unless half a question is on the line.
  if (calling && !view.voice && !(keys && view.input.trim())) dispatch(close());
  dispatch(send({ kind: "voiceOff" }));
  // June stays on screen with the call and its stop. This comes after the close, which would forget it.
  if (call) dispatch(h.summoned());
  const stopped = await daemon.voiceStop().catch(() => false);
  // A talk begun meanwhile has the bar, and what became of this one says nothing of it.
  if (get().calling || get().view.voice) return;
  if (!(await dispatch(syncVoice())) && stopped === false) dispatch(unheard());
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
/** Its own silence ends a dictation, and the words come with the event. A failed one carries no words. */
export const dictationEnded = (ev: DaemonEvent): Run => (dispatch, get) => void (ev.id === get().dictateId && dispatch(dictated(starting, ev.failed ? undefined : (ev.text ?? ""))));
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

/** Joins the live session the daemon is running, or drops one that has ended while nothing was told here. Output: false when the daemon did not answer. */
export const syncVoice = (): Run<Promise<boolean>> => async (dispatch, get) => {
  const { calling, view } = get();
  const live = await daemon.voiceStatus();
  if (!live) return false;
  // An answer to a question asked before the talk here changed is out of date.
  if (get().calling !== calling || get().view.voice !== view.voice) return true;
  if (!live.active) {
    if (view.voice) dispatch(send({ kind: "voiceOff" }));
    return true;
  }
  if (live.id !== get().view.voice) dispatch(send({ kind: "voiceOn", id: live.id }));
  for (const type of ["state", "line", "mic"] as const) {
    const text = live[type];
    if (text) dispatch(send({ kind: "voiceEvent", ev: { id: live.id, type, text } }));
  }
  return true;
};
