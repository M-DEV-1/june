/** June's bar: a dark pill of moving dots that the hover window shows while it is not open as a card. main.ts says what is happening, and this file picks the state, draws the dots and springs the pill between sizes. */

import type { Ask, Job } from "./barwork";
import { esc } from "./markdown";
import type { LevelDetail } from "./waveform";

/** What is true right now that the bar can show. */
export interface BarInput {
  notice: boolean;
  voice: "" | "listening" | "speaking" | "thinking";
  /** The running call recording, undefined when none is. */
  call?: { name: string; startedAt: number };
  /** What June is saying. */
  words?: string;
  done: boolean;
  /** The queued, running and just finished coding jobs. */
  jobs?: Job[];
  needsYou?: number;
  /** The newest question the owner has not closed. */
  ask?: Ask;
}

type Rgb = readonly [number, number, number];
const WHITE: Rgb = [245, 242, 247];
const VIOLET: Rgb = [157, 144, 255];
const RED: Rgb = [255, 98, 86];
const GREEN: Rgb = [92, 214, 146];
const AMBER: Rgb = [255, 190, 92];

/** The distance between dot centres, in pixels. */
const PITCH = 5;
/** How much of June's reply fits on the two lines beside the wave. */
const WORDS_SHOWN = 80;
/** How many jobs get a block of their own. */
const JOBS_SHOWN = 5;
/** How often the resting thread takes a breath, and how long one lasts, in milliseconds. */
const BREATH_EVERY = 20_000;
const BREATH_MS = 2400;
const TICK = ["0000001", "0000010", "1000100", "0101000", "0010000"];

/** One moment of drawing: seconds on the clock, seconds since the state began, and how loud each side is, 0 to 1. */
export interface Frame {
  t: number;
  since: number;
  mic: number;
  speaker: number;
  jobs: Job[];
}

/** A level eased toward its newest reading: quick to rise, slower to fall. */
export const ease = (from: number, to: number) => from + (to - from) * (to > from ? 0.85 : 0.26);

export interface BarState {
  id: string;
  when: (input: BarInput) => boolean;
  cols: number;
  rows: number;
  width?: number;
  height?: number;
  /** Redraws a second once the pill is still. */
  fps: number;
  /** Fades the whole grid out and in once per redraw, on the compositor. */
  breathes?: boolean;
  /** The words and controls beside the dots. */
  say?: (input: BarInput) => string;
  dot: (c: number, r: number, f: Frame) => [alpha: number, colour: Rgb];
}

/** How loud a level reads on screen, lifting quiet speech so it still moves the dots. */
const loudness = (level: number) => Math.pow(Math.max(0, Math.min(1, level)), 0.42);

/** How bright a dot is in a voice wave: each column lights outward from the middle row as the level rises, and a silent column is one dim dot. */
export function waveDot(c: number, cols: number, r: number, rows: number, level: number, t: number): number {
  const mid = (rows - 1) / 2;
  const shape = Math.pow(Math.abs(Math.sin(c * 1.9 + t * 5.1) * 0.6 + Math.sin(c * 0.83 - t * 7.7) * 0.4), 0.8);
  const height = loudness(level) * shape * (0.35 + 0.65 * Math.sin((Math.PI * (c + 0.5)) / cols)) * (mid + 1.2) * 1.5;
  const off = Math.abs(r - mid);
  return off <= height ? 1 : off < 0.6 ? 0.5 : 0.09;
}

