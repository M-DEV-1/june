/** The sound between the owner and June, as dots on one canvas, and what her bar makes of how loud it is. The owner's sound enters at the right and moves to her face at the left, and hers leaves her face to the right. */

import type { LevelDetail } from "../waveform";

/** How long one step of the wave takes, in milliseconds. It is the pace of the daemon's own readings. */
export const STEP_MS = 50;
/** The most columns a wave has, which is how many readings are kept. */
const COLS = 135;
/** The space from one dot to the next and a dot's radius, in pixels. */
export const PITCH = 4;
const RADIUS = 1.2;
/** The level from which sound raises a column, and the one under which every room is drawn as equally silent, so its noise does not flicker. */
export const FLOOR = 0.057;
const SILENT = 0.01;
/** The ink of the middle row where the microphone gives nothing at all. */
const FAINT = 0.28;
/** The columns left out next to June's face while the line is down. */
const BREAK = { from: 3, to: 15 };
/** How far the light for thinking goes from June's face, and the ink of the dots behind it. */
export const NEAR = 16;
const TAIL = [1, 0.7, 0.45, 0.3];
/** How many steps the light takes to cross the wave when the line opens. */
const CROSS_STEPS = 8;

/** Hands the levels to whoever draws them, without a render. Whoever hears the daemon calls tell for each "level" event, and levels is what Talk takes. */
export type Levels = (heard: (l: LevelDetail) => void) => () => void;
export function createLevels(): { tell: (l: LevelDetail) => void; levels: Levels } {
  const all = new Set<(l: LevelDetail) => void>();
  return { tell: (l) => all.forEach((heard) => heard(l)), levels: (heard) => (all.add(heard), () => void all.delete(heard)) };
}

/** A level as it is heard, so quiet speech still shows. */
const loud = (level: number) => Math.min(1, Math.max(0, level)) ** 0.42;

/** How many dots a level reaches above the middle row. On a low wave it goes in half dots. */
export function height(level: number, rows: number): number {
  const half = (rows - 1) / 2;
  const parts = rows > 5 ? 1 : 2;
  return Math.round(Math.min(1, Math.max(0, (loud(level) - 0.3) / 0.6)) * half * parts) / parts;
}

export interface Look {
  cols: number;
  rows: number;
  /** The line to June is down: the wave is broken next to her face and the owner's sound stops there. */
  broken?: boolean;
  /** How many columns from June's face a light goes to and fro over. */
  light?: number;
  /** Motion is reduced: lights stand still. */
  still?: boolean;
}

/** The ink of one column's dots from the middle row outward, 0 to 1. Input: the column, the wave's look, and the readings, the owner's newest last and June's newest first. */
export function column(c: number, { cols, rows, broken }: Look, you: number[], june: number[]): number[] {
  const dots = Array.from({ length: (rows + 1) / 2 }, (_, i) => i);
  if (broken && c >= BREAK.from && c < BREAK.to) return dots.map(() => 0);
  const mine = broken && c < BREAK.to ? 0 : you[you.length - cols + c];
  const hers = height(june[c], rows);
  const up = Math.max(height(mine, rows), hers);
  const end = broken && (c === BREAK.from - 1 || c === BREAK.to);
  // Sound too weak to raise a column still brightens the middle row, in six steps.
  const middle = end || hers ? 1 : mine <= 0 ? FAINT : FAINT + (1 - FAINT) * (Math.round(Math.min(1, loud(Math.max(mine, SILENT)) / 0.3) * 6) / 6);
  return dots.map((o) => (o === 0 ? middle : Math.min(1, Math.max(0, up - o + 1))));
}

