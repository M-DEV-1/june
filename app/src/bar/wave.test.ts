// @vitest-environment jsdom
import { expect, test } from "vitest";

import { column, createEar, createWave, FLOOR, FOLD_STEPS, height, WORDLESS_STEPS } from "./wave";

const STAGE = { cols: 135, rows: 11 };
const flat = (level = 0) => Array<number>(135).fill(level);

test("a level raises a column by its loudness, from nothing at the floor to the whole wave", () => {
  expect([0, FLOOR, 0.2, 0.78, 1, 7].map((l) => height(l, 11))).toEqual([0, 0, 2, 5, 5, 5]);
  expect([0, 0.1, 0.2, 1].map((l) => height(l, 5))).toEqual([0, 0.5, 0.5, 2]);
  const up = Array.from({ length: 101 }, (_, i) => height(i / 100, 11));
  expect(up).toEqual([...up].sort((a, b) => a - b));
});

test("the owner's newest sound is at the right, June's is at her face, and a broken line lets none through", () => {
  const you = flat();
  const june = flat();
  you[134] = june[0] = 1;
  expect(column(134, STAGE, you, june)).toEqual([1, 1, 1, 1, 1, 1]);
  expect(column(0, STAGE, you, june)).toEqual([1, 1, 1, 1, 1, 1]);
  expect(column(60, STAGE, you, june)).toEqual([0.28, 0, 0, 0, 0, 0]);
  const broken = { ...STAGE, broken: true };
  const inks = Array.from({ length: 17 }, (_, c) => column(c, broken, flat(1), flat()));
  expect(inks.map((i) => i[0])).toEqual([0.28, 0.28, 1, ...Array(12).fill(0), 1, 1]);
  expect(inks.slice(0, 15).every((i) => i[1] === 0)).toBe(true);
});

test("sound under the floor brightens the middle row and raises nothing, and a silent room is one even row brighter than a dead microphone", () => {
  const at = (level: number) => column(5, STAGE, flat(level), flat());
  expect(at(0.03)[1]).toBe(0);
  expect(at(0.03)[0]).toBeGreaterThan(at(0.004)[0]);
  expect(at(0.009)).toEqual(at(0.001));
  expect(at(0.001)[0]).toBeGreaterThan(at(0)[0]);
});

/** A canvas that only counts. */
const canvas = () => Object.assign(document.createElement("canvas"), { getContext: () => ({ clearRect() {}, beginPath() {}, moveTo() {}, arc() {}, fill() {} }) }) as unknown as HTMLCanvasElement;

test("a level wave paints nothing, and one that has gone level again stops", () => {
  const wave = createWave();
  const cv = canvas();
  const paint = (mic: number, speaker = 0, look = {}) => (wave.step({ mic, speaker }), wave.paint(cv, { ...STAGE, ...look }));
  expect(paint(0)).toBe(135);
  expect(paint(0)).toBe(0);
  for (let i = 0; i < 135; i++) paint(0.004);
  for (const room of [0.004, 0.008, 0.002]) expect(paint(room)).toBe(0);
  expect(paint(0.5)).toBe(1);
  expect(paint(0.004)).toBe(2);
  expect(paint(0, 0.5)).toBeGreaterThan(1);
  for (let i = 0; i < 140; i++) paint(0);
  expect(paint(0)).toBe(0);
  expect(paint(0, 0, { light: 16 })).toBeLessThanOrEqual(16);
  expect(paint(0, 0, { light: 16, still: true })).toBeGreaterThan(0);
  expect(paint(0, 0, { light: 16, still: true })).toBe(0);
});

