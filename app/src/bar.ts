/** June's bar: the pill the hover window shows while nothing is open. main.ts says what is happening, and this file picks the state, draws its pixels and words, and says how big the pill is. */

import type { Ask, Job } from "./barwork";
import { esc } from "./markdown";
import { type Block, D, dots, fieldWidth, type PixelId, REST_STEP_S, REST_STEPS } from "./pixels";
import type { LevelDetail } from "./waveform";

/** What is true right now that the bar can show. */
export interface BarInput {
  notice: boolean;
  voice: "" | "listening" | "speaking" | "thinking";
  /** The running call recording, undefined when none is. */
  call?: { name: string; startedAt: number };
  /** June has the question and no answer yet. */
  thinking?: boolean;
  /** June has answered and the owner has not seen it. */
  answer?: boolean;
  /** A computer-use job is working on the screen. */
  acting?: boolean;
  /** Words from what is going on: the request, a step line or what is being said. */
  words?: string;
  done: boolean;
  /** A job has just failed. */
  failed?: boolean;
  /** The queued, running and just finished coding jobs. */
  jobs?: Job[];
  /** A reply's Send was pressed and can still be taken back. */
  sending?: boolean;
  /** Something has just gone out, and the words say what. */
  told?: boolean;
  /** "Open it" has just taken the owner elsewhere, and the pill offers the way back. */
  back?: boolean;
  /** The newest question the owner has not closed. */
  ask?: Ask;
  /** Something new is there to read: a text June made, a reply she prepared or a review she finished, since the owner last had the page in front of them. */
  ready?: boolean;
}

/** How long the resting line's one light takes to cross it, and the shortest and longest still pause before the next one, in milliseconds. A pass is drawn in REST_STEPS frames, one for each dot the light moves on, and the pause is drawn afresh each time, so the rhythm is never quite even. */
export const PASS_MS = REST_STEPS * REST_STEP_S * 1000;
export const PAUSE_MS = [16000, 25000];

/** Whether the hover has to leave the screen before June takes a picture of it. Input: whether the box is open, and all the text on the pill, its buttons and clock included. Output: true only when there is something a picture could read, which is the open box or a pill with words; a pill of dots alone stays. */
export const leavesPicture = (boxed: boolean, words: string): boolean => boxed || words.trim() !== "";

/** How much of June's reply fits on the two lines beside the wave. */
const WORDS_SHOWN = 80;
/** The moment of a state's movement a still bar shows: the resting line with no highlight on it. */
const STILL_S = 10;
/** How many jobs get a block of their own. */
const JOBS_SHOWN = 4;
/** A level eased toward its newest reading: quick to rise, slower to fall. */
export const ease = (from: number, to: number) => from + (to - from) * (to > from ? 0.85 : 0.26);

export interface BarState {
  id: string;
  when: (input: BarInput) => boolean;
  px: PixelId;
  /** Redraws a second. */
  fps: number;
  /** How long the dots move after the state begins, for states that can last all day. Without it they move for as long as the state does. */
  moves?: number;
  words?: (input: BarInput) => string;
}

const said = (i: BarInput) => i.words ?? "";

/** Every state of the bar, most important first: the bar shows the first one whose `when` holds. A live voice session comes before a notice. */
export const STATES: BarState[] = [
  { id: "send", when: (i) => i.sending === true, px: "count", fps: 20, words: said },
  { id: "told", when: (i) => i.told === true, px: "still", fps: 20, moves: 0, words: said },
  { id: "speak", when: (i) => i.voice === "speaking", px: "speak", fps: 24, words: (i) => latestWords(said(i)) },
  { id: "think", when: (i) => i.thinking === true || i.voice === "thinking", px: "think", fps: 24, words: said },
  { id: "listen", when: (i) => i.voice !== "", px: "listen", fps: 24, words: (i) => latestWords(said(i)) },
  { id: "notice", when: (i) => i.notice, px: "wait", fps: 20, moves: 8000, words: said },
  { id: "record", when: (i) => i.call !== undefined, px: "rec", fps: 20, words: ({ call }) => call?.name ?? "" },
  { id: "fail", when: (i) => i.failed === true, px: "fail", fps: 20, words: said },
  { id: "done", when: (i) => i.done, px: "done", fps: 20, words: said },
  { id: "ask", when: (i) => i.ask !== undefined, px: "wait", fps: 20, moves: 8000, words: (i) => i.words || (i.ask?.question ?? "") },
  { id: "answer", when: (i) => i.answer === true, px: "wait", fps: 20, moves: 8000, words: said },
  { id: "act", when: (i) => i.acting === true, px: "act", fps: 20, words: said },
  { id: "jobs", when: (i) => (i.jobs?.length ?? 0) > 0, px: "run", fps: 7, words: said },
  { id: "back", when: (i) => i.back === true, px: "still", fps: 20, moves: 0 },
  { id: "rest", when: () => true, px: "rest", fps: 1 / REST_STEP_S, moves: PASS_MS },
];

export const barState = (input: BarInput): BarState => STATES.find((s) => s.when(input)) as BarState;

/** One letter for each job's block. */
export const blocks = (jobs: Job[] = []): string =>
  jobs.slice(0, JOBS_SHOWN).map((j): Block => (j.state === "done" ? "d" : j.state === "stuck" ? "w" : j.state === "failed" ? "f" : "r")).join("");

/** The end of a reply, cut at a word, so the newest words are the ones on screen. */
export function latestWords(text: string): string {
  if (text.length <= WORDS_SHOWN) return text;
  const tail = text.slice(-WORDS_SHOWN);
  return `…${tail.slice(tail.indexOf(" ") + 1)}`;
}