/** Keeps the last readings and draws them. */
export function createWave() {
  const you: number[] = Array(COLS).fill(0);
  const june: number[] = Array(COLS).fill(0);
  let steps = 0;
  let before = 0;
  let crossing = CROSS_STEPS;
  let drawn: { of?: HTMLCanvasElement; theme?: string; ink: string; cols: string[] } = { ink: "", cols: [] };

  /** The ink a light gives the middle row at column c. */
  const lit = (c: number, { cols, light, still }: Look) => {
    if (still) return light && c < TAIL.length ? TAIL[c] : 0;
    let ink = 0;
    if (light) {
      const turn = 2 * light - 2;
      const at = steps % turn;
      ink = TAIL[at < light ? at - c : c - (turn - at)] ?? 0;
    }
    const jump = cols / CROSS_STEPS;
    const behind = c - (cols - 1 - crossing * jump);
    return crossing < CROSS_STEPS && behind >= 0 && behind < jump ? Math.max(ink, 1 - behind / jump) : ink;
  };

  return {
    /** Moves the sound on by one column and takes in the newest reading. June's stands on every second column, so her sound is told from the owner's, which is solid. */
    step({ mic, speaker }: LevelDetail) {
      steps++;
      crossing = Math.min(CROSS_STEPS, crossing + 1);
      you.shift();
      you.push(mic);
      june.pop();
      june.unshift(steps % 2 ? 0 : Math.max(speaker, before));
      before = speaker;
    },
    /** Sends one light from the owner's end to June's face, for a line that has just opened. */
    cross() {
      crossing = 0;
    },
    /** Draws the columns that differ from what is on the canvas. Output: how many there were. */
    paint(cv: HTMLCanvasElement, look: Look): number {
      const g = cv.getContext("2d");
      if (!g) return 0;
      const { cols, rows } = look;
      const k = devicePixelRatio || 1;
      const [w, h] = [Math.round(cols * PITCH * k), Math.round(rows * PITCH * k)];
      const theme = document.documentElement.dataset.theme;
      if (drawn.of !== cv || drawn.theme !== theme || cv.width !== w || cv.height !== h) {
        cv.width = w;
        cv.height = h;
        drawn = { of: cv, theme, ink: `rgb(${getComputedStyle(cv).getPropertyValue("--px-v")})`, cols: [] };
      }
      g.fillStyle = drawn.ink;
      // Every dot stands on a whole pixel of the canvas, so all of them look the same at any scale.
      const at = (n: number) => Math.round((n + 0.5) * PITCH * k);
      const mid = (rows - 1) / 2;
      let changed = 0;
      for (let c = 0; c < cols; c++) {
        const inks = column(c, look, you, june);
        inks[0] = Math.max(inks[0], lit(c, look));
        const key = inks.join();
        if (drawn.cols[c] === key) continue;
        drawn.cols[c] = key;
        changed++;
        g.clearRect(at(c - 0.5), 0, at(c + 0.5) - at(c - 0.5), h);
        inks.forEach((ink, o) => {
          if (!ink) return;
          g.globalAlpha = ink;
          g.beginPath();
          for (const r of o ? [mid - o, mid + o] : [mid]) {
            g.moveTo(at(c), at(r));
            g.arc(at(c), at(r), RADIUS * k, 0, 7);
          }
          g.fill();
        });
      }
      return changed;
    },
  };
}

/** Somebody talks when most of the last readings stand clear of the room's own noise, whose level is the lowest of the last seconds. A knock is over sooner, and a fan never falls below itself. */
const LATELY = { steps: 8, of: 6 };
const ROOM = { steps: 60, times: 3 };
/** How long nobody may make a sound before the stage folds, and how long the owner talks without one word made out before June says so. */
export const FOLD_STEPS = 8000 / STEP_MS;
export const WORDLESS_STEPS = 2000 / STEP_MS;

/** Follows the levels, one reading a step. */
export function createEar() {
  const room: number[] = [];
  const lately: boolean[] = [];
  let quiet = 0;
  let wordless = 0;
  return {
    /** Input: the newest reading, and whether something keeps the stage open without sound. Output: whether the stage is open, and whether the owner has been talking without a word made out. */
    hear({ mic, speaker }: LevelDetail, held: boolean) {
      if (room.push(mic) > ROOM.steps) room.shift();
      if (lately.push(mic >= Math.max(FLOOR, ROOM.times * Math.min(...room))) > LATELY.steps) lately.shift();
      const talks = lately.filter(Boolean).length >= LATELY.of;
      if (talks) wordless++;
      quiet = held || talks || speaker >= FLOOR ? 0 : quiet + 1;
      const open = quiet < FOLD_STEPS;
      if (!open) wordless = 0;
      return { open, wordless: wordless >= WORDLESS_STEPS };
    },
    /** Words came, so somebody was heard. */
    words() {
      quiet = wordless = 0;
    },
  };
}