/** A repeatable random number from 0 to 1 for each call. */
const dice = (seed: number) => () => ((seed = (seed * 16807) % 2147483647) - 1) / 2147483646;
type Sound = (step: number, rnd: () => number) => number;
/** Keys 100 to 300 ms apart. */
function keys(): Sound {
  let next = 0;
  return (i, rnd) => {
    if (i < next) return 0.006;
    next = i + 2 + Math.floor(rnd() * 5);
    return 0.15;
  };
}
const speech = (loudest: number): Sound => (i, rnd) => (i % 90 > 70 ? 0.004 : 0.01 + loudest * Math.abs(Math.sin(i * 0.7)) * (0.6 + 0.4 * rnd()));
const silence: Sound = () => 0.004;
const rooms: Record<string, () => Sound> = {
  silence: () => silence,
  fan: () => (_i, rnd) => 0.1 * (0.7 + 0.6 * rnd()),
  "loud fan": () => (_i, rnd) => 0.3 * (0.7 + 0.6 * rnd()),
  knocks: () => (i) => (i % 41 < 4 ? 0.6 / ((i % 41) + 1) : 0.005),
  typing: keys,
};

/** Feeds a folded ear with a sound for some steps. Output: the step at which the stage opened, -1 for never. */
function opensAt(sound: Sound, seed: number, steps: number): number {
  const ear = createEar();
  const rnd = dice(seed);
  for (let i = 0; i < FOLD_STEPS + 20; i++) ear.hear({ mic: 0.004, speaker: 0 }, false);
  for (let i = 0; i < steps; i++) if (ear.hear({ mic: sound(i, rnd), speaker: 0 }, false).open) return i;
  return -1;
}

test("the stage folds after 8 s without sound and not while something holds it open", () => {
  const ear = createEar();
  const nothing = { mic: 0, speaker: 0 };
  for (let i = 1; i < FOLD_STEPS; i++) expect(ear.hear(nothing, false).open).toBe(true);
  expect(ear.hear(nothing, false).open).toBe(false);
  expect(ear.hear(nothing, true).open).toBe(true);
  for (let i = 0; i < FOLD_STEPS; i++) ear.hear(nothing, false);
  ear.words();
  expect(ear.hear(nothing, false).open).toBe(true);
  for (let i = 0; i < FOLD_STEPS; i++) ear.hear(nothing, false);
  expect(ear.hear({ mic: 0, speaker: 0.3 }, false).open).toBe(true);
});

test.each(Object.entries(rooms))("room noise folds the stage and never opens it: %s", (_name, room) => {
  for (let seed = 1; seed <= 20; seed++) {
    const sound = room();
    const ear = createEar();
    const rnd = dice(seed);
    const open = Array.from({ length: 1200 }, (_, i) => ear.hear({ mic: sound(i, rnd), speaker: 0 }, false).open);
    // Once folded, the rest of a minute of the same noise leaves it folded.
    expect(open.lastIndexOf(true)).toBeLessThan(FOLD_STEPS * 2);
  }
});

test("speech opens it, within half a second when it is not quiet, and keeps it open", () => {
  for (const [loudest, within] of [[0.12, 30], [0.2, 10], [0.8, 10]])
    for (let seed = 1; seed <= 20; seed++) {
      const at = opensAt(speech(loudest), seed, 200);
      expect(at).toBeGreaterThanOrEqual(0);
      expect(at).toBeLessThan(within);
      const ear = createEar();
      const rnd = dice(seed);
      for (let i = 0; i < 1200; i++) expect(ear.hear({ mic: speech(loudest)(i, rnd), speaker: 0 }, false).open).toBe(true);
    }
});

test("talking for two seconds without a word is told, and a word ends it", () => {
  const ear = createEar();
  const rnd = dice(3);
  const run = (sound: Sound, steps: number) => Array.from({ length: steps }, (_, i) => ear.hear({ mic: sound(i, rnd), speaker: 0 }, false).wordless);
  expect(run(silence, 100)).not.toContain(true);
  const talk = run(speech(0.4), 100);
  expect(talk.indexOf(true)).toBeGreaterThanOrEqual(WORDLESS_STEPS);
  ear.words();
  expect(run(speech(0.4), 10)).not.toContain(true);
});