let cardTimer: ReturnType<typeof setInterval> | undefined;
/** Keeps every `canvas[data-dots="<state id>"]` in the open card moving with the sound, and stops once there is none. */
export function animateDots(root: HTMLElement, levels: () => LevelDetail | undefined): void {
  const onScreen = () => [...root.querySelectorAll<HTMLCanvasElement>("canvas[data-dots]")].filter((c) => c.getClientRects().length > 0);
  if (cardTimer !== undefined || onScreen().length === 0) return;
  let mic = 0;
  let speaker = 0;
  cardTimer = setInterval(() => {
    const canvases = onScreen();
    if (canvases.length === 0) {
      clearInterval(cardTimer);
      cardTimer = undefined;
      return;
    }
    mic = ease(mic, levels()?.mic ?? 0);
    speaker = ease(speaker, levels()?.speaker ?? 0);
    for (const canvas of canvases) {
      const id = canvas.dataset.dots === "speak" ? "speak" : "listen";
      dots(canvas, id, performance.now() / 1000, "", mic, speaker);
    }
  }, 1000 / 30);
}

/** A running time as minutes and seconds. */
export function elapsed(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

export interface Size {
  width: number;
  height: number;
}

export interface Bar {
  /** Shows what is true now, and returns the size the pill is heading for. */
  show(input: BarInput): Size;
}

/** Draws the bar into its element. `levels` is read on every frame, so sound never goes through a page re-render. */
export function createBar(el: HTMLElement, levels: () => LevelDetail | undefined, reduce: boolean): Bar {
  const canvas = el.querySelector("canvas") as HTMLCanvasElement;
  const say = el.querySelector(".say") as HTMLElement;
  let mic = 0;
  let speaker = 0;
  let state = STATES[STATES.length - 1];
  let input: BarInput = { notice: false, voice: "", done: false };
  let since = performance.now();
  let timer: ReturnType<typeof setTimeout> | undefined;
  /** When the resting line's next pass is due, 0 when none is. Kept so that being shown again in the middle of a pause does not start the pause over. */
  let due = 0;

  /** Books the resting line's next pass, as the one timer there is: only while the pill rests on a screen that shows it, and never for a reader who asked for less motion. */
  function pause(now: number): void {
    if (state.id !== "rest" || reduce || document.hidden || document.body.classList.contains("away")) return void (due = 0);
    if (due <= now) due = now + PAUSE_MS[0] + Math.random() * (PAUSE_MS[1] - PAUSE_MS[0]);
    timer = setTimeout(() => {
      [due, since] = [0, performance.now()];
      tick();
    }, due - now);
  }

  /** Paints one frame and books the next at the state's own rate. */
  function tick(): void {
    clearTimeout(timer);
    const now = performance.now();
    const level = levels();
    mic = ease(mic, level?.mic ?? 0);
    speaker = ease(speaker, level?.speaker ?? 0);
    const clock = say.querySelector(".clock");
    if (clock && input.call) clock.textContent = elapsed(Date.now() - input.call.startedAt);
    // Blocks with nothing running stand still.
    const settled = now - since >= (state.moves ?? Infinity) || (state.id === "jobs" && !blocks(input.jobs).includes("r"));
    if (!document.hidden) dots((document.body.classList.contains("boxed") && document.querySelector<HTMLCanvasElement>("#box .head canvas")) || canvas, state.px, settled || reduce ? STILL_S : (now - since) / 1000, state.id === "rest" ? (input.ready ? "p" : "") : blocks(input.jobs), mic, speaker);
    // With reduced motion only real sound and the call's clock still change.
    // A settled or hidden bar draws once and books no frame; the resting line books its next pass.
    if (settled || document.body.classList.contains("away")) return pause(now);
    if (!reduce || state.id === "record" || input.voice) timer = setTimeout(tick, 1000 / state.fps);
  }

  // A pill that comes back on the screen takes up its rhythm again; one that leaves it lets the timer go.
  document.addEventListener("visibilitychange", tick);
  return {
    show(next) {
      const to = barState(next);
      if (to !== state) {
        state = to;
        since = performance.now();
        // A pause begun before the pill left its rest is not taken up again, so a pass never follows close on the one that opens the rest.
        due = 0;
      }
      el.dataset.state = to.id;
      input = next;
      const words = to.words?.(next) ?? "";
      // A recording and a live voice session or dictation can be stopped on the pill itself.
      const stop = (label: string) => `<button class="stop" type="button" aria-label="${label}">Stop</button>`;
      const extra = to.id === "send" ? `<button class="undo" type="button">Undo</button>` : to.id === "record" ? `<span class="clock"></span>${stop("Stop recording")}` : next.voice ? stop("Stop voice") : next.back ? `<button class="back" type="button">Back</button>` : "";
      const html = (words ? `<span class="words" dir="auto">${esc(words)}</span>` : "") + extra;
      if (say.dataset.html !== html) say.innerHTML = say.dataset.html = html;
      const rows = D[to.px][1];
      const tiny = rows === 1;
      const size = { width: fieldWidth(to.px, blocks(next.jobs)) + (tiny ? 28 : 32) + (html ? say.offsetWidth + 11 : 0), height: tiny ? 17 : rows === 5 ? 38 : 46 };
      el.style.width = `${size.width}px`;
      el.style.height = `${size.height}px`;
      tick();
      return size;
    },
  };
}
