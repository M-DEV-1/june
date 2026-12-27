/** June's dots: one table of pictures and one painter. A picture is [columns, rows, function], and the function says how bright a dot is and in which colour, from its column, row, the seconds since the picture began and what it is about. */

import type { Job } from "./barwork";
import type { LevelDetail } from "./waveform";

/** "v" is June, "you" the owner's voice, "r" the others on a call, "a" what waits and "f" what failed. "tip" is what June's dots turn into where they are livelier. Each is a colour in shared/tokens.css. */
type Ink = "v" | "you" | "r" | "a" | "f";
/** What a picture is about beside the time. */
export interface Feed extends LevelDetail {
  jobs: Job[];
  /** How many things wait for the owner. */
  waits: number;
  /** The dot of the resting thread the pointer came to, and how many seconds ago. */
  touch?: { dot: number; ago: number };
}
/** Output: how bright the dot is, its colour, and how far from there to the tip's colour. */
type Dot = (c: number, r: number, t: number, feed: Feed) => [number, Ink, number?];

/** The space from one dot to the next, in pixels. */
export const PITCH = 4;
/** Under this a dot counts as not lit. */
const LIT = 0.2;

/** A heard level as the height of a wave, lifting quiet speech so it still moves. */
const loud = (level: number) => Math.min(1, Math.max(0, level)) ** 0.42;
/** Dot c, r of a voice in n columns and nine rows: a column lights outward from the middle row, the resting thread, as the voice gets louder, and each rises and falls on its own, so the wave looks like speech and not a block. */
const wave = (c: number, n: number, r: number, level: number, t: number) => {
  const own = Math.abs(Math.sin(c * 1.9 + t * 5.1) * 0.6 + Math.sin(c * 0.83 - t * 7.7) * 0.4) ** 0.8 * (0.35 + 0.65 * Math.sin((Math.PI * (c + 0.5)) / n));
  const [height, from] = [loud(level) * own * 7.8, Math.abs(r - 4)];
  const thread = from ? 0.09 : 0.5;
  return from <= height ? 1 : from < height + 1 ? Math.max(thread, (height + 1 - from) * 0.7) : thread;
};
/** The light that moves through a row of dots all the time, and the breath of something that waits. */
const thread = (c: number, t: number) => 0.28 + 0.5 * Math.max(0, Math.sin(t * 1.6 - c * 0.4));
const breath = (c: number, t: number) => 0.7 + 0.3 * Math.sin(t * 2.6 - c);
/** A ring that runs outward from the middle of a field of nine by nine. */
const ring = (c: number, r: number, t: number) => Math.max(0.1, 1 - Math.abs(Math.hypot(c - 4, r - 4) - ((t * 2.4) % 6)) * 0.8);

/** The spiral June thinks with, whose arms turn and breathe, on a field of nine by nine. */
const spiral = (x: number, y: number, t: number): [number, Ink] => {
  if (Math.abs(x) > 4) return [0, "v"];
  const d = Math.hypot(x, y) * 0.8;
  const turn = (Math.atan2(y, x) / 6.2832 + d * 0.13 + t * 0.75) % 1;
  return [Math.max(0.08, (1 - ((turn + 1) % 1) * 1.5) * (d < 3.2 + Math.sin(t * 2.2) * 0.9 ? 1 : 0.25)), "v"];
};

/** A job's block with the gap after it, how many dots a block has, and how many jobs get one. */
const [BLOCK, FULL, BLOCKS] = [6, 35, 5];