/** One dot of a job's 4 by 5 block: green once done, a short trail that moves only when the job reports progress, and dim while it waits. */
export function jobDot(c: number, r: number, jobs: Job[]): [number, Rgb] {
  const job = jobs[Math.floor(c / 5)];
  const x = c % 5;
  if (!job || x === 4 || r < 1 || r > 5) return [0, WHITE];
  if (job.state === "done") return [0.95, GREEN];
  const behind = (((job.moves * 3 - ((r - 1) * 4 + x)) % 20) + 20) % 20;
  return [job.state === "running" && behind < 7 ? 1 - behind * 0.11 : 0.14, VIOLET];
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

function jobsSay({ jobs = [], needsYou = 0 }: BarInput): string {
  const done = jobs.filter((j) => j.state === "done").length;
  const waiting = needsYou ? plural(needsYou, "needs you", "need you") : "nothing needs you";
  return `<div><b>${plural(jobs.length - done, "job", "jobs")} running</b><span class="quiet">${done} done, ${waiting}</span></div>`;
}

function askSay({ ask }: BarInput): string {
  if (!ask) return "";
  const where = ["June job", ask.dir.split("/").pop(), ask.title].filter(Boolean).join(" · ");
  const reply = `<form><input name="answer" aria-label="Your answer" placeholder="Your answer" autocomplete="off" required /><button class="go">Send</button></form>`;
  return `<div class="ask"><b>${esc(ask.question)}</b><span class="quiet">${esc(where)}</span>${reply}</div><button class="shut" type="button" aria-label="Close this question">&times;</button>`;
}

/** Every state of the bar, most important first: the bar shows the first one whose `when` holds. */
export const STATES: BarState[] = [
  {
    id: "notice", when: (i) => i.notice, cols: 7, rows: 7, width: 440, fps: 30,
    dot: (c, r, f) => [Math.max(0.1, 1 - Math.abs(Math.hypot(c - 3, r - 3) - ((f.t * 2.4) % 5)) * 0.8), AMBER],
  },
  {
    id: "speak", when: (i) => i.voice === "speaking", cols: 20, rows: 7, width: 440, height: 46, fps: 30,
    say: () => `<span class="words"></span>`,
    dot: (c, r, f) => [waveDot(c, 20, r, 7, f.speaker, f.t), VIOLET],
  },
  {
    id: "listen", when: (i) => i.voice !== "", cols: 26, rows: 7, fps: 30,
    dot: (c, r, f) => [waveDot(c, 26, r, 7, f.mic, f.t), WHITE],
  },
  {
    // The user's side is white on the left and the call's side red on the right.
    id: "record", when: (i) => i.call !== undefined, cols: 21, rows: 7, width: 390, height: 46, fps: 20,
    say: ({ call }) => `<b>${esc(call?.name ?? "")}</b><span class="clock"></span><button class="stop" type="button" aria-label="Stop recording">Stop</button>`,
    dot: (c, r, f) => (c === 10 ? [r === 3 ? 1 : 0.09, RED] : [waveDot(c % 11, 10, r, 7, c < 10 ? f.mic : f.speaker, f.t), c < 10 ? WHITE : RED]),
  },
  {
    id: "done", when: (i) => i.done, cols: 7, rows: 5, width: 150, height: 44, fps: 30,
    dot: (c, r, f) => {
      const on = TICK[r][c] === "1";
      return [on ? Math.min(1, Math.max(0, (f.since - c * 0.05 - 0.1) * 6)) : Math.max(0, 0.5 - Math.abs(Math.hypot(c - 3, r - 2) - f.since * 9) * 0.5), GREEN];
    },
  },
  {
    id: "ask", when: (i) => i.ask !== undefined, cols: 7, rows: 7, width: 424, fps: 30, say: askSay,
    dot: (c, r, f) => [Math.max(0.1, 1 - Math.abs(Math.hypot(c - 3, r - 3) - ((f.t * 2.4) % 5)) * 0.8), AMBER],
  },
  {
    // Drawn again only when a job reports something.
    id: "jobs", when: (i) => (i.jobs?.length ?? 0) > 0, cols: JOBS_SHOWN * 5 - 2, rows: 7, width: 356, height: 52, fps: 0, say: jobsSay,
    dot: (c, r, f) => jobDot(c, r, f.jobs),
  },
  {
    id: "rest", when: () => true, cols: 11, rows: 1, fps: 1000 / BREATH_EVERY, breathes: true,
    dot: (c) => [0.28 + 0.5 * Math.sin((Math.PI * (c + 0.5)) / 11), VIOLET],
  },
];

export const barState = (input: BarInput): BarState => STATES.find((s) => s.when(input)) as BarState;

/** The end of a reply, cut at a word, so the newest words are the ones on screen. */
export function latestWords(text: string): string {
  if (text.length <= WORDS_SHOWN) return text;
  const tail = text.slice(-WORDS_SHOWN);
  return `…${tail.slice(tail.indexOf(" ") + 1)}`;
}

/** Moves a value one frame along a damped spring. */
export function spring(value: number, speed: number, target: number): [value: number, speed: number] {
  const next = (speed + (target - value) * 0.14) * 0.68;
  return Math.abs(next) < 0.1 && Math.abs(target - value) < 0.5 ? [target, 0] : [value + next, next];
}

/** Sizes a canvas for a state's grid. */
function fitCanvas(canvas: HTMLCanvasElement, state: BarState): void {
  const d = devicePixelRatio || 1;
  canvas.width = state.cols * PITCH * d;
  canvas.height = state.rows * PITCH * d;
  canvas.style.width = `${state.cols * PITCH}px`;
  canvas.style.height = `${state.rows * PITCH}px`;
  canvas.getContext("2d")?.setTransform(d, 0, 0, d, 0, 0);
}

function paintDots(canvas: HTMLCanvasElement, state: BarState, f: Frame): void {
  const g = canvas.getContext("2d");
  if (!g) return;
  g.clearRect(0, 0, canvas.width, canvas.height);
  for (let c = 0; c < state.cols; c++)
    for (let r = 0; r < state.rows; r++) {
      const [alpha, colour] = state.dot(c, r, f);
      if (alpha <= 0) continue;
      g.fillStyle = `rgba(${colour},${Math.min(1, alpha)})`;
      g.beginPath();
      g.arc(c * PITCH + 2.5, r * PITCH + 2.5, 1.15 + 0.65 * Math.min(1, alpha), 0, 7);
      g.fill();
    }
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
      const state = STATES.find((s) => s.id === canvas.dataset.dots);
      if (!state) continue;
      if (!canvas.style.width) fitCanvas(canvas, state);
      paintDots(canvas, state, { t: performance.now() / 1000, since: 0, mic, speaker, jobs: [] });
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

/** The pill's size for a state. `content` is the height of the notice inside it, which only the page knows. */
export function pillSize(s: BarState, content = 0): Size {
  return {
    width: s.width ?? s.cols * PITCH + 30,
    height: Math.max(content, s.height ?? (s.rows > 1 ? 46 : 16)),
  };
}

export interface Bar {
  /** Shows what is true now, and returns the size the pill is heading for. */
  show(input: BarInput): Size;
}

/** Draws the bar into its element. `levels` is read on every frame, so sound never goes through a page re-render. */
export function createBar(el: HTMLElement, levels: () => LevelDetail | undefined, reduce: boolean): Bar {
  const canvas = el.querySelector("canvas") as HTMLCanvasElement;
  const say = el.querySelector(".say") as HTMLElement;
  const notice = el.querySelector(".N") as HTMLElement;
  let mic = 0;
  let speaker = 0;
  const box = { width: 0, height: 0, vw: 0, vh: 0 };
  let state = STATES[STATES.length - 1];
  let target = pillSize(state);
  let input: BarInput = { notice: false, voice: "", done: false };
  let since = performance.now();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let raf = 0;
  let said = "";

  /** Moves one side of the pill a frame along the spring. Returns whether it is still moving. */
  function stretch(side: "width" | "height", speed: "vw" | "vh"): boolean {
    [box[side], box[speed]] = reduce ? [target[side], 0] : spring(box[side], box[speed], target[side]);
    return box[side] !== target[side] || box[speed] !== 0;
  }

  function paint(now: number): void {
    const level = levels();
    mic = ease(mic, level?.mic ?? 0);
    speaker = ease(speaker, level?.speaker ?? 0);
    const clock = say.querySelector(".clock");
    if (clock && input.call) clock.textContent = elapsed(Date.now() - input.call.startedAt);
    const words = say.querySelector(".words");
    if (words) words.textContent = latestWords(input.words ?? "");
    paintDots(canvas, state, { t: now / 1000, since: reduce ? 1 : (now - since) / 1000, mic, speaker, jobs: input.jobs ?? [] });
  }

  /** Paints one frame and books the next: every screen frame while the spring moves, the state's own slow rate after that. */
  function tick(): void {
    clearTimeout(timer);
    cancelAnimationFrame(raf);
    const moving = [stretch("width", "vw"), stretch("height", "vh")].includes(true);
    el.style.width = `${box.width}px`;
    el.style.height = `${box.height}px`;
    if (!document.hidden) paint(performance.now());
    if (moving) {
      raf = requestAnimationFrame(tick);
      return;
    }
    // With reduced motion only real sound and the call's clock still change.
    if (state.fps === 0 || (reduce && state.id !== "record" && !input.voice)) return;
    if (state.breathes && !document.hidden) canvas.animate?.([{ opacity: 1 }, { opacity: 0.45 }, { opacity: 1 }], { duration: BREATH_MS, easing: "ease-in-out" });
    timer = setTimeout(tick, 1000 / state.fps);
  }

  return {
    show(next) {
      const to = barState(next);
      if (to !== state || !canvas.style.width) {
        state = to;
        since = performance.now();
        fitCanvas(canvas, to);
        el.dataset.state = to.id;
      }
      const html = to.say?.(next) ?? "";
      // Rewritten only when it changes, so a half typed answer survives the events around it.
      if (html !== said) {
        said = html;
        say.innerHTML = html;
      }
      input = next;
      target = pillSize(to, to.id === "notice" ? notice.offsetHeight : to.id === "ask" ? say.offsetHeight + 24 : 0);
      tick();
      return target;
    },
  };
}

let audio: AudioContext | undefined;
/** A soft two-note sound for the moments June has something for the user. */
export function chime(): void {
  if (typeof AudioContext === "undefined") return;
  audio ??= new AudioContext();
  [660, 880].forEach((hz, i) => {
    const at = (audio as AudioContext).currentTime + i * 0.12;
    const tone = (audio as AudioContext).createOscillator();
    const gain = (audio as AudioContext).createGain();
    tone.frequency.value = hz;
    gain.gain.setValueAtTime(0, at);
    gain.gain.linearRampToValueAtTime(0.05, at + 0.02);
    gain.gain.exponentialRampToValueAtTime(0.0001, at + 0.3);
    tone.connect(gain).connect((audio as AudioContext).destination);
    tone.start(at);
    tone.stop(at + 0.3);
  });
}
