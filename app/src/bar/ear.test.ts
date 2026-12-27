import { expect, test } from "vitest";

import { createEar, FORGETS_STEPS, WORDLESS_STEPS } from "./ear";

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

/** Input: a sound, a seed for its chance and how many steps it lasts. Output: whether June says at each step that she makes out no words. */
const told = (ear: ReturnType<typeof createEar>, sound: Sound, seed: number, steps: number) => {
  const rnd = dice(seed);
  return Array.from({ length: steps }, (_, i) => ear.hear(sound(i, rnd)));
};

test.each(Object.entries(rooms))("a room in which nobody talks is never taken for a voice: %s", (_name, room) => {
  for (let seed = 1; seed <= 20; seed++) expect(told(createEar(), room(), seed, 1200)).not.toContain(true);
});

test("talking for two seconds without a word is told, a word ends it, and so does silence", () => {
  const ear = createEar();
  expect(told(ear, silence, 3, 100)).not.toContain(true);
  for (const loudest of [0.2, 0.4, 0.8]) {
    const talk = told(ear, speech(loudest), 3, 100);
    expect(talk.indexOf(true)).toBeGreaterThanOrEqual(WORDLESS_STEPS - 1);
    ear.words();
    expect(told(ear, speech(loudest), 3, 10)).not.toContain(true);
    ear.words();
  }
  told(ear, speech(0.4), 3, 100);
  expect(told(ear, silence, 3, FORGETS_STEPS + 10).pop()).toBe(false);
});