export const D = {
  /* The last dots are amber, one for each thing that waits. The pointer lights the thread outward from where it came. */
  rest: [14, 1, (c, _r, t, { waits, touch }) => {
    const lit = touch ? Math.min(1, Math.max(0, (touch.ago * 40 - Math.abs(c - touch.dot) + 1) / 2)) : 0;
    if (c >= 14 - Math.min(3, waits)) return [Math.max(lit, breath(c, t)), "a"];
    return [Math.max(lit, thread(c, t)), "v", lit * 0.6];
  }],
  /* The talk's first picture, then the ones with words beside them, which are one field so the words never move. */
  listen: [32, 9, (c, r, t, { mic }) => [wave(c, 32, r, mic, t), "you"]],
  hear: [25, 9, (c, r, t, { mic }) => [wave(c, 25, r, mic, t), "you"]],
  /* June cannot hear: the thread is flat and its last dot waits. */
  deaf: [25, 9, (c, r, t) => (r !== 4 ? [0.09, "you"] : c === 24 ? [breath(0, t), "a"] : [0.5, "you"])],
  speak: [25, 9, (c, r, t, { speaker }) => [wave(c, 25, r, speaker, t), "v", Math.abs(r - 4) / 4]],
  think: [25, 9, (c, r, t) => spiral(c - 12, r - 4, t)],
  ponder: [9, 9, (c, r, t) => spiral(c - 4, r - 4, t)],
  /* The owner's side, the recording's own light, and the others' side. */
  record: [25, 9, (c, r, t, { mic, speaker }) => (c === 12 ? [r === 4 ? breath(0, t) : 0.1, "r"] : c < 12 ? [wave(c, 12, r, mic, t), "you"] : [wave(c - 13, 12, r, speaker, t), "r"])],
  /* One block for each job. It fills with what the job has done, and is never quite full before the job ends. */
  jobs: [29, 9, (c, r, t, { jobs }) => {
    const job = jobs[Math.floor(c / BLOCK)];
    const [x, i] = [c % BLOCK, (r - 1) * (BLOCK - 1) + (c % BLOCK)];
    if (!job || x === BLOCK - 1 || r < 1 || r > 7) return [0, "v"];
    if (job.state === "done") return [0.95, "v"];
    if (job.state === "stuck") return [0.55 + 0.4 * Math.sin(t * 2.6 - i * 0.2), "a"];
    if (job.state === "failed") return [0.55, "f"];
    const full = job.state === "running" ? (FULL - 2) * (1 - 0.94 ** (job.moves + 1)) : -1;
    const front = i <= full && i > full - 3;
    return [front ? 0.75 + 0.25 * Math.sin(t * 4 - i) : i < full ? 0.75 : 0.14, "v", front ? 1 : 0];
  }],
  /* An arrow that runs to the right. */
  act: [11, 6, (c, r, t) => {
    const behind = ((t * 11) % 18) - 2 - c - Math.abs(r - 2.5) * 0.9;
    return [behind >= 0 && behind < 6 ? 1 - behind * 0.14 : 0.1, "v"];
  }],
  /* Something waits, June has something to tell, and the open line with nothing in front. */
  ask: [9, 9, (c, r, t) => [ring(c, r, t), "a"]],
  tell: [9, 9, (c, r, t) => [ring(c, r, t), "v"]],
  open: [9, 9, (c, r, t) => [r === 4 ? thread(c, t) : 0, "v"]],
  /* The field fills from left to right, holds, and lets go toward its middle row. */
  done: [14, 9, (c, r, t) => {
    const [from, keep] = [Math.abs(r - 4), (2 - t) * 5];
    return from && from > keep ? [0, "v"] : [c < t * 40 ? (from && from > keep - 1 ? 0.5 : 0.95) : 0.12, "v", 1 - Math.abs(c - t * 40) / 3];
  }],
  /* The dots fall out of the field and its middle row stays. */
  fail: [14, 9, (c, r, t) => (r === 4 ? [0.6 + 0.25 * Math.sin(t * 2 - c * 0.4), "f"] : [Math.abs(r - 4) > 5 - t * (2 + ((c * 7) % 5)) * 0.9 ? 0 : 0.55, "f"])],
  /* Three lights that go out one a second from the right: the time left to take something back. */
  count: [11, 3, (c, _r, t) => [c % 4 === 3 ? 0 : Math.max(0.12, Math.min(1, (3 - Math.floor(c / 4) - t) * 3)), "v"]],
} satisfies Record<string, [number, number, Dot]>;

export type Picture = keyof typeof D;
export const QUIET: Feed = { jobs: [], mic: 0, speaker: 0, waits: 0 };

/** The colours of the theme on screen, read once per theme because reading styles every frame costs a style pass. */
let inks: { theme?: string; rgb: Partial<Record<Ink | "tip", number[]>> } = { rgb: {} };

/** Draws one frame of a picture at t seconds. On a light pill a dot that is only half lit is smaller and never paler, since a pale one reads as grey. */
export function dots(cv: HTMLCanvasElement, id: Picture, t: number, feed: Feed = QUIET): void {
  const [cols, m, dot] = D[id] as [number, number, Dot];
  const n = id === "jobs" ? Math.max(1, Math.min(BLOCKS, feed.jobs.length)) * BLOCK - 1 : cols;
  const k = devicePixelRatio || 1, w = n * PITCH, h = m * PITCH;
  if (cv.width !== Math.round(w * k) || cv.height !== Math.round(h * k)) {
    cv.width = Math.round(w * k);
    cv.height = Math.round(h * k);
    cv.style.width = `${w}px`;
    cv.style.height = `${h}px`;
  }
  const g = cv.getContext("2d");
  if (!g) return;
  const { theme } = document.documentElement.dataset;
  if (inks.theme !== theme) inks = { theme, rgb: {} };
  const dark = theme === "dark";
  g.setTransform(k, 0, 0, k, 0, 0);
  g.clearRect(0, 0, w, h);
  const { rgb } = inks;
  const read = (ink: Ink | "tip") => (rgb[ink] ??= getComputedStyle(cv).getPropertyValue(`--px-${ink}`).split(",").map(Number));
  for (let c = 0; c < n; c++)
    for (let r = 0; r < m; r++) {
      const [lit, ink, tip = 0] = dot(c, r, t, feed);
      if (lit <= 0) continue;
      const a = Math.min(1, lit);
      // The owner's white has no hue, so its unlit dots are June's.
      const own = read(a < LIT && ink === "you" && dark ? "v" : ink);
      const far = Math.min(1, Math.max(0, tip));
      const colour = far ? own.map((v, i) => Math.round(v + (read("tip")[i] - v) * far)) : own;
      const lights = a >= LIT;
      g.fillStyle = `rgba(${colour},${lights ? (dark ? a : 1) : a * (dark ? 1.2 : 0.9)})`;
      g.beginPath();
      g.arc((c + 0.5) * PITCH, (r + 0.5) * PITCH, !lights ? 0.85 : dark ? 0.85 + 0.35 * a : 0.51 + 0.69 * a, 0, 7);
      g.fill();
    }
}
